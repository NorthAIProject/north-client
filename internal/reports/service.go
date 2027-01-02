package reports

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"

	"github.com/NorthAIProject/north-client/internal/ai"
	"github.com/NorthAIProject/north-client/internal/conversations"
	"github.com/NorthAIProject/north-client/internal/jobs"
	apperr "github.com/NorthAIProject/north-client/internal/shared/errors"
	"github.com/NorthAIProject/north-client/internal/users"
)

// cooldown is how long a finished review must sit before it can be generated
// again. Linear asked for a rate limit; one active row per week plus this
// window is the rule.
const cooldown = time.Hour

// ErrArchived is returned when somebody asks to regenerate a review they have
// already archived. A conflict rather than a validation failure: the request is
// well-formed, it is the state of the row that refuses it.
var ErrArchived = apperr.Wrap(apperr.ErrConflict, "That review is archived.")

// ErrDayOver is returned when somebody asks to rewrite a past day's briefing.
var ErrDayOver = apperr.Wrap(apperr.ErrConflict, "That briefing's day is over.")

// Enqueuer schedules background work. *jobs.Queue satisfies it.
type Enqueuer interface {
	Enqueue(ctx context.Context, kind jobs.Kind, payload any) (jobs.Job, error)
}

// Users looks up the account so week bounds use their timezone.
type Users interface {
	ByID(ctx context.Context, id uuid.UUID) (users.User, error)
}

type Service struct {
	consent   ai.ConsentChecker
	repo      Repository
	users     Users
	queue     Enqueuer
	client    Generator
	context   ContextLoader
	now       func() time.Time
	cooldown  time.Duration
	fastModel string
	notify    Notifier
	inbox     Inbox
	chats     Chats
	today     *TodayContext
	focus     FocusSource
}

// Repository is the persistence Service needs. Service names it rather than
// the Postgres type so the database stays a detail of the composition root:
// NewRepository is what the process wires, and a test can hand Service
// anything that keeps reports.
type Repository interface {
	Create(ctx context.Context, userID uuid.UUID, period Period, kind Kind) (Report, error)
	Get(ctx context.Context, id, userID uuid.UUID) (Report, error)
	ActiveForWeek(ctx context.Context, userID uuid.UUID, kind Kind, start time.Time) (Report, error)
	List(ctx context.Context, userID uuid.UUID, kind Kind, includeArchived bool, limit int) ([]Report, error)
	Archive(ctx context.Context, id, userID uuid.UUID) (Report, error)
	MarkPending(ctx context.Context, id, userID uuid.UUID) (Report, error)
	SaveGenerated(ctx context.Context, id, userID uuid.UUID, body string) (Report, error)
	MarkFailed(ctx context.Context, id, userID uuid.UUID, reason string) (Report, error)
	LatestReady(ctx context.Context, userID uuid.UUID, kind Kind) (Report, error)
	SetHelpful(ctx context.Context, id, userID uuid.UUID, helpful *bool) (Report, error)
}

// Chats posts the finished briefing into the person's latest chat as a
// proactive message. conversations.Service satisfies it.
type Chats interface {
	PostProactive(ctx context.Context, userID, preferred uuid.UUID, text, sourceLabel string) (conversations.Message, error)
}

// Inbox records a bell note and puts it on the lock screen. Distinct from
// Notifier: the briefing body is already sent to Telegram, so this is the
// in-app row plus Web Push, never a second Telegram message.
// nudges.Service satisfies it.
type Inbox interface {
	NoteWithPush(ctx context.Context, userID uuid.UUID, kind, dedupe, title, body, href string) error
}

// Notifier delivers a finished daily briefing to a linked chat. Optional.
type Notifier interface {
	Notify(ctx context.Context, userID uuid.UUID, text string) error
}

type Options struct {
	Repository Repository
	Users      Users
	Queue      Enqueuer
	Client     Generator
	Context    ContextLoader
	Now        func() time.Time
	Cooldown   time.Duration

	// FastModel generates daily briefings. Empty means the provider default,
	// which is correct but costs more than a briefing is worth.
	FastModel string

	// Notify is called after a daily briefing is written, so it can leave the
	// app. Nil leaves the briefing in-app only.
	Notify Notifier

	// Inbox records the same briefing in the web bell and sends it to the
	// person's subscribed browsers. Nil skips both.
	Inbox Inbox

	// Chats puts the briefing into the latest chat, captioned "Briefing",
	// and the bell note then opens that thread. Nil leaves it on the reports
	// page only, which is where the bell points instead.
	Chats Chats

	// Today adds readiness, today's session and the calendar to the daily
	// briefing. Nil leaves the briefing about the recorded past only.
	Today *TodayContext
}

// WithToday adds the day ahead to the daily briefing. Wired after
// construction because its readers are built later in the worker.
func (s *Service) WithToday(t *TodayContext) *Service {
	s.today = t
	return s
}

// FocusSource is the focus chosen for a week in the weekly review, as lines
// for the prompt; none when the week was not reviewed. weekly.Service
// satisfies it.
type FocusSource interface {
	FocusLines(ctx context.Context, user users.User, weekStart time.Time) ([]string, error)
}

// WithFocus lets the weekly review say whether last Sunday's focus held.
// Wired after construction because the weekly service is built from this one.
func (s *Service) WithFocus(f FocusSource) *Service {
	s.focus = f
	return s
}

func (s *Service) WithInbox(in Inbox) *Service {
	s.inbox = in
	return s
}

// WithChats posts each briefing into the latest chat. See Options.Chats.
func (s *Service) WithChats(c Chats) *Service {
	s.chats = c
	return s
}

func NewService(opts Options) *Service {
	s := &Service{
		repo:      opts.Repository,
		users:     opts.Users,
		queue:     opts.Queue,
		client:    opts.Client,
		context:   opts.Context,
		now:       opts.Now,
		cooldown:  opts.Cooldown,
		fastModel: opts.FastModel,
		notify:    opts.Notify,
		inbox:     opts.Inbox,
		chats:     opts.Chats,
		today:     opts.Today,
	}
	if s.now == nil {
		s.now = time.Now
	}
	if s.cooldown <= 0 {
		s.cooldown = cooldown
	}
	return s
}

func (s *Service) Get(ctx context.Context, id, userID uuid.UUID) (Report, error) {
	return s.repo.Get(ctx, id, userID)
}

// List is the weekly review list. Daily briefings live on the dashboard and are
// deliberately not mixed into it: a page of one-a-day rows would bury them.
func (s *Service) List(ctx context.Context, userID uuid.UUID, includeArchived bool) ([]Report, error) {
	return s.repo.List(ctx, userID, KindWeekly, includeArchived, 50)
}

// ListKind is the same list narrowed to one kind. An empty kind means all.
func (s *Service) ListKind(ctx context.Context, userID uuid.UUID, kind Kind, includeArchived bool) ([]Report, error) {
	return s.repo.List(ctx, userID, kind, includeArchived, 50)
}

func (s *Service) Archive(ctx context.Context, id, userID uuid.UUID) error {
	_, err := s.repo.Archive(ctx, id, userID)
	return err
}

// RequestGenerate creates or reuses this week's review and queues generation.
//
// weekStart may be zero, in which case "this week" is the week that contains
// now in the user's timezone.
func (s *Service) RequestGenerate(ctx context.Context, userID uuid.UUID, weekStart time.Time) (Report, error) {
	user, err := s.users.ByID(ctx, userID)
	if err != nil {
		return Report{}, err
	}

	at := s.now()
	if !weekStart.IsZero() {
		at = weekStart
	}
	return s.requestGenerate(ctx, userID, KindWeekly, WeekContaining(at, user.Location()).Period(), false)
}

// RequestBriefing creates or reuses today's briefing and queues generation.
// This is the "open today's briefing" path; the sweep uses EnsureBriefing.
func (s *Service) RequestBriefing(ctx context.Context, userID uuid.UUID) (Report, error) {
	return s.requestBriefing(ctx, userID, false)
}

// RefreshBriefing rewrites today's briefing in place. Quiet: whoever asks is
// looking at it, so it is not posted to the chat and nothing rings. The day's
// first text is delivered as usual, since the sweep will find it written and
// send nothing.
func (s *Service) RefreshBriefing(ctx context.Context, userID uuid.UUID) (Report, error) {
	return s.requestBriefing(ctx, userID, true)
}

func (s *Service) requestBriefing(ctx context.Context, userID uuid.UUID, quiet bool) (Report, error) {
	user, err := s.users.ByID(ctx, userID)
	if err != nil {
		return Report{}, err
	}
	return s.requestGenerate(ctx, userID, KindDaily, DayContaining(s.now(), user.Location()), quiet)
}

func (s *Service) requestGenerate(ctx context.Context, userID uuid.UUID, kind Kind, period Period, quiet bool) (Report, error) {
	if allowed, err := s.allowsAI(ctx, userID); err != nil {
		return Report{}, err
	} else if !allowed {
		return Report{}, apperr.Wrap(apperr.ErrAIConsentRequired, "generate report")
	}

	existing, err := s.repo.ActiveForWeek(ctx, userID, kind, period.Start)
	switch {
	case err == nil:
		if existing.GeneratedAt != nil && s.now().Sub(*existing.GeneratedAt) < s.cooldown {
			return Report{}, apperr.Wrap(apperr.ErrConflict, "Already generated this hour.")
		}
		// A pending row already has a job behind it. Without this, the cooldown
		// above — which only looks at GeneratedAt — lets somebody who reloads
		// the form stack an unbounded number of generations for one week, since
		// a report that has never finished has no GeneratedAt to rate-limit
		// against. Past the cooldown the job is presumed lost and requeued.
		//
		// A failed row is deliberately not covered: a provider having a bad
		// minute must not lock the week for an hour.
		if existing.Status == StatusPending && s.now().Sub(existing.UpdatedAt) < s.cooldown {
			return existing, nil
		}
		if existing.Status != StatusPending {
			if existing, err = s.repo.MarkPending(ctx, existing.ID, userID); err != nil {
				return Report{}, err
			}
		}
		if err = s.enqueue(ctx, existing, quiet && existing.GeneratedAt != nil); err != nil {
			return Report{}, err
		}
		return existing, nil
	case apperr.Is(err, apperr.ErrNotFound):
		var created Report
		created, err = s.repo.Create(ctx, userID, period, kind)
		if apperr.Is(err, apperr.ErrConflict) {
			// Another request created it first, and queues it.
			return s.repo.ActiveForWeek(ctx, userID, kind, period.Start)
		}
		if err != nil {
			return Report{}, err
		}
		if err = s.enqueue(ctx, created, false); err != nil {
			return Report{}, err
		}
		return created, nil
	default:
		return Report{}, err
	}
}

// EnsureWeekly creates and enqueues the review for one week, and does nothing
// at all when that week already has one.
//
// This is the scheduled path, and it deliberately does not go through
// RequestGenerate: that method exists to serve somebody pressing a button, so
// past its cooldown it marks a finished review pending and generates it again.
// Correct for a person asking twice; wrong for a sweep that will come round
// every hour and would rewrite the same week all day.
//
// created is false when the week already had a review, whatever its status; that
// review is returned.
func (s *Service) EnsureWeekly(ctx context.Context, userID uuid.UUID, week Week) (Report, bool, error) {
	return s.ensure(ctx, userID, KindWeekly, week.Period())
}

// EnsureBriefing is the same idempotent contract for one day, used by the
// nightly sweep. A day that already has a briefing is left alone, whatever its
// status, so an hourly sweep cannot rewrite the same morning all day.
func (s *Service) EnsureBriefing(ctx context.Context, userID uuid.UUID, day Period) (Report, bool, error) {
	return s.ensure(ctx, userID, KindDaily, day)
}

func (s *Service) ensure(ctx context.Context, userID uuid.UUID, kind Kind, period Period) (Report, bool, error) {
	// A sweep skips rather than creating a row the gate would then fail: a
	// person who said no should not find a failed review waiting for them.
	if allowed, err := s.allowsAI(ctx, userID); err != nil || !allowed {
		return Report{}, false, err
	}

	existing, err := s.repo.ActiveForWeek(ctx, userID, kind, period.Start)
	switch {
	case err == nil:
		return existing, false, nil
	case !apperr.Is(err, apperr.ErrNotFound):
		return Report{}, false, err
	}

	created, err := s.repo.Create(ctx, userID, period, kind)
	if apperr.Is(err, apperr.ErrConflict) {
		// Another request created it first, and queues it.
		existing, err = s.repo.ActiveForWeek(ctx, userID, kind, period.Start)
		return existing, false, err
	}
	if err != nil {
		return Report{}, false, err
	}
	if err := s.enqueue(ctx, created, false); err != nil {
		return Report{}, false, err
	}
	return created, true, nil
}

// Regenerate re-runs the review somebody is looking at.
//
// Refusing an archived one is the point. Archiving is how a person says they
// are finished with a week, and ActiveForWeek deliberately cannot see archived
// rows — so without this check RequestGenerate finds nothing for that week and
// quietly creates a *second* review of it, which reads as the archive having
// been ignored.
func (s *Service) Regenerate(ctx context.Context, id, userID uuid.UUID) (Report, error) {
	current, err := s.repo.Get(ctx, id, userID)
	if err != nil {
		return Report{}, err
	}
	if current.Archived() {
		return Report{}, ErrArchived
	}

	user, err := s.users.ByID(ctx, userID)
	if err != nil {
		return Report{}, err
	}
	if current.Kind == KindDaily {
		// A briefing is about the day ahead, so only today's can be rewritten.
		if !current.StartsOn(s.now().In(user.Location())) {
			return Report{}, ErrDayOver
		}
		return s.RefreshBriefing(ctx, userID)
	}
	return s.RequestGenerate(ctx, userID, localDay(current.PeriodStart, user.Location()))
}

// WithConsent checks AI data sharing before a report row is created. Nil allows.
func (s *Service) WithConsent(c ai.ConsentChecker) *Service {
	s.consent = c
	return s
}

func (s *Service) allowsAI(ctx context.Context, userID uuid.UUID) (bool, error) {
	if s.consent == nil {
		return true, nil
	}
	return s.consent.AllowsAI(ctx, userID)
}

func (s *Service) enqueue(ctx context.Context, report Report, quiet bool) error {
	if s.queue == nil {
		return nil
	}
	kind := jobs.KindWeeklyReview
	if report.Kind == KindDaily {
		kind = jobs.KindDailyBriefing
	}
	_, err := s.queue.Enqueue(ctx, kind, jobs.WeeklyReviewPayload{
		UserID:   report.UserID,
		ReportID: report.ID,
		Quiet:    quiet,
	})
	return err
}

// HandleGenerateJob is the worker entry point.
func (s *Service) HandleGenerateJob(ctx context.Context, payload json.RawMessage) error {
	var p jobs.WeeklyReviewPayload
	if err := json.Unmarshal(payload, &p); err != nil {
		return apperr.Wrap(err, "decode weekly review payload")
	}
	if p.UserID == uuid.Nil || p.ReportID == uuid.Nil {
		return apperr.New("weekly review payload missing ids")
	}
	return s.generate(ctx, p.ReportID, p.UserID, p.Quiet)
}

func (s *Service) LatestReady(ctx context.Context, userID uuid.UUID) (Report, error) {
	return s.repo.LatestReady(ctx, userID, KindWeekly)
}

// LatestBriefing is what the dashboard card shows. While one is being
// rewritten, or if that fails, it is still the text written before.
func (s *Service) LatestBriefing(ctx context.Context, userID uuid.UUID) (Report, error) {
	return s.repo.LatestReady(ctx, userID, KindDaily)
}

// SetHelpful records whether a report was worth reading.
func (s *Service) SetHelpful(ctx context.Context, id, userID uuid.UUID, helpful *bool) (Report, error) {
	return s.repo.SetHelpful(ctx, id, userID, helpful)
}
