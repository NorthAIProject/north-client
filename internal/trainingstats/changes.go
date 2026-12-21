package trainingstats

import (
	"context"
	"errors"
	"time"

	"github.com/NorthAIProject/north-client/internal/activity/activity"
	"github.com/NorthAIProject/north-client/internal/horizon/forecast"
	"github.com/NorthAIProject/north-client/internal/shared/timerange"
	"github.com/NorthAIProject/north-client/internal/trainingstats/tstat"
	"github.com/NorthAIProject/north-client/internal/users"
)

// ErrMonth is a month that is not YYYY-MM, or has not started yet.
var ErrMonth = errors.New("trainingstats: month must be YYYY-MM and not in the future")

// NeedChangesData is the need for something measured in both months.
const NeedChangesData = "changes_data"

// Changes is the changes block: what moved between a month and the one
// before it.
type Changes struct {
	Imperial bool
	// Month is the first of the month, local midnight.
	Month time.Time
	// Running is true for the month still under way, which is compared day
	// for day (tstat.MonthPeriods).
	Running  bool
	Current  tstat.Period
	Previous tstat.Period
	// Comparable is false when nothing was measured in both periods.
	Comparable bool
	// Items are the changes past their noise floors, biggest first.
	Items []tstat.Change
}

// Ready reports whether there was anything to compare. A month with nothing
// over a floor is ready, and says so.
func (c Changes) Ready() bool { return c.Comparable }

// Needs is what is missing when the block is not ready.
func (c Changes) Needs() []forecast.Need {
	if c.Ready() {
		return nil
	}
	return []forecast.Need{{Code: NeedChangesData, Have: 0, Want: 1}}
}

// Read is what the block's read is chosen from.
func (c Changes) Read() tstat.ChangesRead {
	return tstat.ChangesRead{
		Comparable: c.Comparable, Items: len(c.Items), Running: c.Running,
		Days: c.Current.Days(), PreviousDays: c.Previous.Days(),
	}
}

// setHistory is how far back Lifts.History reads: a year of sets.
const setHistory = 365 * 24 * time.Hour

// Changes compares the month named YYYY-MM with the month before it, and
// keeps the few things that moved by more than their noise.
//
// With no month named it is the current one, or the one before while the
// current is under tstat.MinChangeDays old. Asked for by name that early, the
// current month is not comparable yet.
//
// Each family is measured as its own block measures it: a lift's best
// adjusted estimated max, sets per muscle by lift.MuscleWeights, sessions by
// the plan block's weeks, weight by the body block's trend. A thing is
// compared only when it was measured in both periods.
func (s *Service) Changes(ctx context.Context, user users.User, month string) (Changes, error) {
	sets, weights, now, err := s.src.Lifts.History(ctx, user)
	if err != nil {
		return Changes{}, err
	}
	loc := user.Location()
	first := timerange.StartOfMonth(now.In(loc))
	if month == "" && now.In(loc).Day() < tstat.MinChangeDays {
		first = first.AddDate(0, -1, 0)
	}
	if month != "" {
		parsed, parseErr := time.ParseInLocation("2006-01", month, loc)
		if parseErr != nil || parsed.After(now) {
			return Changes{}, ErrMonth
		}
		first = parsed
	}
	imperial, err := s.imperial(ctx, user)
	if err != nil {
		return Changes{}, err
	}
	out := Changes{Imperial: imperial, Month: first}
	out.Current, out.Previous, out.Running = tstat.MonthPeriods(first, now)
	if out.Current.Days() < tstat.MinChangeDays {
		return out, nil
	}

	var found []tstat.Change

	// The sets read reach back a year. A month whose month before starts
	// earlier than that would be set against part of a period, so its sets
	// are not compared at all.
	if out.Previous.Since.Before(now.Add(-setHistory)) {
		sets = nil
	}

	// Strength: the best day of each lift trained in both periods.
	for _, h := range forecast.LiftHistories(sets) {
		from, was := tstat.BestIn(h.Points, out.Previous)
		to, is := tstat.BestIn(h.Points, out.Current)
		if was && is {
			found = append(found, tstat.Change{Family: tstat.FamilyStrength, Key: h.Key, Name: h.Name, From: from, To: to})
		}
	}

	// Dose: every muscle trained in either period, when both hold sets.
	before, setsBefore := tstat.SetsPerWeek(sets, weights, out.Previous)
	after, setsAfter := tstat.SetsPerWeek(sets, weights, out.Current)
	if setsBefore > 0 && setsAfter > 0 {
		for _, m := range tstat.MuscleOrder(before, after) {
			found = append(found, tstat.Change{Family: tstat.FamilyDose, Key: m, From: before[m], To: after[m]})
		}
	}

	// Adherence: finished weeks, each in the month its Monday is in.
	var starts []time.Time
	for start := activity.WeekStart(out.Previous.Since, loc); start.Before(out.Current.Until); start = start.AddDate(0, 0, 7) {
		starts = append(starts, start)
	}
	weeks, _, err := s.planWeeks(ctx, user, sets, starts, now)
	if err != nil {
		return Changes{}, err
	}
	var weeksBefore, weeksAfter []tstat.PlanWeek
	for _, w := range weeks {
		switch {
		case out.Previous.Holds(w.Start):
			weeksBefore = append(weeksBefore, w)
		case out.Current.Holds(w.Start):
			weeksAfter = append(weeksAfter, w)
		}
	}
	from, was := tstat.Summarize(weeksBefore).SessionsPct()
	to, is := tstat.Summarize(weeksAfter).SessionsPct()
	if was && is {
		found = append(found, tstat.Change{Family: tstat.FamilyAdherence, Key: "sessions", From: float64(from), To: float64(to)})
	}

	// Body: the trend at the last weigh-in of each period. The weights are
	// read from where the body block reads them, so the trend is its trend.
	lead := Window(timerange.KeyYear, loc, now).Since.Add(-trendLead)
	if earlier := out.Previous.Since.Add(-trendLead); earlier.Before(lead) {
		lead = earlier
	}
	weighIns, _, err := s.gather(ctx, user, lead, now)
	if err != nil {
		return Changes{}, err
	}
	var daily []forecast.Point
	for _, p := range forecast.DailyMeans(weighIns) {
		if !p.At.After(now) {
			daily = append(daily, p)
		}
	}
	trend := tstat.Trend(daily)
	if from, was := tstat.LastIn(trend, out.Previous); was {
		if to, is := tstat.LastIn(trend, out.Current); is {
			found = append(found, tstat.Change{Family: tstat.FamilyBody, Key: "trend_weight", From: from, To: to})
		}
	}

	out.Comparable = len(found) > 0
	out.Items = tstat.Rank(found)
	return out, nil
}
