// Package onboarding coordinates the first-run questionnaire: focus areas,
// coaching style, and one near-term goal. It owns no tables — it seeds data
// through users, memories, and goals.
package onboarding

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/NorthAIProject/north-client/internal/ai"
	"github.com/NorthAIProject/north-client/internal/conversations"
	"github.com/NorthAIProject/north-client/internal/firstweek"
	"github.com/NorthAIProject/north-client/internal/goals"
	"github.com/NorthAIProject/north-client/internal/memories"
	apperr "github.com/NorthAIProject/north-client/internal/shared/errors"
	"github.com/NorthAIProject/north-client/internal/shared/lifedomain"
	"github.com/NorthAIProject/north-client/internal/users"

	"github.com/NorthAIProject/north-client/internal/analytics"
)

// Coaching style presets map to the free-text coaching_style column settings
// already uses.
const (
	StyleDirect     = "direct"
	StyleSupportive = "supportive"
	StyleSocratic   = "socratic"
	StyleCustom     = "custom"
)

// StyleText is the coaching_style value for each preset.
func StyleText(preset string) string {
	switch preset {
	case StyleDirect:
		return "Be direct. Skip pep talks. Challenge me."
	case StyleSupportive:
		return "Be warm and encouraging. Celebrate progress."
	case StyleSocratic:
		return "Ask questions. Help me think it through."
	default:
		return ""
	}
}

// FocusAreas are the life domains offered on the onboarding form (excluding
// "other", which is not a meaningful focus pick).
var FocusAreas = []string{
	lifedomain.Fitness,
	lifedomain.Health,
	lifedomain.Work,
	lifedomain.Learning,
	lifedomain.Personal,
}

// Answers is the validated output of the onboarding form.
type Answers struct {
	FocusAreas    []string
	CoachingStyle string
	NearTermGoal  string
	GoalCategory  string

	// FirstWeekTemplate is the change picked for the first seven days. Empty,
	// or a name this server does not know, runs the week on the goal above
	// (the custom template): clients that never ask still get a week.
	FirstWeekTemplate string
}

// Coach opens the first conversation.
//
// An interface, and optional, for two reasons: onboarding must still work on a
// deployment with no AI provider configured, and taking *coach.Service directly
// would pull the whole context builder into this package's tests to seed three
// answers.
type Coach interface {
	StartConversation(ctx context.Context, userID uuid.UUID) (conversations.Conversation, error)
	SendMessage(ctx context.Context, user users.User, conversationID uuid.UUID, text string) (<-chan ai.StreamChunk, error)
}

// FirstWeek starts the seven days that follow onboarding.
// firstweek.Service satisfies it.
type FirstWeek interface {
	Enabled() bool
	Start(ctx context.Context, user users.User, template string, goalID uuid.UUID) (firstweek.Programme, error)
}

type Service struct {
	users    *users.Service
	memories *memories.Service
	goals    *goals.Service

	// coach is nil when the first conversation should not be seeded. The
	// questionnaire still works; the person simply starts their own thread.
	coach Coach
	log   *slog.Logger

	// funnel is nil-safe, like coach: no PostHog key, no events, same journey.
	funnel *analytics.Funnel

	// firstWeek is nil when no first week is wired; onboarding then ends
	// exactly as it did before there was one.
	firstWeek FirstWeek

	// now is fixed by tests. Only SeedForAgent reads it, to date the memory
	// recording how an account arrived.
	now func() time.Time
}

// WithClock fixes now, for tests.
func (s *Service) WithClock(now func() time.Time) *Service {
	s.now = now
	return s
}

// WithFirstWeek starts a first week when onboarding completes.
func (s *Service) WithFirstWeek(fw FirstWeek) *Service {
	s.firstWeek = fw
	return s
}

// FirstWeekEnabled reports whether completing onboarding starts a first week,
// which is what decides whether the form offers the template pick.
func (s *Service) FirstWeekEnabled() bool {
	return s.firstWeek != nil && s.firstWeek.Enabled()
}

// WithFunnel attaches product analytics.
func (s *Service) WithFunnel(p *analytics.Funnel) *Service {
	s.funnel = p
	return s
}

func NewService(u *users.Service, m *memories.Service, g *goals.Service) *Service {
	return &Service{users: u, memories: m, goals: g, log: slog.Default(), now: time.Now}
}

// WithCoach seeds a first conversation from the answers. Follows
// documents.Service.WithEmbeddings: the feature is opt-in at wiring time, and
// absent it the rest behaves exactly as before.
func (s *Service) WithCoach(c Coach, log *slog.Logger) *Service {
	s.coach = c
	if log != nil {
		s.log = log
	}
	return s
}

// ValidateAnswers checks a submitted onboarding form.
func ValidateAnswers(focusAreas []string, stylePreset, styleCustom, goalTitle string) (Answers, error) {
	var errs apperr.FieldErrors

	areas := normalizeFocusAreas(focusAreas)
	if len(areas) == 0 {
		errs = errs.Add("focus_areas", "Pick at least one focus area.")
	}

	style := strings.TrimSpace(styleCustom)
	preset := strings.TrimSpace(stylePreset)
	switch preset {
	case StyleDirect, StyleSupportive, StyleSocratic:
		style = StyleText(preset)
	case StyleCustom:
		if style == "" {
			errs = errs.Add("coaching_style", "Describe how you want to be coached.")
		}
	default:
		errs = errs.Add("coaching_style", "Choose a coaching style.")
	}
	if len(style) > 1000 {
		errs = errs.Add("coaching_style", "Keep this under 1000 characters.")
	} else if len(style) > 0 && len(style) < 8 {
		errs = errs.Add("coaching_style", "Make it specific — a few more words help.")
	}

	title := strings.TrimSpace(goalTitle)
	if title == "" {
		errs = errs.Add("goal_title", "Name one goal you are working toward.")
	} else if len(title) > 200 {
		errs = errs.Add("goal_title", "Keep the name under 200 characters.")
	}

	if err := errs.OrNil(); err != nil {
		return Answers{}, err
	}

	return Answers{
		FocusAreas:    areas,
		CoachingStyle: style,
		NearTermGoal:  title,
		GoalCategory:  areas[0],
	}, nil
}

func normalizeFocusAreas(raw []string) []string {
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, a := range raw {
		a = strings.TrimSpace(a)
		if !slices.Contains(FocusAreas, a) {
			continue
		}
		if _, ok := seen[a]; ok {
			continue
		}
		seen[a] = struct{}{}
		out = append(out, a)
	}
	return out
}

// Complete seeds coach context from the answers and marks onboarding finished.
// Idempotent once the user is already onboarded.
//
// The second return is the conversation opened from the answers, or uuid.Nil
// when none was. A cold start is what makes a coach feel like a chatbot: the
// first thread already having a question in it, answered with the goal and
// focus areas the person just gave, is most of the difference.
func (s *Service) Complete(ctx context.Context, user users.User, in Answers) (users.User, uuid.UUID, error) {
	if !user.NeedsOnboarding() {
		return user, uuid.Nil, nil
	}

	if _, err := s.users.UpdateProfile(ctx, user.ID, users.Profile{
		DisplayName:   user.DisplayName,
		Timezone:      user.Timezone,
		CoachingStyle: in.CoachingStyle,
	}); err != nil {
		return user, uuid.Nil, err
	}

	for _, area := range in.FocusAreas {
		content := "Focus area: " + area
		m, err := s.memories.Create(ctx, user.ID, memories.Input{
			Category: memories.CategoryPreference,
			Content:  content,
		})
		if err != nil {
			return user, uuid.Nil, err
		}
		if _, err := s.memories.SetPinned(ctx, m.ID, user.ID, true); err != nil {
			return user, uuid.Nil, err
		}
	}

	coachingMem, err := s.memories.Create(ctx, user.ID, memories.Input{
		Category: memories.CategoryCoaching,
		Content:  in.CoachingStyle,
	})
	if err != nil {
		return user, uuid.Nil, err
	}
	if _, err = s.memories.SetPinned(ctx, coachingMem.ID, user.ID, true); err != nil {
		return user, uuid.Nil, err
	}

	goal, err := s.goals.Create(ctx, user.ID, goals.Input{
		Title:    in.NearTermGoal,
		Category: in.GoalCategory,
	})
	if err != nil {
		return user, uuid.Nil, err
	}

	onboarded, err := s.users.MarkOnboarded(ctx, user.ID)
	if err != nil {
		return user, uuid.Nil, err
	}

	// Recorded here rather than in Skip: the funnel asks how many people
	// answered the questions, and counting a skip would answer it wrongly in
	// the flattering direction.
	s.funnel.OnboardingCompleted(ctx, onboarded.ID)

	s.startFirstWeek(ctx, onboarded, in, goal.ID)

	// Seeded last, and deliberately after MarkOnboarded: the context builder
	// reads the goal and memories written above, so the first reply is only
	// worth anything once they exist. A failure here is logged, not returned —
	// somebody who has answered three questions is onboarded whether or not a
	// provider was reachable in that moment.
	return onboarded, s.seedFirstConversation(ctx, onboarded, in), nil
}

// startFirstWeek begins the seven days on the goal just created. Like the
// first conversation, a failure is logged rather than returned: the person
// is onboarded either way, and a week can still be started from the app.
func (s *Service) startFirstWeek(ctx context.Context, user users.User, in Answers, goalID uuid.UUID) {
	if !s.FirstWeekEnabled() {
		return
	}
	template, ok := firstweek.NormalizeTemplate(in.FirstWeekTemplate)
	if !ok {
		template = firstweek.TemplateCustom
	}
	if _, err := s.firstWeek.Start(ctx, user, template, goalID); err != nil {
		s.log.Warn("could not start the first week", slog.Any("error", err),
			slog.String("user_id", user.ID.String()))
	}
}

// seedFirstConversation opens the thread and asks the coach the question the
// answers imply. Returns uuid.Nil when nothing was opened.
func (s *Service) seedFirstConversation(ctx context.Context, user users.User, in Answers) uuid.UUID {
	if s.coach == nil {
		return uuid.Nil
	}

	thread, err := s.coach.StartConversation(ctx, user.ID)
	if err != nil {
		s.log.Warn("could not open the first conversation", slog.Any("error", err),
			slog.String("user_id", user.ID.String()))
		return uuid.Nil
	}

	// SendMessage detaches generation from this request, so the redirect is not
	// held open while a model writes. The person lands on a thread already
	// being answered.
	if _, err = s.coach.SendMessage(ctx, user, thread.ID, openingMessage(in)); err != nil {
		s.log.Warn("could not seed the first conversation", slog.Any("error", err),
			slog.String("conversation_id", thread.ID.String()))
		return thread.ID
	}

	return thread.ID
}

// openingMessage is written in the person's own voice because it is stored as
// their message. Putting words in the coach's mouth that no model produced
// would make the transcript a lie.
func openingMessage(in Answers) string {
	var b strings.Builder
	b.WriteString("I am starting with Rumosol. My focus areas are ")
	b.WriteString(strings.Join(in.FocusAreas, ", "))
	b.WriteString(". The goal I am working toward is: ")
	b.WriteString(in.NearTermGoal)
	b.WriteString(". I can send a photo of where I am now, a clip of a lift, or just tell you what equipment and days I have. Where should I start, and what do you need to see?")
	return b.String()
}

// SeedForAgent prepares an account created inside the OAuth consent screen.
//
// It sits between Complete and Skip, and neither of those would do.
//
// Skip is disproven by its own evidence. It seeds nothing, and the framing
// that a skipped account "lands on a dashboard of zeros" is worse here: on the
// dashboard a person sees the zeros and can act on them. Here an *agent* reads
// them — search_goals returns [], search_knowledge returns nothing — and
// reports back that Khepri is empty. That is the persistent-memory claim
// failing on the first tool call, which is the one moment the connector exists
// to win.
//
// Running the wizard would break the one-URL promise. The browser showing the
// consent screen *is* the OAuth window, and the redirect back to the client
// has to happen from it; a client's callback listener does not wait for three
// questions.
//
// So: the smallest honest profile, and onboarded. Two pinned memories and no
// goal.
func (s *Service) SeedForAgent(ctx context.Context, user users.User, clientName string) (users.User, error) {
	if !user.NeedsOnboarding() {
		return user, nil
	}

	// A defensible prior rather than a guess: this person arrived through a
	// coding agent. Editable in Settings like any other preference.
	style := StyleText(StyleDirect)
	if _, err := s.users.UpdateProfile(ctx, user.ID, users.Profile{
		DisplayName:   user.DisplayName,
		Timezone:      user.Timezone,
		CoachingStyle: style,
	}); err != nil {
		return user, err
	}
	if err := s.pin(ctx, user.ID, memories.CategoryCoaching, style); err != nil {
		return user, err
	}

	// The load-bearing item. It records how the account came to exist and,
	// more importantly, tells the coach what it does *not* know — so the first
	// ask_coach is a coach that knows one true thing and asks for the rest,
	// which is a better first impression than a wizard and needs no new
	// machinery to produce.
	provenance := "Connected Rumosol to " + agentLabel(clientName) +
		" as an agent connector on " + s.now().Format("2 January 2006") +
		". Has not answered the onboarding questions yet — ask about focus areas " +
		"and one near-term goal before assuming any."
	if err := s.pin(ctx, user.ID, memories.CategoryPreference, provenance); err != nil {
		return user, err
	}

	onboarded, err := s.users.MarkOnboarded(ctx, user.ID)
	if err != nil {
		return user, err
	}

	// Not OnboardingCompleted. They answered nothing, and the same honesty
	// that excludes Skip from that event excludes this.
	s.funnel.AgentAccountSeeded(ctx, onboarded.ID, agentLabel(clientName))

	// Deliberately no goal and no first conversation. Inventing a goal would
	// put something in search_goals that the person never set, which is worse
	// than an empty list — an agent reading a goal its user cannot explain is
	// a bug with no cause. And there are no answers to write an opening
	// message from; seedFirstConversation writes in the person's own voice for
	// the reason openingMessage's comment gives, and their agent is about to
	// start the conversation anyway.
	return onboarded, nil
}

// pin creates a memory and pins it, which every seeding path does in pairs.
func (s *Service) pin(ctx context.Context, userID uuid.UUID, category, content string) error {
	m, err := s.memories.Create(ctx, userID, memories.Input{
		Category: category,
		Content:  content,
	})
	if err != nil {
		return err
	}
	_, err = s.memories.SetPinned(ctx, m.ID, userID, true)
	return err
}

// agentLabel is a client's self-chosen name, bounded for a memory the coach
// reads aloud. Registration is open, so the name is attacker-chosen.
func agentLabel(clientName string) string {
	name := strings.TrimSpace(clientName)
	if name == "" {
		return "an agent"
	}
	const maxLabel = 60
	if utf8.RuneCountInString(name) > maxLabel {
		return strings.TrimSpace(string([]rune(name)[:maxLabel]))
	}
	return name
}

// Skip marks onboarding finished without seeding data.
func (s *Service) Skip(ctx context.Context, user users.User) (users.User, error) {
	if !user.NeedsOnboarding() {
		return user, nil
	}
	return s.users.MarkOnboarded(ctx, user.ID)
}
