package activity

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/NorthAIProject/north-client/internal/awards/award"
	"github.com/NorthAIProject/north-client/internal/biometrics"
	apperr "github.com/NorthAIProject/north-client/internal/shared/errors"
	"github.com/NorthAIProject/north-client/internal/shared/timerange"
)

// BiometricsLookup is the activity package's view of biometrics: just enough
// to read the current weight, so this package need not depend on
// biometrics.Service's concrete type.
type BiometricsLookup interface {
	Current(ctx context.Context, userID uuid.UUID) (biometrics.Biometric, error)
}

// Awards checks a person's badges after a write. awards.Service satisfies it.
type Awards interface {
	Check(ctx context.Context, userID uuid.UUID, at time.Time, areas ...award.Area)
}

// SyncHook is notified when workout sessions complete to synchronize state across clients.
type SyncHook interface {
	OnWorkoutCompleted(ctx context.Context, userID uuid.UUID, title string) error
}

type Service struct {
	repo         Repository
	biometrics   BiometricsLookup
	sync         SyncHook
	achievements Achievements
	awards       Awards
	now          func() time.Time
}

// Achievements records a finished session for friends to see, when its owner
// shares training. achievements.Service satisfies it.
type Achievements interface {
	WorkoutCompleted(ctx context.Context, userID, sessionID uuid.UUID, name string, minutes int, at time.Time)
}

func (s *Service) WithAwards(a Awards) *Service {
	s.awards = a
	return s
}

func (s *Service) WithAchievements(a Achievements) *Service {
	s.achievements = a
	return s
}

// achieve reports a finished session; a session without an end is not one.
func (s *Service) achieve(ctx context.Context, session Session, checkAwards bool) {
	if session.EndedAt == nil {
		return
	}
	if checkAwards {
		s.CheckAwards(ctx, session.UserID, session.Source)
	}
	if s.achievements == nil {
		return
	}
	name := session.ActivityCode
	if met, ok := LookupMET(session.ActivityCode); ok {
		name = met.Name
	}
	s.achievements.WorkoutCompleted(ctx, session.UserID, session.ID, name,
		int(session.Elapsed(*session.EndedAt).Minutes()), *session.EndedAt)
}

// WithClock fixes now, for tests.
func (s *Service) WithClock(now func() time.Time) *Service {
	s.now = now
	return s
}

// CheckAwards checks the training badges (and the connected-device one for a
// Strava session) at the moment it runs: a badge is earned when it is
// noticed, whatever date the workout carries. Batch importers set
// ImportInput.SkipAwards and call this once after the batch.
func (s *Service) CheckAwards(ctx context.Context, userID uuid.UUID, source string) {
	if s.awards == nil {
		return
	}
	areas := []award.Area{award.Training}
	if source == SourceStrava {
		areas = append(areas, award.Body)
	}
	s.awards.Check(ctx, userID, s.now(), areas...)
}

// Repository is the persistence Service needs. Service names it rather than
// the Postgres type so the database stays a detail of the composition root:
// NewRepository is what the process wires, and a test can hand Service
// anything that keeps activity sessions.
type Repository interface {
	Create(ctx context.Context, userID uuid.UUID, activityCode, planWeekday string, weightKg float64) (Session, error)
	Get(ctx context.Context, id, userID uuid.UUID) (Session, error)
	Active(ctx context.Context, userID uuid.UUID) (Session, bool, error)
	SetPaused(ctx context.Context, id, userID uuid.UUID) (Session, error)
	SetResumed(ctx context.Context, id, userID uuid.UUID, totalPausedSeconds int) (Session, error)
	Complete(ctx context.Context, id, userID uuid.UUID, endedAt time.Time, calories float64) (Session, error)
	Cancel(ctx context.Context, id, userID uuid.UUID) error
	List(ctx context.Context, userID uuid.UUID, limit int) ([]Session, error)
	SumCaloriesSince(ctx context.Context, userID uuid.UUID, since time.Time) (float64, error)
	SumCaloriesBetween(ctx context.Context, userID uuid.UUID, since, until time.Time) (float64, error)
	ListBetween(ctx context.Context, userID uuid.UUID, since, until time.Time) ([]Session, error)
	CompletedByIDs(ctx context.Context, ownerIDs, ids []uuid.UUID) ([]Session, error)
	ListCompleted(ctx context.Context, userID uuid.UUID, before time.Time, limit int) ([]Session, error)
	CountCompleted(ctx context.Context, userID uuid.UUID) (int, error)
	Import(ctx context.Context, in ImportInput) (Session, bool, error)
	Log(ctx context.Context, userID uuid.UUID, in LogInput, weightKg, calories float64) (Session, error)
}

func NewService(repo Repository, lookup BiometricsLookup) *Service {
	return &Service{repo: repo, biometrics: lookup, now: time.Now}
}

func (s *Service) WithSync(hook SyncHook) *Service {
	s.sync = hook
	return s
}

// Start begins a new session. It requires a recorded biometric (to snapshot
// the weight used for the burn calculation) and refuses to open a second
// session while one is already active or paused.
//
// planWeekday is the plan day a guided workout was opened for, or empty. It
// is what marks that day done once the session completes, even when
// Wednesday's workout is trained on Tuesday.
func (s *Service) Start(ctx context.Context, userID uuid.UUID, activityCode, planWeekday string) (Session, error) {
	if _, ok := LookupMET(activityCode); !ok {
		return Session{}, apperr.Wrap(apperr.ErrValidation, "unknown activity %q", activityCode)
	}
	if planWeekday != "" {
		canonical, ok := CanonicalWeekday(planWeekday)
		if !ok {
			return Session{}, apperr.Wrap(apperr.ErrValidation, "unknown plan day %q", planWeekday)
		}
		planWeekday = canonical
	}

	if _, ok, err := s.repo.Active(ctx, userID); err != nil {
		return Session{}, err
	} else if ok {
		return Session{}, apperr.Wrap(apperr.ErrConflict, "a session is already open")
	}

	bio, err := s.biometrics.Current(ctx, userID)
	if err != nil {
		if apperr.Is(err, apperr.ErrNotFound) {
			return Session{}, apperr.Wrap(apperr.ErrValidation, "record your biometrics before tracking activity")
		}
		return Session{}, err
	}

	return s.repo.Create(ctx, userID, activityCode, planWeekday, bio.WeightKg)
}

func (s *Service) Pause(ctx context.Context, id, userID uuid.UUID) (Session, error) {
	session, err := s.repo.Get(ctx, id, userID)
	if err != nil {
		return Session{}, err
	}
	if session.Status != StatusActive {
		return Session{}, apperr.Wrap(apperr.ErrConflict, "session is not active")
	}
	return s.repo.SetPaused(ctx, id, userID)
}

func (s *Service) Resume(ctx context.Context, id, userID uuid.UUID) (Session, error) {
	session, err := s.repo.Get(ctx, id, userID)
	if err != nil {
		return Session{}, err
	}
	if session.Status != StatusPaused {
		return Session{}, apperr.Wrap(apperr.ErrConflict, "session is not paused")
	}

	pausedSeconds := int(time.Since(*session.PausedAt).Seconds())
	return s.repo.SetResumed(ctx, id, userID, session.TotalPausedSeconds+pausedSeconds)
}

// Stop ends a session and computes its calorie burn:
// MET * weight_kg_snapshot * elapsed_hours.
func (s *Service) Stop(ctx context.Context, id, userID uuid.UUID) (Session, error) {
	session, err := s.repo.Get(ctx, id, userID)
	if err != nil {
		return Session{}, err
	}
	if !session.IsOpen() {
		return Session{}, apperr.Wrap(apperr.ErrConflict, "session is already finished")
	}

	met, _ := LookupMET(session.ActivityCode) // validated at Start; always found

	now := time.Now()
	elapsedHours := session.Elapsed(now).Hours()
	calories := met.Value * session.WeightKgSnapshot * elapsedHours

	completed, err := s.repo.Complete(ctx, id, userID, now, calories)
	if err != nil {
		return Session{}, err
	}
	s.achieve(ctx, completed, true)

	if s.sync != nil {
		title := completed.PlanWeekday
		if title == "" {
			title = completed.ActivityCode
		}
		_ = s.sync.OnWorkoutCompleted(ctx, userID, title)
	}

	return completed, nil
}

func (s *Service) Cancel(ctx context.Context, id, userID uuid.UUID) error {
	session, err := s.repo.Get(ctx, id, userID)
	if err != nil {
		return err
	}
	if !session.IsOpen() {
		return apperr.Wrap(apperr.ErrConflict, "session is already finished")
	}
	return s.repo.Cancel(ctx, id, userID)
}

// Active returns the user's open session, if any.
// Get is one of the user's sessions; another person's is not found.
func (s *Service) Get(ctx context.Context, id, userID uuid.UUID) (Session, error) {
	return s.repo.Get(ctx, id, userID)
}

// CompletedByIDs is the completed sessions among ids that belong to ownerIDs.
// It does not check the reader: the caller must already have decided that this
// person may see those owners' workouts.
func (s *Service) CompletedByIDs(ctx context.Context, ownerIDs, ids []uuid.UUID) ([]Session, error) {
	if len(ids) == 0 || len(ownerIDs) == 0 {
		return nil, nil
	}
	return s.repo.CompletedByIDs(ctx, ownerIDs, ids)
}

// ListCompleted is the person's finished sessions that ended before a point,
// newest first. Pass the last ended time seen to page.
func (s *Service) ListCompleted(ctx context.Context, userID uuid.UUID, before time.Time, limit int) ([]Session, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	return s.repo.ListCompleted(ctx, userID, before, limit)
}

// CountCompleted is how many sessions the person has finished.
func (s *Service) CountCompleted(ctx context.Context, userID uuid.UUID) (int, error) {
	return s.repo.CountCompleted(ctx, userID)
}

func (s *Service) Active(ctx context.Context, userID uuid.UUID) (Session, bool, error) {
	return s.repo.Active(ctx, userID)
}

func (s *Service) List(ctx context.Context, userID uuid.UUID, limit int) ([]Session, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	return s.repo.List(ctx, userID, limit)
}

// TotalCaloriesSince sums the calories burned by completed sessions since a
// point in time, e.g. the user's local midnight for "today's burn."
func (s *Service) TotalCaloriesSince(ctx context.Context, userID uuid.UUID, since time.Time) (float64, error) {
	return s.repo.SumCaloriesSince(ctx, userID, since)
}

// CaloriesBetween sums completed sessions inside a window. Bounded at both
// ends so a window and the one before it can be compared without the session
// on the boundary landing in both.
func (s *Service) CaloriesBetween(ctx context.Context, userID uuid.UUID, rg timerange.Range) (float64, error) {
	return s.repo.SumCaloriesBetween(ctx, userID, rg.Since, rg.Until)
}

// ListBetween returns the sessions finished inside a window, newest first.
func (s *Service) ListBetween(ctx context.Context, userID uuid.UUID, rg timerange.Range) ([]Session, error) {
	return s.repo.ListBetween(ctx, userID, rg.Since, rg.Until)
}

// LogInput is a finished session the person is entering after the fact:
// "ran 5 km in 28 minutes this morning."
type LogInput struct {
	ActivityCode string

	// StartedAt zero means the session has just finished, so it is placed
	// to end now.
	StartedAt time.Time
	Duration  time.Duration

	// DistanceM is optional. Zero means not recorded, not zero metres.
	DistanceM float64
}

// Bounds on a logged session. Generous, because a person entering their own
// day is not the threat; they exist so a typo of 300 minutes as 3000 does not
// become a training week.
const (
	maxLogDuration = 24 * time.Hour
	maxLogDistance = 500_000.0 // metres; nobody logs more than an ultra by hand

	// futureSlack tolerates a phone clock a few minutes ahead of the server.
	futureSlack = 5 * time.Minute
)

// Log records a session that already happened, costed exactly as Stop costs
// one: MET * weight * hours. It does not care whether a timer session is open,
// because logging yesterday's run has nothing to do with the one in progress.
func (s *Service) Log(ctx context.Context, userID uuid.UUID, in LogInput) (Session, error) {
	met, ok := LookupMET(in.ActivityCode)
	if !ok {
		return Session{}, apperr.Wrap(apperr.ErrValidation, "unknown activity %q", in.ActivityCode)
	}
	if in.Duration < time.Minute || in.Duration > maxLogDuration {
		return Session{}, apperr.Wrap(apperr.ErrValidation, "a session lasts between a minute and a day")
	}
	if in.DistanceM < 0 || in.DistanceM > maxLogDistance {
		return Session{}, apperr.Wrap(apperr.ErrValidation, "distance must be between 0 and %.0f km", maxLogDistance/1000)
	}

	now := time.Now()
	if in.StartedAt.IsZero() {
		in.StartedAt = now.Add(-in.Duration)
	}
	if in.StartedAt.Add(in.Duration).After(now.Add(futureSlack)) {
		return Session{}, apperr.Wrap(apperr.ErrValidation, "a session cannot end in the future")
	}

	bio, err := s.biometrics.Current(ctx, userID)
	if err != nil {
		if apperr.Is(err, apperr.ErrNotFound) {
			return Session{}, apperr.Wrap(apperr.ErrValidation, "record your biometrics before logging activity")
		}
		return Session{}, err
	}

	calories := met.Value * bio.WeightKg * in.Duration.Hours()
	session, err := s.repo.Log(ctx, userID, in, bio.WeightKg, calories)
	if err != nil {
		return Session{}, err
	}
	s.achieve(ctx, session, true)
	if s.sync != nil {
		_ = s.sync.OnWorkoutCompleted(ctx, userID, in.ActivityCode)
	}
	return session, nil
}

// ImportInput is one finished session arriving from a provider sync.
//
// It carries its own weight rather than looking one up: the caller is the
// one holding the context about when the session happened.
type ImportInput struct {
	UserID       uuid.UUID
	ActivityCode string
	Source       string
	ExternalID   string
	StartedAt    time.Time
	EndedAt      time.Time
	WeightKg     float64

	// Calories is the provider's own figure when it has one. Zero means
	// "unknown", and Import falls back to the MET estimate.
	Calories float64

	// What the provider measured. Zero is "not measured" and stored as NULL.
	DistanceM  float64
	AvgHR      float64
	MaxHR      float64
	ElevationM float64
	// Indoor is nil when the provider did not say.
	Indoor *bool

	// SkipAwards leaves the badge check to the caller, who checks once after
	// the whole batch (see CheckAwards).
	SkipAwards bool
}

// Import records a finished session from a provider, reporting false when it
// had already been imported.
//
// The provider's own calorie figure wins when present: a device that watched
// someone's heart rate knows more than a MET table does. The estimate is the
// fallback, computed exactly as Stop computes it, so a synced session and a
// logged one are costed the same way.
func (s *Service) Import(ctx context.Context, in ImportInput) (Session, bool, error) {
	met, ok := LookupMET(in.ActivityCode)
	if !ok {
		return Session{}, false, apperr.Wrap(apperr.ErrValidation, "unknown activity %q", in.ActivityCode)
	}
	if in.ExternalID == "" {
		return Session{}, false, apperr.Wrap(apperr.ErrValidation, "an imported session needs an external id")
	}

	duplicate, found, err := s.sameWorkoutFromAnotherSource(ctx, in)
	if err != nil {
		return Session{}, false, err
	}
	if found {
		return duplicate, false, nil
	}

	if in.Calories <= 0 {
		hours := in.EndedAt.Sub(in.StartedAt).Hours()
		if hours < 0 {
			hours = 0
		}
		in.Calories = met.Value * in.WeightKg * hours
	}

	session, created, err := s.repo.Import(ctx, in)
	if err == nil && created && s.sync != nil {
		_ = s.sync.OnWorkoutCompleted(ctx, in.UserID, in.ActivityCode)
	}
	if err == nil && created {
		s.achieve(ctx, session, !in.SkipAwards)
	}
	return session, created, err
}

// CompletedWeekdays lists the plan weekdays finished in the Monday–Sunday
// week containing now, in the user's time zone. A run on leg day, a
// cancelled session, and one still open finish nothing; see completionOf.
func (s *Service) CompletedWeekdays(ctx context.Context, userID uuid.UUID, loc *time.Location, now time.Time) ([]string, error) {
	sessions, err := s.weekSessions(ctx, userID, loc, now)
	if err != nil {
		return nil, err
	}
	return CompletedWeekdays(sessions, loc, now), nil
}

// WeekSessions are the sessions behind the week containing now: the one that
// finished each weekday, and the weekday a session still running is for, or
// empty when none is.
func (s *Service) WeekSessions(ctx context.Context, userID uuid.UUID, loc *time.Location, now time.Time) (map[string]Session, string, error) {
	sessions, err := s.weekSessions(ctx, userID, loc, now)
	if err != nil {
		return nil, "", err
	}
	running, ok, err := s.Active(ctx, userID)
	if err != nil {
		return nil, "", err
	}
	open := ""
	if ok && WeekStart(running.StartedAt, loc).Equal(WeekStart(now, loc)) {
		open, _ = OpenWeekday(running, loc)
	}
	return FinishedBy(sessions, loc, now), open, nil
}

// ThisWeek lays the plan's days over the week containing now, each done or
// still open.
func (s *Service) ThisWeek(ctx context.Context, userID uuid.UUID, schedule Schedule, loc *time.Location, now time.Time) (Adherence, error) {
	sessions, err := s.weekSessions(ctx, userID, loc, now)
	if err != nil {
		return Adherence{}, err
	}
	return ThisWeek(schedule, sessions, loc, now), nil
}

// PlanAdherence counts the plan days that fell in rg and how many were done.
func (s *Service) PlanAdherence(ctx context.Context, userID uuid.UUID, schedule Schedule, rg timerange.Range) (Adherence, error) {
	// A named session can finish its plan day up to six days after it
	// started, so the sessions read reach back a week before the window.
	sessions, err := s.repo.ListBetween(ctx, userID, rg.Since.AddDate(0, 0, -7), rg.Until.AddDate(0, 0, 7))
	if err != nil {
		return Adherence{}, err
	}
	return PlanAdherence(schedule, sessions, rg.Location(), rg.Since, rg.Until), nil
}

// weekSessions are the sessions that can have finished a day of the week
// containing now: everything that ended from that Monday onwards.
func (s *Service) weekSessions(ctx context.Context, userID uuid.UUID, loc *time.Location, now time.Time) ([]Session, error) {
	start := WeekStart(now, loc)
	return s.repo.ListBetween(ctx, userID, start, start.AddDate(0, 0, 8))
}

// sameWorkoutFromAnotherSource finds a completed session that is this import
// seen by a different provider: a watch run that also syncs to Strava, or a
// session timed in the app and written to Apple Health, which then syncs back.
//
// UNIQUE (source, external_id) cannot catch these, because each provider has
// its own id for the same hour. They are recognised by time instead: sharing
// at least half of the shorter session. Back-to-back workouts, which touch or
// overlap by a few minutes, stay two workouts.
func (s *Service) sameWorkoutFromAnotherSource(ctx context.Context, in ImportInput) (Session, bool, error) {
	// A session overlapping this one must end after it starts, and one that
	// ends more than a day after this one finishes is not a workout.
	candidates, err := s.repo.ListBetween(ctx, in.UserID, in.StartedAt, in.EndedAt.Add(24*time.Hour))
	if err != nil {
		return Session{}, false, err
	}

	for _, c := range candidates {
		if c.Source == in.Source || c.EndedAt == nil {
			continue
		}
		overlap := minTime(*c.EndedAt, in.EndedAt).Sub(maxTime(c.StartedAt, in.StartedAt))
		shorter := min(c.EndedAt.Sub(c.StartedAt), in.EndedAt.Sub(in.StartedAt))
		if overlap > 0 && 2*overlap >= shorter {
			return c, true, nil
		}
	}
	return Session{}, false, nil
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}
