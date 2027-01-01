package reports

import (
	"context"
	"fmt"
	"time"

	"github.com/NorthAIProject/north-client/internal/activity"
	"github.com/NorthAIProject/north-client/internal/goals"
	"github.com/NorthAIProject/north-client/internal/hydration"
	"github.com/NorthAIProject/north-client/internal/insights"
	"github.com/NorthAIProject/north-client/internal/meals"
	"github.com/NorthAIProject/north-client/internal/memories"
	apperr "github.com/NorthAIProject/north-client/internal/shared/errors"
	"github.com/NorthAIProject/north-client/internal/shared/timerange"
	"github.com/NorthAIProject/north-client/internal/users"
)

// InsightsContext is the production ContextLoader.
//
// It reads through internal/insights rather than through the eight slices
// directly, because insights already answers exactly the question a weekly
// review asks — "what happened between these two instants" — over a
// timerange.Range, and it already does so concurrently. A second traversal of
// the same slices would be a second thing to keep correct.
//
// Nutrition and remembered facts are not part of insights and are read here.
type InsightsContext struct {
	insights *insights.Service
	meals    *meals.TrackMealProgressService
	memories *memories.Service
}

// NewInsightsContext wires the loader. Any dependency may be nil: a deployment
// that has not built one of these slices should produce a review missing that
// section, not a review that fails.
func NewInsightsContext(
	in *insights.Service,
	m *meals.TrackMealProgressService,
	mem *memories.Service,
) *InsightsContext {
	return &InsightsContext{insights: in, meals: m, memories: mem}
}

var _ ContextLoader = (*InsightsContext)(nil)

// Load collects the week.
//
// Every section is optional and an empty one is not an error: a person who
// logged nothing but check-ins should get a review about check-ins, not a
// failed job. What must not happen is the opposite — a week full of records
// rendering as "(none recorded)" because a dependency was never wired.
func (l *InsightsContext) Load(ctx context.Context, user users.User, start, end time.Time) (ReviewContext, error) {
	rg := timerange.Between(localDay(start, user.Location()), localDay(end, user.Location()))

	var out ReviewContext

	if l.insights != nil {
		if err := l.loadInsights(ctx, user, rg, &out); err != nil {
			return ReviewContext{}, err
		}
	}

	if l.meals != nil {
		nutrition, err := l.loadNutrition(ctx, user, rg)
		if err != nil {
			return ReviewContext{}, err
		}
		out.Nutrition = nutrition
	}

	if err := l.addMemories(ctx, user, &out); err != nil {
		return ReviewContext{}, err
	}
	return out, nil
}

// LoadDay collects what the briefing for day may speak about: the day before
// it, which is over, and the night between. Nothing logged on day itself is
// read, because the briefing is written once and the day goes on changing.
func (l *InsightsContext) LoadDay(ctx context.Context, user users.User, day time.Time) (ReviewContext, error) {
	today := localDay(day, user.Location())
	yesterday := timerange.Between(timerange.AddDays(today, -1), today)

	var out ReviewContext
	if l.insights != nil {
		if err := l.loadYesterday(ctx, user, yesterday, &out); err != nil {
			return ReviewContext{}, err
		}
	}
	if l.meals != nil {
		nutrition, err := l.loadNutrition(ctx, user, yesterday)
		if err != nil {
			return ReviewContext{}, err
		}
		out.Nutrition = nutrition
	}
	if err := l.addMemories(ctx, user, &out); err != nil {
		return ReviewContext{}, err
	}
	return out, nil
}

// localDay is where a report's stored date begins for somebody in loc. The
// column is a calendar date that reads back as midnight UTC, so only its own
// year, month and day count: converted as an instant it is the day before for
// everyone west of UTC.
func localDay(date time.Time, loc *time.Location) time.Time {
	y, m, d := date.Date()
	return timerange.StartOfDay(time.Date(y, m, d, 12, 0, 0, 0, loc))
}

func (l *InsightsContext) addMemories(ctx context.Context, user users.User, out *ReviewContext) error {
	if l.memories != nil {
		facts, err := l.loadMemories(ctx, user)
		if err != nil {
			return err
		}
		out.Memories = facts
	}
	return nil
}

// loadYesterday fills a briefing's goals, yesterday's check-in, training and
// water, and last night's sleep. No streaks, tallies or habits: those are live
// on the same screen, and would contradict a text written at seven.
func (l *InsightsContext) loadYesterday(
	ctx context.Context, user users.User, yesterday timerange.Range, out *ReviewContext,
) error {
	progress, err := l.insights.Progress(ctx, user, yesterday)
	if err != nil {
		return err
	}
	for _, g := range progress.Active {
		out.Goals = append(out.Goals, aim(g))
	}
	for _, note := range progress.Notes {
		out.Goals = append(out.Goals, formatGoalNote(note.GoalTitle, note.Note, nil))
	}

	mind, err := l.insights.Mind(ctx, user, yesterday)
	if err != nil {
		return err
	}
	for _, c := range mind.CheckIns {
		out.CheckIns = append(out.CheckIns, c.Summary())
	}
	for _, entry := range mind.Journal {
		out.CheckIns = append(out.CheckIns, "Journal — "+entry.Summary())
	}

	// Training is listed by when it ended and sleep by the morning it ended
	// on, so both are read through today and kept by date.
	throughToday := timerange.Between(yesterday.Since, timerange.AddDays(yesterday.Until, 1))
	training, err := l.insights.Training(ctx, user, throughToday)
	if err != nil {
		return err
	}
	for _, sess := range training.Sessions {
		if sess.EndedAt == nil || !yesterday.Contains(sess.StartedAt) {
			continue
		}
		name := sess.ActivityCode
		if met, ok := activity.LookupMET(sess.ActivityCode); ok {
			name = met.Name
		}
		out.Training = append(out.Training,
			fmt.Sprintf("Yesterday: %s, %d min", name, int(sess.Elapsed(*sess.EndedAt).Minutes())))
	}

	body, err := l.insights.Body(ctx, user, throughToday)
	if err != nil {
		return err
	}
	for _, day := range body.Hydration {
		if day.TotalML > 0 && sameDate(day.Date, yesterday.Since) {
			out.Hydration = append(out.Hydration, waterLine(day))
		}
	}
	for _, night := range body.Nights {
		if sameDate(night.LocalDate, yesterday.Until) {
			out.Sleep = append(out.Sleep, "Last night, "+night.Summary())
		}
	}
	return nil
}

// aim is a goal without its tally or latest note: both move during the day, and
// yesterday's notes are listed on their own.
func aim(g goals.Goal) string {
	g.MilestoneTotal, g.MilestoneDone, g.LatestUpdate = 0, 0, nil
	return g.Summary()
}

func sameDate(a, b time.Time) bool { return a.Format(time.DateOnly) == b.Format(time.DateOnly) }

// waterLine dates a day's water. Day.Summary says "today", which is only true
// of one of a week's lines.
func waterLine(day hydration.Day) string {
	return fmt.Sprintf("%s: %.1fL of a %.1fL target",
		day.Date.Format("2 Jan"), float64(day.TotalML)/1000, float64(day.TargetML)/1000)
}

// loadInsights fills goals, check-ins, training, sleep, hydration and habits.
//
// Sequential rather than concurrent: insights already runs its own errgroup
// inside each of these four calls, and a weekly review is a background job
// where four round trips cost nothing anybody is waiting on.
func (l *InsightsContext) loadInsights(
	ctx context.Context, user users.User, rg timerange.Range, out *ReviewContext,
) error {
	progress, err := l.insights.Progress(ctx, user, rg)
	if err != nil {
		return err
	}
	for _, g := range progress.Active {
		out.Goals = append(out.Goals, g.Summary())
	}
	for _, g := range progress.Opened {
		out.Goals = append(out.Goals, "Opened this week: "+g.Summary())
	}
	for _, note := range progress.Notes {
		out.Goals = append(out.Goals, formatGoalNote(note.GoalTitle, note.Note, note.Progress))
	}
	if progress.Overdue > 0 {
		out.Goals = append(out.Goals,
			fmt.Sprintf("%d milestone(s) are past their target date", progress.Overdue))
	}

	mind, err := l.insights.Mind(ctx, user, rg)
	if err != nil {
		return err
	}
	for _, c := range mind.CheckIns {
		out.CheckIns = append(out.CheckIns, c.Summary())
	}
	if progress.Streak > 0 {
		out.CheckIns = append(out.CheckIns,
			fmt.Sprintf("Current check-in streak: %d day(s)", progress.Streak))
	}
	for _, entry := range mind.Journal {
		out.CheckIns = append(out.CheckIns, "Journal — "+entry.Summary())
	}

	training, err := l.insights.Training(ctx, user, rg)
	if err != nil {
		return err
	}
	if len(training.Sessions) > 0 {
		out.Training = append(out.Training,
			fmt.Sprintf("%d logged session(s) this week", len(training.Sessions)))
	}
	if training.Calories > 0 {
		out.Training = append(out.Training,
			fmt.Sprintf("~%.0f kcal burned (previous week: ~%.0f kcal)", training.Calories, training.Prior))
	}

	body, err := l.insights.Body(ctx, user, rg)
	if err != nil {
		return err
	}
	// Only days with something logged. A run of "drank nothing" lines would
	// crowd out the week's actual signal, and the absence is already legible
	// from a short list against a seven-day window.
	for _, day := range body.Hydration {
		if day.TotalML > 0 {
			out.Hydration = append(out.Hydration, waterLine(day))
		}
	}
	if body.SleepTrend.Nights > 0 {
		out.Sleep = append(out.Sleep, body.SleepTrend.Summary())
	}
	for _, night := range body.Nights {
		out.Sleep = append(out.Sleep, night.Summary())
	}
	for _, st := range body.Habits {
		out.Habits = append(out.Habits, st.Summary())
	}

	return nil
}

// loadNutrition reports the days in rg with food logged, against the macro
// goal. Without a goal there is nothing to measure against, which costs this
// section and not the report.
func (l *InsightsContext) loadNutrition(
	ctx context.Context, user users.User, rg timerange.Range,
) ([]string, error) {
	// ForRange includes its last day; rg does not.
	days, err := l.meals.ForRange(ctx, user.ID, rg.Since, timerange.AddDays(rg.Until, -1))
	if apperr.Is(err, apperr.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	out := make([]string, 0, len(days))
	for _, day := range days {
		if day.Logged.Calories > 0 {
			out = append(out, day.Summary())
		}
	}
	return out, nil
}

// loadMemories is the standing profile, not the week: a durable fact about
// somebody is context for reading their week, whenever it was recorded.
func (l *InsightsContext) loadMemories(ctx context.Context, user users.User) ([]string, error) {
	approved, err := l.memories.ListApproved(ctx, user.ID)
	if err != nil {
		return nil, err
	}

	out := make([]string, 0, len(approved))
	for _, m := range approved {
		if m.Excluded || m.IsSuperseded() {
			continue
		}
		out = append(out, m.Summary())
	}
	return out, nil
}

func formatGoalNote(title, note string, progress *int) string {
	if progress != nil {
		return fmt.Sprintf("Note on %q: %s (%d%%)", title, note, *progress)
	}
	return fmt.Sprintf("Note on %q: %s", title, note)
}
