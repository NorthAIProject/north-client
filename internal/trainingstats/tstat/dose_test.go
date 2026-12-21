package tstat_test

import (
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/NorthAIProject/north-client/internal/lifts/lift"
	"github.com/NorthAIProject/north-client/internal/shared/i18n"
	"github.com/NorthAIProject/north-client/internal/trainingstats/tstat"
	"github.com/NorthAIProject/north-client/internal/workouts/plan"
)

var locales = []string{"en", "es", "pt-PT", "pt-BR"}

// work is n working sets of an exercise at a moment.
func work(slug, name string, when time.Time, n int) []lift.Set {
	out := make([]lift.Set, n)
	for i := range out {
		out[i] = lift.Set{ExerciseSlug: slug, ExerciseName: name, Kind: lift.KindWork, WeightKg: 60, Reps: 8, PerformedAt: when}
	}
	return out
}

var weights = lift.Weights{
	"bench-press": lift.MuscleWeights([]string{"chest"}, []string{"triceps", "delts"}),
	"barbell-row": lift.MuscleWeights([]string{"lats", "rhomboids"}, []string{"biceps"}),
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestDoneByMuscleCountsFractionalSetsInThePersonsWeek(t *testing.T) {
	lisbon, err := time.LoadLocation("Europe/Lisbon")
	if err != nil {
		t.Fatal(err)
	}
	auckland, err := time.LoadLocation("Pacific/Auckland")
	if err != nil {
		t.Fatal(err)
	}
	// Sunday 15 November 2026, 23:30 in Lisbon: Monday already in Auckland.
	late := time.Date(2026, 11, 15, 23, 30, 0, 0, lisbon)
	var sets []lift.Set
	sets = append(sets, work("bench-press", "Bench Press", late, 3)...)
	sets = append(sets, work("barbell-row", "Barbell Row", late, 2)...)
	sets = append(sets, work("", "Sled Push", late, 4)...)
	sets = append(sets, lift.Set{ExerciseSlug: "bench-press", Kind: lift.KindWarmup, PerformedAt: late})

	cases := []struct {
		name string
		loc  *time.Location
		week string
	}{
		{"in Lisbon it is still the old week", lisbon, "2026-11-09"},
		{"in Auckland it is the new one", auckland, "2026-11-16"},
		{"nil is UTC", nil, "2026-11-09"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := tstat.DoneByMuscle(sets, weights, tc.loc)
			if len(got.Sets) != 1 || got.Sets[tc.week] == nil {
				t.Fatalf("weeks = %v, want only %s", got.Sets, tc.week)
			}
			want := map[string]float64{"chest": 3, "triceps": 1.2, "delts": 1.2, "lats": 2, "rhomboids": 2, "biceps": 0.8}
			for m, v := range want {
				if !near(got.Sets[tc.week][m], v) {
					t.Errorf("%s = %v, want %v", m, got.Sets[tc.week][m], v)
				}
			}
			if len(got.Sets[tc.week]) != len(want) {
				t.Errorf("muscles = %v", got.Sets[tc.week])
			}
			if got.Unmapped[tc.week] != 4 {
				t.Errorf("unmapped = %d, want the 4 sled pushes", got.Unmapped[tc.week])
			}
		})
	}
}

func TestPlannedByMuscleCountsAsDoneDoesAndReportsWhatItCannot(t *testing.T) {
	planned, unmapped := tstat.PlannedByMuscle([]tstat.PlannedExercise{
		{Key: "bench-press", Sets: 4, Primary: []string{"chest"}, Secondary: []string{"triceps"}},
		{Key: "dips", Sets: 3, Primary: []string{"triceps", "chest"}},
		{Key: "mystery machine", Sets: 5},
	})
	if unmapped != 1 {
		t.Errorf("unmapped = %d, want 1", unmapped)
	}
	if !near(planned["chest"], 7) || !near(planned["triceps"], 4*lift.SecondaryWeight+3) || len(planned) != 2 {
		t.Errorf("planned = %v", planned)
	}
}

func TestBandAndPosition(t *testing.T) {
	cases := []struct {
		sets, planned float64
		hasPlan       bool
		low, high     float64
		want          string
	}{
		{10, 10, true, 8, 12, tstat.DoseInside},
		{8, 10, true, 8, 12, tstat.DoseInside},
		{7.9, 10, true, 8, 12, tstat.DoseBelow},
		{12, 10, true, 8, 12, tstat.DoseInside},
		{12.1, 10, true, 8, 12, tstat.DoseAbove},
		{5, 7.2, true, 5.8, 8.6, tstat.DoseBelow},
		{3, 0, true, 0, 0, ""},
		{3, 10, false, 8, 12, ""},
	}
	for _, tc := range cases {
		low, high := tstat.Band(tc.planned)
		if low != tc.low || high != tc.high {
			t.Errorf("Band(%v) = %v, %v, want %v, %v", tc.planned, low, high, tc.low, tc.high)
		}
		got := tstat.MuscleDose{Sets: tc.sets, Planned: tc.planned, HasPlan: tc.hasPlan}.Position()
		if got != tc.want {
			t.Errorf("%v sets against %v planned (plan %v) = %q, want %q", tc.sets, tc.planned, tc.hasPlan, got, tc.want)
		}
	}
}

func TestMuscleOrderIsCanonicalAndDosesFollowIt(t *testing.T) {
	done := map[string]float64{"chest": 6, "quads": 4, "tibialis": 2, "abs": 0}
	planned := map[string]float64{"lats": 5, "chest": 8}
	order := tstat.MuscleOrder(done, planned, nil)
	if want := []string{"quads", "lats", "chest", "tibialis"}; !reflect.DeepEqual(order, want) {
		t.Fatalf("order = %v, want %v", order, want)
	}
	with := tstat.Doses(order, done, planned, map[string]float64{"quads": 9})
	if with[0] != (tstat.MuscleDose{Muscle: "quads", Sets: 4, HasPlan: true, Previous: 9}) {
		t.Errorf("quads = %+v", with[0])
	}
	if without := tstat.Doses(order, done, nil, nil); without[2].HasPlan {
		t.Error("a week with no plan must not claim one")
	}
}

// Every muscle the plan schema allows has to fall somewhere, even if that
// is deliberately on neither side: a key added to plan.MuscleGroups without
// a decision here would quietly drop its sets from both pairs.
func TestEveryMuscleGroupHasASide(t *testing.T) {
	neither := map[string]bool{"abs": true, "serratus": true, "neck": true, "adductors": true}
	trunk := map[string]bool{"abs": true}
	for _, m := range plan.MuscleGroups {
		pattern, region := tstat.PatternOf([]string{m}), tstat.RegionOf([]string{m})
		if (pattern == "") != neither[m] {
			t.Errorf("%s: pattern %q; decide push, pull or neither for it in pattern.go and here", m, pattern)
		}
		if (region == "") != trunk[m] {
			t.Errorf("%s: region %q; decide upper, lower or neither for it in pattern.go and here", m, region)
		}
		for _, tag := range locales {
			if label := tstat.MuscleLabel(tag, m); label == "" || strings.Contains(label, "exercises.muscle.") {
				t.Errorf("%s has no label in %s", m, tag)
			}
		}
	}
}

func TestPatternAndRegionReadThePrimeMover(t *testing.T) {
	cases := []struct {
		primary         []string
		pattern, region string
	}{
		{[]string{"chest", "lats"}, tstat.PatternPush, tstat.RegionUpper},
		{[]string{"lats", "chest"}, tstat.PatternPull, tstat.RegionUpper},
		{[]string{"quads", "glutes"}, tstat.PatternPush, tstat.RegionLower},
		{[]string{"erectors"}, tstat.PatternPull, tstat.RegionLower},
		{[]string{"hamstrings"}, tstat.PatternPull, tstat.RegionLower},
		{[]string{"calves"}, tstat.PatternPush, tstat.RegionLower},
		{[]string{"abs", "quads"}, "", ""},
		{[]string{"serratus"}, "", tstat.RegionUpper},
		{[]string{"adductors"}, "", tstat.RegionLower},
		{[]string{"tibialis"}, "", ""},
		{nil, "", ""},
	}
	for _, tc := range cases {
		if got := tstat.PatternOf(tc.primary); got != tc.pattern {
			t.Errorf("PatternOf(%v) = %q, want %q", tc.primary, got, tc.pattern)
		}
		if got := tstat.RegionOf(tc.primary); got != tc.region {
			t.Errorf("RegionOf(%v) = %q, want %q", tc.primary, got, tc.region)
		}
	}
}

func TestPairs(t *testing.T) {
	var tally tstat.Tally
	tally.Done([]string{"chest"}, 30)
	tally.Done([]string{"lats"}, 24)
	tally.Done([]string{"quads"}, 12)
	tally.Done([]string{"abs"}, 9)
	tally.Planned([]string{"chest"}, 20)
	tally.Planned([]string{"lats"}, 20)
	pairs := tally.Pairs()
	pp, ul := pairs[0], pairs[1]
	if pp.Key != tstat.PairPushPull || pp.A != 42 || pp.B != 24 || ul.Key != tstat.PairUpperLower || ul.A != 54 || ul.B != 12 {
		t.Fatalf("pairs = %+v", pairs)
	}
	if r, ok := pp.Ratio(); !ok || !near(r, 1.75) {
		t.Errorf("ratio = %v, %v", r, ok)
	}
	if r, ok := pp.PlanRatio(); !ok || !near(r, 1) {
		t.Errorf("plan ratio = %v, %v", r, ok)
	}
	if _, ok := ul.PlanRatio(); ok {
		t.Error("a plan with no lower-body sets has no ratio to state")
	}

	cases := []struct {
		pair tstat.Pair
		want string
	}{
		{pp, "ratio_plan"},
		{ul, "ratio"},
		{tstat.Pair{AKey: "push", BKey: "pull", A: 5}, "uneven"},
		{tstat.Pair{AKey: "push", BKey: "pull", PlanA: 5, PlanB: 5}, "empty"},
	}
	for _, tc := range cases {
		if got := tc.pair.Variant(); got != tc.want {
			t.Errorf("%+v reads %q, want %q", tc.pair, got, tc.want)
		}
		for _, tag := range locales {
			wellFormed(t, tag, tc.pair.In(tag))
		}
	}
	if got, want := pp.In("en"), "Working sets, Push to Pull: 42 to 24, or 1.75 to 1. The plan as written is 1.00 to 1."; got != want {
		t.Errorf("read = %q, want %q", got, want)
	}
}

// wellFormed fails on a sentence a catalogue left unformatted or missing.
func wellFormed(t *testing.T, tag, sentence string) {
	t.Helper()
	if sentence == "" || strings.Contains(sentence, "%!") || strings.Contains(sentence, "trainingstats.") || strings.Contains(sentence, "%[") {
		t.Errorf("%s: malformed read %q", tag, sentence)
	}
}

// guarded are words no read may use: the load figure describes a habit, not
// a hazard.
var guarded = []string{"injur", "risk", "danger", "overtrain", "safe", "lesi", "riesgo", "risco", "should", "debes", "deve"}

func TestNoReadTalksOfRisk(t *testing.T) {
	for _, tag := range locales {
		for _, key := range []string{"below", "steady", "above", "needs_data", "needs_recent"} {
			text := strings.ToLower(i18n.Translate(tag, "trainingstats.load.read."+key))
			for _, word := range guarded {
				if strings.Contains(text, word) {
					t.Errorf("%s load read %q uses %q", tag, text, word)
				}
			}
		}
	}
}

// monday is the Monday of the week the tests' now (a Friday) is in.
var monday = time.Date(2026, 11, 16, 0, 0, 0, 0, time.UTC)

func TestDailySetsRunsOverRestDaysAndSeedsAtThePersonsLevel(t *testing.T) {
	// Ten sets every other day for eight weeks: five a day on average.
	var sets []lift.Set
	for d := 56; d >= 0; d -= 2 {
		sets = append(sets, work("bench-press", "Bench Press", ago(d), 10)...)
	}
	sets = append(sets, work("bench-press", "Bench Press", now.Add(time.Hour), 10)...) // after now
	daily := tstat.DailySets(sets, time.UTC, now)
	if daily.Days() != 57 {
		t.Fatalf("days = %d, want 57 with the rest days counted", daily.Days())
	}
	week := daily.Week(monday.AddDate(0, 0, -7))
	if week.Sets != 40 && week.Sets != 30 {
		t.Fatalf("a week of every other day = %d sets", week.Sets)
	}
	if week.Baseline < 32 || week.Baseline > 38 {
		t.Errorf("baseline = %.1f, want about 35 a week", week.Baseline)
	}
	if got := week.Position(); got != tstat.LoadPositionSteady {
		t.Errorf("a usual week reads %q", got)
	}
	if empty := tstat.DailySets(nil, time.UTC, now); empty.Days() != 0 || empty.Week(monday).Baseline != 0 {
		t.Errorf("no sets = %+v", empty)
	}
}

func TestLoadPosition(t *testing.T) {
	cases := []struct {
		sets     int
		baseline float64
		want     string
	}{
		{40, 40, tstat.LoadPositionSteady},
		{32, 40, tstat.LoadPositionSteady},
		{31, 40, tstat.LoadPositionBelow},
		{48, 40, tstat.LoadPositionSteady},
		{49, 40, tstat.LoadPositionAbove},
		{0, 40, tstat.LoadPositionBelow},
		{10, 0, ""},
	}
	for _, tc := range cases {
		if got := (tstat.LoadWeek{Sets: tc.sets, Baseline: tc.baseline}).Position(); got != tc.want {
			t.Errorf("%d against %v = %q, want %q", tc.sets, tc.baseline, got, tc.want)
		}
	}
}

func TestLoadReadsTheLastFinishedWeekAndNeedsFourWeeks(t *testing.T) {
	steady := func(days, lastWeek int) []lift.Set {
		var sets []lift.Set
		for d := days; d >= 5; d -= 2 {
			n := 10
			if d <= 11 {
				n = lastWeek
			}
			sets = append(sets, work("bench-press", "Bench Press", ago(d), n)...)
		}
		return sets
	}
	cases := []struct {
		name     string
		sets     []lift.Set
		ready    bool
		position string
		variant  string
	}{
		{"three weeks is too little", steady(21, 10), false, "", "needs_data"},
		{"a usual week", steady(70, 10), true, tstat.LoadPositionSteady, "steady"},
		{"a light week", steady(70, 4), true, tstat.LoadPositionBelow, "below"},
		{"a heavy week", steady(70, 20), true, tstat.LoadPositionAbove, "above"},
		{"nothing logged", nil, false, "", "needs_data"},
		// Months of history, none of it recent: the average has decayed to
		// nothing, and "below the usual 0" would be no read at all.
		{"lapsed", work("bench-press", "Bench Press", ago(150), 30), false, "", "needs_recent"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			load := tstat.LoadOf(tstat.DailySets(tc.sets, time.UTC, now), []time.Time{monday.AddDate(0, 0, -7), monday}, time.UTC, now)
			if load.Ready() != tc.ready || load.Position() != tc.position {
				t.Fatalf("ready %v position %q, want %v %q (%+v)", load.Ready(), load.Position(), tc.ready, tc.position, load.Last)
			}
			if !load.Last.Start.Equal(monday.AddDate(0, 0, -7)) || len(load.Weekly) != 2 {
				t.Errorf("last = %v, weekly = %d", load.Last.Start, len(load.Weekly))
			}
			if got := load.Read().Variant(); got != tc.variant {
				t.Errorf("variant = %q, want %q", got, tc.variant)
			}
			for _, tag := range locales {
				wellFormed(t, tag, load.Read().In(tag))
			}
		})
	}
}

func TestSetsDone(t *testing.T) {
	bench := tstat.PlannedExercise{Key: "bench-press", Also: []string{"bench press", "dumbbell-press", "dumbbell press"}, Sets: 4}
	row := tstat.PlannedExercise{Key: "cable row", Also: []string{"seated-row"}, Sets: 3}
	cases := []struct {
		name             string
		exercises        []tstat.PlannedExercise
		sets             []lift.Set
		prescribed, done int
	}{
		{"nothing logged", []tstat.PlannedExercise{bench, row}, nil, 7, 0},
		{"done as prescribed", []tstat.PlannedExercise{bench}, work("bench-press", "Bench Press", now, 4), 4, 4},
		{"extra sets are capped", []tstat.PlannedExercise{bench, row}, work("bench-press", "Bench Press", now, 9), 7, 4},
		{"the substitute counts, by slug", []tstat.PlannedExercise{bench}, work("dumbbell-press", "DB Press", now, 3), 4, 3},
		{"the substitute counts, typed in", []tstat.PlannedExercise{bench}, work("", " Dumbbell Press", now, 2), 4, 2},
		{"a typed plan exercise is matched by the slug its name means", []tstat.PlannedExercise{row}, work("seated-row", "Seated Row", now, 3), 3, 3},
		{"a slug the plan does not know falls back to the name", []tstat.PlannedExercise{row}, work("row-v2", "Cable Row", now, 2), 3, 2},
		{"two exercises naming one substitute keep their own caps", []tstat.PlannedExercise{
			{Key: "bench-press", Also: []string{"push-up"}, Sets: 3}, {Key: "dips", Also: []string{"push-up"}, Sets: 3},
		}, work("push-up", "Push-up", now, 6), 6, 3},
		{"another exercise does not count", []tstat.PlannedExercise{bench}, work("barbell-squat", "Squat", now, 5), 4, 0},
		{"the same exercise on two days is one, capped once", []tstat.PlannedExercise{bench, bench}, work("bench-press", "Bench Press", now, 6), 8, 6},
		{"warm-ups do not count", []tstat.PlannedExercise{bench}, []lift.Set{{ExerciseSlug: "bench-press", Kind: lift.KindWarmup}}, 4, 0},
		{"no plan", nil, work("bench-press", "Bench Press", now, 4), 0, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			prescribed, done := tstat.SetsDone(tc.exercises, tc.sets)
			if prescribed != tc.prescribed || done != tc.done {
				t.Errorf("= %d of %d, want %d of %d", done, prescribed, tc.done, tc.prescribed)
			}
		})
	}
}

func TestWeeksOnTarget(t *testing.T) {
	weeks := []tstat.PlanWeek{
		{HasPlan: false, Complete: true, Planned: 0},                                            // before the first plan
		{HasPlan: true, Complete: true, Planned: 4, Done: 4, SetsPrescribed: 60, SetsDone: 57},  // on target
		{HasPlan: true, Complete: true, Planned: 4, Done: 2, SetsPrescribed: 60, SetsDone: 30},  // short
		{HasPlan: true, Complete: true, Planned: 0},                                             // a rest week
		{HasPlan: true, Complete: true, Planned: 3, Done: 5, SetsPrescribed: 40, SetsDone: 40},  // more than asked
		{HasPlan: true, Complete: false, Planned: 4, Done: 4, SetsPrescribed: 60, SetsDone: 60}, // still running
	}
	wantTarget := []bool{false, true, false, false, true, true}
	wantCounted := []bool{false, true, true, false, true, false}
	for i, w := range weeks {
		if w.OnTarget() != wantTarget[i] || w.Counted() != wantCounted[i] {
			t.Errorf("week %d: on target %v counted %v, want %v %v", i, w.OnTarget(), w.Counted(), wantTarget[i], wantCounted[i])
		}
	}
	got := tstat.Summarize(weeks)
	want := tstat.Adherence{WeeksCounted: 3, WeeksOnTarget: 2, Planned: 11, Done: 11, SetsPrescribed: 160, SetsDone: 127}
	if got != want {
		t.Fatalf("summary = %+v, want %+v", got, want)
	}
	if pct, ok := got.SessionsPct(); !ok || pct != 100 {
		t.Errorf("sessions = %d%%, %v", pct, ok)
	}
	if pct, ok := got.SetsPct(); !ok || pct != 79 {
		t.Errorf("sets = %d%%, %v", pct, ok)
	}
	if _, ok := (tstat.Adherence{}).SessionsPct(); ok {
		t.Error("nothing planned has no percentage")
	}

	reads := []struct {
		read tstat.PlanRead
		want string
	}{
		{tstat.PlanRead{}, "no_plan"},
		{tstat.PlanRead{HasPlan: true}, "needs_weeks"},
		{tstat.PlanRead{HasPlan: true, Adherence: got}, "ready"},
		{tstat.PlanRead{HasPlan: true, Adherence: tstat.Adherence{WeeksCounted: 2, WeeksOnTarget: 1, Planned: 6, Done: 4}}, "ready_sessions"},
	}
	for _, tc := range reads {
		if v := tc.read.Variant(); v != tc.want {
			t.Errorf("variant = %q, want %q", v, tc.want)
		}
		for _, tag := range locales {
			wellFormed(t, tag, tc.read.In(tag))
		}
	}
	if got, want := reads[2].read.In("en"), "2 of 3 weeks on target. 11 of 11 planned sessions done (100%), and 79% of the prescribed sets."; got != want {
		t.Errorf("read = %q, want %q", got, want)
	}
}

func TestRevisions(t *testing.T) {
	day := func(d, h int) time.Time { return time.Date(2026, 10, d, h, 0, 0, 0, time.UTC) }
	versions := []tstat.PlanVersion{
		{Plan: "b", Name: "Push Pull Legs", CreatedAt: day(20, 9)},
		{Plan: "a", Name: "Upper Lower", CreatedAt: day(1, 9)},
		{Plan: "a", Name: "Upper Lower", Edited: true, CreatedAt: day(8, 18)},
		{Plan: "a", Name: "Upper Lower v2", Edited: true, CreatedAt: day(8, 19)},
		{Plan: "a", Name: "Upper Lower v3", Edited: true, CreatedAt: day(9, 7)},
		{Plan: "c", Name: "From my coach", Imported: true, CreatedAt: day(27, 9)},
	}
	weeks := []tstat.FollowedWeek{
		{Start: day(5, 0), Plans: []string{"a", "a", "a"}},
		{Start: day(12, 0), Plans: []string{"a", "a", "a"}},
		// Plan b was written on the 20th and shows from the 19th's week:
		// its own revision marks it, not a switch.
		{Start: day(19, 0), Plans: []string{"a", "b", "b"}},
		{Start: day(26, 0), Plans: nil},
		// Back to plan a, which is older than the week before: a switch.
		{Start: time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC), Plans: []string{"a", "a"}},
		{Start: time.Date(2026, 11, 9, 0, 0, 0, 0, time.UTC), Plans: []string{"a", "a"}},
	}
	got := tstat.Revisions(versions, weeks, time.UTC)
	want := []tstat.Revision{
		{At: day(1, 9), Kind: tstat.RevisionGenerated, Name: "Upper Lower"},
		{At: day(8, 19), Kind: tstat.RevisionEdited, Name: "Upper Lower v2"},
		{At: day(9, 7), Kind: tstat.RevisionEdited, Name: "Upper Lower v3"},
		{At: day(20, 9), Kind: tstat.RevisionGenerated, Name: "Push Pull Legs"},
		{At: day(27, 9), Kind: tstat.RevisionGenerated, Imported: true, Name: "From my coach"},
		{At: time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC), Kind: tstat.RevisionSwitched, Name: "Upper Lower v3"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("revisions =\n%+v\nwant\n%+v", got, want)
	}
	if cut := tstat.RevisionsBetween(got, day(9, 0), day(20, 9)); len(cut) != 2 || cut[0].Name != "Upper Lower v3" {
		t.Errorf("between = %+v", cut)
	}
	if none := tstat.Revisions(nil, weeks, nil); len(none) != 0 {
		t.Errorf("no versions = %+v", none)
	}
	for _, tag := range locales {
		seen := map[string]bool{}
		for _, r := range got {
			text := r.In(tag)
			wellFormed(t, tag, text)
			if !strings.Contains(text, r.Name) {
				t.Errorf("%s: %q does not name the plan", tag, text)
			}
			seen[strings.Replace(text, r.Name, "", 1)] = true
		}
		if len(seen) != 4 {
			t.Errorf("%s: want four wordings (new, imported, edited, switched), got %v", tag, seen)
		}
	}
}

func TestBalanceRead(t *testing.T) {
	dose := func(m string, sets, planned float64) tstat.MuscleDose {
		return tstat.MuscleDose{Muscle: m, Sets: sets, Planned: planned, HasPlan: true}
	}
	free := func(m string, sets float64) tstat.MuscleDose { return tstat.MuscleDose{Muscle: m, Sets: sets} }
	cases := []struct {
		name    string
		read    tstat.BalanceRead
		variant string
		en      string
	}{
		{
			"nothing in the weeks",
			tstat.BalanceRead{Unmapped: 3},
			"needs_data",
			"No working sets logged in these weeks, so there is no balance to read.",
		},
		{"a week off", tstat.BalanceRead{HasSets: true}, "rest", "No working sets logged last week."},
		{
			"no plan",
			tstat.BalanceRead{HasSets: true, WeekSets: 30, Week: []tstat.MuscleDose{free("quads", 9), free("chest", 12.4), free("lats", 8), free("abs", 2)}},
			"no_plan",
			"Last week's working sets went mostly to Chest (12.4), Quads (9), Lats (8).",
		},
		{
			"all inside",
			tstat.BalanceRead{HasSets: true, WeekSets: 20, Week: []tstat.MuscleDose{dose("chest", 10, 10), dose("lats", 9, 10), dose("neck", 1, 0)}},
			"in_band_all",
			"Last week all 2 planned muscle groups landed inside their planned range.",
		},
		{
			"some outside",
			tstat.BalanceRead{HasSets: true, WeekSets: 20, Unmapped: 1, PlannedUnmapped: 2, Week: []tstat.MuscleDose{
				dose("chest", 10, 10), dose("lats", 4, 10), dose("quads", 7, 10), dose("biceps", 9, 4), dose("glutes", 0, 8), dose("calves", 0, 9),
			}},
			"in_band",
			"Last week 1 of 6 planned muscle groups landed inside their planned range. Below it: Calves, Glutes, Lats. Above it: Biceps. " +
				"1 working set in these weeks was an exercise outside the catalog, so its muscles are not counted. " +
				"2 planned exercises have no muscles listed, so the planned range leaves them out.",
		},
		{
			"only typed-in exercises",
			tstat.BalanceRead{HasSets: true, WeekSets: 6, Unmapped: 6},
			"",
			"6 working sets in these weeks were exercises outside the catalog, so their muscles are not counted.",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.read.Variant(); got != tc.variant {
				t.Errorf("variant = %q, want %q", got, tc.variant)
			}
			if got := tc.read.In("en"); got != tc.en {
				t.Errorf("read =\n%q\nwant\n%q", got, tc.en)
			}
			for _, tag := range locales {
				wellFormed(t, tag, tc.read.In(tag))
			}
		})
	}
}

// The two Portuguese catalogues are different languages to their readers;
// a copy of one in the other is a bug, not a saving.
func TestPortugueseCataloguesDiffer(t *testing.T) {
	for _, key := range []string{
		"trainingstats.need.sets", "trainingstats.balance.read.needs_data", "trainingstats.balance.read.in_band",
		"trainingstats.balance.read.unmapped.many", "trainingstats.pair.read.ratio_plan", "trainingstats.load.read.steady",
		"trainingstats.plan.read.ready", "trainingstats.plan.read.no_plan", "trainingstats.revision.switched",
	} {
		if i18n.Translate("pt-PT", key) == i18n.Translate("pt-BR", key) {
			t.Errorf("%s is the same in pt-PT and pt-BR", key)
		}
	}
}
