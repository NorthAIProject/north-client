package tstat

import (
	"time"

	"github.com/NorthAIProject/north-client/internal/lifts/lift"
)

// Adherence is the plan against what was done, a week at a time. Sessions
// are counted by activity.PlanAdherence, the same count the insights page
// shows, so the two agree; what is added here is the sets, and which weeks
// met the plan.

// PlanWeek is one week of the plan.
type PlanWeek struct {
	Start time.Time
	// HasPlan is false for a week before the person's first plan.
	HasPlan bool
	// Complete is false for the week still running.
	Complete bool
	// Planned and Done are plan days and how many of them were finished.
	Planned int
	Done    int
	// SetsPrescribed and SetsDone are SetsDone's two answers.
	SetsPrescribed int
	SetsDone       int
}

// OnTarget reports a week whose every planned session was done. A week that
// planned nothing is not on target; nor is it off it (see Counted).
func (w PlanWeek) OnTarget() bool { return w.Planned > 0 && w.Done >= w.Planned }

// Counted reports whether the week is judged at all: it had a plan, it asked
// for at least one session, and it is over. A week before the first plan or
// a rest week is left out, not failed, and the running week is not judged
// until it ends.
func (w PlanWeek) Counted() bool { return w.HasPlan && w.Complete && w.Planned > 0 }

// Adherence is the counted weeks added up.
type Adherence struct {
	WeeksCounted  int
	WeeksOnTarget int
	// Planned, Done, SetsPrescribed and SetsDone are totals over the counted
	// weeks only.
	Planned        int
	Done           int
	SetsPrescribed int
	SetsDone       int
}

// Summarize adds up the weeks that are Counted.
func Summarize(weeks []PlanWeek) Adherence {
	var out Adherence
	for _, w := range weeks {
		if !w.Counted() {
			continue
		}
		out.WeeksCounted++
		if w.OnTarget() {
			out.WeeksOnTarget++
		}
		out.Planned += w.Planned
		out.Done += w.Done
		out.SetsPrescribed += w.SetsPrescribed
		out.SetsDone += w.SetsDone
	}
	return out
}

// SessionsPct is the share of planned sessions done, in whole percent. False
// with nothing planned.
func (a Adherence) SessionsPct() (int, bool) { return pct(a.Done, a.Planned) }

// SetsPct is the share of prescribed sets done, in whole percent. False with
// nothing prescribed.
func (a Adherence) SetsPct() (int, bool) { return pct(a.SetsDone, a.SetsPrescribed) }

func pct(done, of int) (int, bool) {
	if of <= 0 {
		return 0, false
	}
	return (100*done + of/2) / of, true
}

// SetsDone is how many sets a week prescribed and how many of them were
// done. sets are the sets logged in that week; warm-ups are not counted.
//
// A logged set is one of an exercise's when it carries the exercise's key or
// one of its Also keys, by catalogue slug or by name as typed, so the
// substitute the plan names counts as the exercise it stands in for. An
// exercise prescribed on two days is one exercise with the two days' sets.
//
// Done is capped at prescribed for each exercise: six sets of one lift do
// not make up for three skipped on another, and the share never passes 100.
func SetsDone(exercises []PlannedExercise, sets []lift.Set) (prescribed, done int) {
	type group struct{ prescribed, done int }
	var groups []*group
	// own is each exercise by its own key; byKey adds the other keys a set
	// of it may carry. A key two exercises share (the same substitute named
	// by both) goes to the first, so their caps stay separate.
	own := map[string]*group{}
	byKey := map[string]*group{}
	for _, e := range exercises {
		g := own[e.Key]
		if g == nil {
			g = &group{}
			own[e.Key] = g
			groups = append(groups, g)
		}
		g.prescribed += e.Sets
	}
	for _, e := range exercises {
		byKey[e.Key] = own[e.Key]
	}
	for _, e := range exercises {
		for _, k := range e.Also {
			if k != "" && byKey[k] == nil {
				byKey[k] = own[e.Key]
			}
		}
	}
	for _, s := range lift.Working(sets) {
		g := byKey[s.ExerciseSlug]
		if s.ExerciseSlug == "" || g == nil {
			g = byKey[nameKey(s.ExerciseName)]
		}
		if g != nil {
			g.done++
		}
	}
	for _, g := range groups {
		prescribed += g.prescribed
		done += min(g.done, g.prescribed)
	}
	return prescribed, done
}
