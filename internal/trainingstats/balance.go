package trainingstats

import (
	"context"
	"time"

	"github.com/NorthAIProject/north-client/internal/activity/activity"
	"github.com/NorthAIProject/north-client/internal/horizon/forecast"
	"github.com/NorthAIProject/north-client/internal/lifts/lift"
	"github.com/NorthAIProject/north-client/internal/trainingstats/tstat"
	"github.com/NorthAIProject/north-client/internal/users"
)

const (
	// DefaultBalanceWeeks and DefaultPlanWeeks are the weeks shown when none
	// are asked for: two months of sets per muscle, a quarter of the plan.
	DefaultBalanceWeeks = 8
	DefaultPlanWeeks    = 12
	// MaxWeeks is the most weeks either block shows: half the year of sets
	// the lifts slice hands over, which leaves the load baseline its run-up.
	MaxWeeks = 26

	// NeedSets is the need for a working set in the weeks shown, and
	// NeedLoadDays for more days of training history under the baseline.
	NeedSets     = "sets"
	NeedLoadDays = "load_days"
	// NeedLoadRecent is the need for recent training: there is history
	// enough, all of it too long ago to say what a usual week is now.
	NeedLoadRecent = "load_recent"
)

// Balance is the balance block: where the sets went, against where the plan
// sent them, and how the week's total sits against the person's usual.
type Balance struct {
	Imperial bool
	Location *time.Location
	// Weeks are the weeks asked for, oldest first, ending with the week
	// still running. Every week lists the same muscles in the same order.
	Weeks []BalanceWeek
	// Pairs are push against pull and upper against lower, over Weeks.
	Pairs []tstat.Pair
	Load  tstat.Load
	// Sets is the working sets logged over Weeks, and UnmappedSets those of
	// them whose exercise has no known muscles.
	Sets         int
	UnmappedSets int
	// Last is what the read is chosen from: the last finished week.
	Last tstat.BalanceRead
}

// BalanceWeek is one week's sets per muscle.
type BalanceWeek struct {
	Start   time.Time
	Muscles []tstat.MuscleDose
}

// Ready reports whether there is a working set to show.
func (b Balance) Ready() bool { return b.Sets > 0 }

// Needs is what is missing when the block is not ready.
func (b Balance) Needs() []forecast.Need {
	if b.Ready() {
		return nil
	}
	return []forecast.Need{{Code: NeedSets, Have: 0, Want: 1}}
}

// LoadNeeds is what the weekly load is missing when it is not ready.
func (b Balance) LoadNeeds() []forecast.Need {
	if b.Load.Ready() {
		return nil
	}
	if b.Load.Days >= tstat.LoadMinDays {
		// The days are there; the training in them is too old to compare with.
		return []forecast.Need{{Code: NeedLoadRecent, Have: 0, Want: 1}}
	}
	return []forecast.Need{{Code: NeedLoadDays, Have: min(b.Load.Days, tstat.LoadMinDays), Want: tstat.LoadMinDays}}
}

// Balance is the person's sets per muscle over the last weeks weeks, the
// running one included.
//
// Done sets are counted as the fatigue model counts them (lift.MuscleWeights,
// from the lifts slice's own weights): one for a muscle an exercise drives,
// a fraction for one that assists. Planned sets are counted the same way
// from the plan version in force each week, at that week's volume.
func (s *Service) Balance(ctx context.Context, user users.User, weeks int) (Balance, error) {
	sets, weights, now, err := s.src.Lifts.History(ctx, user)
	if err != nil {
		return Balance{}, err
	}
	imperial, err := s.imperial(ctx, user)
	if err != nil {
		return Balance{}, err
	}
	loc := user.Location()
	// One week more than is shown: the first week's "previous", and the
	// last finished week when only the running one is asked for.
	starts := weekStarts(now, loc, weeks+1)
	shown := starts[1:]
	last := starts[len(starts)-2]
	end := starts[len(starts)-1].AddDate(0, 0, 7)

	inWeeks := make([]lift.Set, 0, len(sets))
	var slugs []string
	seen := map[string]bool{}
	for _, set := range lift.Working(sets) {
		if set.PerformedAt.Before(starts[0]) || set.PerformedAt.After(now) {
			continue
		}
		inWeeks = append(inWeeks, set)
		if set.ExerciseSlug != "" && !seen[set.ExerciseSlug] {
			seen[set.ExerciseSlug] = true
			slugs = append(slugs, set.ExerciseSlug)
		}
	}
	plan, err := s.planned(ctx, user, starts[0], end, now, slugs)
	if err != nil {
		return Balance{}, err
	}

	done := tstat.DoneByMuscle(inWeeks, weights, loc)
	planned := map[string]map[string]float64{}
	plannedUnmapped := map[string]int{}
	for _, start := range starts {
		if exercises := plan.exercises(start, time.Time{}); exercises != nil {
			planned[tstat.WeekKey(start)], plannedUnmapped[tstat.WeekKey(start)] = tstat.PlannedByMuscle(exercises)
		}
	}

	out := Balance{Imperial: imperial, Location: loc}
	var named []map[string]float64
	for _, start := range shown {
		named = append(named, done.Sets[tstat.WeekKey(start)], planned[tstat.WeekKey(start)])
	}
	muscles := tstat.MuscleOrder(named...)
	for i, start := range shown {
		key := tstat.WeekKey(start)
		out.Weeks = append(out.Weeks, BalanceWeek{
			Start:   start,
			Muscles: tstat.Doses(muscles, done.Sets[key], planned[key], done.Sets[tstat.WeekKey(starts[i])]),
		})
		out.UnmappedSets += done.Unmapped[key]
	}

	var tally tstat.Tally
	lastSets := 0
	for _, set := range inWeeks {
		week := activity.WeekStart(set.PerformedAt, loc)
		if tstat.WeekKey(week) == tstat.WeekKey(last) {
			lastSets++
		}
		if week.Before(shown[0]) {
			continue
		}
		out.Sets++
		tally.Done(plan.look.primaryOf(set.ExerciseSlug, weights), 1)
	}
	for _, start := range shown {
		for _, e := range plan.exercises(start, time.Time{}) {
			tally.Planned(e.Primary, e.Sets)
		}
	}
	out.Pairs = tally.Pairs()
	out.Load = tstat.LoadOf(tstat.DailySets(sets, loc, now), shown, loc, now)

	lastKey := tstat.WeekKey(last)
	out.Last = tstat.BalanceRead{
		HasSets:  out.Ready(),
		WeekSets: lastSets,
		Week: tstat.Doses(tstat.MuscleOrder(done.Sets[lastKey], planned[lastKey]),
			done.Sets[lastKey], planned[lastKey], nil),
		Unmapped:        out.UnmappedSets,
		PlannedUnmapped: plannedUnmapped[lastKey],
	}
	return out, nil
}
