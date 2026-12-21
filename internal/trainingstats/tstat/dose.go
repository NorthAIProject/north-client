package tstat

import (
	"math"
	"sort"
	"strings"
	"time"

	"github.com/NorthAIProject/north-client/internal/activity/activity"
	"github.com/NorthAIProject/north-client/internal/lifts/lift"
	"github.com/NorthAIProject/north-client/internal/workouts/plan"
)

// Dose is how many sets each muscle got in a week, against how many the
// plan asked for. A set counts 1 toward a muscle it drives and
// lift.SecondaryWeight toward one that assists (lift.MuscleWeights), on both
// sides, so the two are in the same unit.

// The band around a week's planned sets. Inside it the week did about what
// the plan asked; the plan is a target, not a number to hit exactly.
const (
	BandLow  = 0.8
	BandHigh = 1.2
)

// WeekKey names a week by its Monday, the way activity.Schedule does.
func WeekKey(weekStart time.Time) string { return weekStart.Format(time.DateOnly) }

// Done is the working sets of each week, by muscle.
type Done struct {
	// Sets is fractional sets per muscle, by WeekKey.
	Sets map[string]map[string]float64
	// Unmapped is the working sets of each week whose exercise has no known
	// muscles: typed in rather than picked from the catalogue. They are in
	// no muscle's count.
	Unmapped map[string]int
}

// DoneByMuscle counts working sets per muscle per week. A week is Monday to
// Monday in loc, the person's own zone (activity.WeekStart): a set late on
// Sunday night belongs to the week the person was in, not to UTC's.
func DoneByMuscle(sets []lift.Set, weights lift.Weights, loc *time.Location) Done {
	out := Done{Sets: map[string]map[string]float64{}, Unmapped: map[string]int{}}
	for _, s := range lift.Working(sets) {
		week := WeekKey(activity.WeekStart(s.PerformedAt, loc))
		muscles := weights[s.ExerciseSlug]
		if len(muscles) == 0 {
			out.Unmapped[week]++
			continue
		}
		if out.Sets[week] == nil {
			out.Sets[week] = map[string]float64{}
		}
		for m, w := range muscles {
			out.Sets[week][m] += w
		}
	}
	return out
}

// PlannedExercise is one exercise of a week as the plan asks for it.
type PlannedExercise struct {
	// Key is the lift's key (lift.KeyFor of its catalogue slug and name), and
	// Also the other keys a logged set of it may carry: the catalogue slug
	// its name resolves to, its name as typed, and its substitute's.
	Key  string
	Also []string
	// Sets is the sets asked for that week, after the week's volume.
	Sets int
	// Primary and Secondary are the muscles it trains, prime mover first.
	// Both empty when neither the plan nor the catalogue knows.
	Primary   []string
	Secondary []string
}

// Mapped reports whether the exercise's muscles are known.
func (e PlannedExercise) Mapped() bool { return len(e.Primary)+len(e.Secondary) > 0 }

// PlannedByMuscle is the sets a week's exercises ask of each muscle, counted
// as DoneByMuscle counts them. An exercise with no known muscles is in no
// muscle's count; unmapped says how many such exercises there were, so the
// gap can be stated rather than hidden.
func PlannedByMuscle(exercises []PlannedExercise) (planned map[string]float64, unmapped int) {
	planned = map[string]float64{}
	for _, e := range exercises {
		if !e.Mapped() {
			unmapped++
			continue
		}
		for m, w := range lift.MuscleWeights(e.Primary, e.Secondary) {
			planned[m] += w * float64(e.Sets)
		}
	}
	return planned, unmapped
}

// Band is the range around planned sets that counts as doing what the plan
// asked, to one decimal place.
func Band(planned float64) (low, high float64) {
	return round1(planned * BandLow), round1(planned * BandHigh)
}

// MuscleDose is one muscle in one week.
type MuscleDose struct {
	Muscle string
	// Sets is the working sets done.
	Sets float64
	// Planned is what the plan asked for; HasPlan is false in a week with no
	// plan, when Planned means nothing.
	Planned float64
	HasPlan bool
	// Previous is Sets of the week before.
	Previous float64
}

// Position against the band. Empty without a plan, or when the plan asks
// nothing of the muscle.
const (
	DoseBelow  = "below"
	DoseInside = "inside"
	DoseAbove  = "above"
)

// Position reports where the week's sets sit against the planned band.
func (d MuscleDose) Position() string {
	if !d.HasPlan || d.Planned <= 0 {
		return ""
	}
	low, high := Band(d.Planned)
	switch sets := round1(d.Sets); {
	case sets < low:
		return DoseBelow
	case sets > high:
		return DoseAbove
	default:
		return DoseInside
	}
}

// Doses lays one week out as a row per muscle, in the order of muscles.
// planned is nil for a week with no plan.
func Doses(muscles []string, done, planned, previous map[string]float64) []MuscleDose {
	out := make([]MuscleDose, 0, len(muscles))
	for _, m := range muscles {
		out = append(out, MuscleDose{
			Muscle: m, Sets: done[m], Planned: planned[m], HasPlan: planned != nil, Previous: previous[m],
		})
	}
	return out
}

// MuscleOrder is every muscle named in any of the maps, in the canonical
// order of plan.MuscleGroups, with any key outside it after, by name. One
// order for every week, so a chart's rows do not move.
func MuscleOrder(weeks ...map[string]float64) []string {
	seen := map[string]bool{}
	for _, w := range weeks {
		for m, v := range w {
			if v > 0 {
				seen[m] = true
			}
		}
	}
	out := make([]string, 0, len(seen))
	for _, m := range plan.MuscleGroups {
		if seen[m] {
			out = append(out, m)
			delete(seen, m)
		}
	}
	rest := make([]string, 0, len(seen))
	for m := range seen {
		rest = append(rest, m)
	}
	sort.Strings(rest)
	return append(out, rest...)
}

// nameKey is a typed exercise name as a lift key.
func nameKey(name string) string { return strings.ToLower(strings.TrimSpace(name)) }

func round1(v float64) float64 { return math.Round(v*10) / 10 }
