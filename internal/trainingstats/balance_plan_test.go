package trainingstats

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/labstack/echo/v5"

	"github.com/NorthAIProject/north-client/internal/activity/activity"
	"github.com/NorthAIProject/north-client/internal/auth"
	"github.com/NorthAIProject/north-client/internal/exercises/exercise"
	"github.com/NorthAIProject/north-client/internal/lifts/lift"
	"github.com/NorthAIProject/north-client/internal/preferences"
	"github.com/NorthAIProject/north-client/internal/shared/echox"
	"github.com/NorthAIProject/north-client/internal/shared/timerange"
	"github.com/NorthAIProject/north-client/internal/trainingstats/tstat"
	"github.com/NorthAIProject/north-client/internal/users"
	"github.com/NorthAIProject/north-client/internal/workouts"
	"github.com/NorthAIProject/north-client/internal/workouts/plan"
)

var planID = uuid.MustParse("22222222-2222-2222-2222-222222222222")

// planner is a fake of the plan side: the workouts slice, the activity
// sessions and the catalogue.
type planner struct {
	versions []workouts.PlanVersion
	// plan is the plan followed; nil is none. Every week trains its usual
	// days, at the volume volumes names for its Monday (hold otherwise).
	plan     *workouts.Plan
	volumes  map[string]workouts.Volume
	recorded []workouts.StoredWeek
	sessions []activity.Session
	names    map[string]string
	catalog  map[string]exercise.Exercise
}

func (p *planner) PlannedWeeks(_ context.Context, u users.User, since, until, _ time.Time) ([]workouts.PlannedWeek, bool, error) {
	if p.plan == nil {
		return nil, false, nil
	}
	var out []workouts.PlannedWeek
	for start := activity.WeekStart(since, u.Location()); start.Before(until); start = start.AddDate(0, 0, 7) {
		week := workouts.PlannedWeek{Start: start, Volume: workouts.VolumeHold}
		if v, ok := p.volumes[start.Format(time.DateOnly)]; ok {
			week.Volume = v
		}
		for _, slot := range plan.DefaultWeek(*p.plan, planID, 0) {
			day := week.Volume.Day(p.plan.Days[slot.DayIndex])
			week.Days = append(week.Days, workouts.WeekDay{Slot: slot, Date: start.AddDate(0, 0, plan.WeekPosition(slot.Weekday)), Day: day})
		}
		out = append(out, week)
	}
	return out, true, nil
}

func (p *planner) RecordedSchedule(context.Context, users.User, timerange.Range) (activity.Schedule, bool, error) {
	if p.plan == nil {
		return activity.Schedule{}, false, nil
	}
	out := activity.Schedule{Weeks: map[string][]activity.PlanSlot{}}
	for _, d := range p.plan.Days {
		out.Default = append(out.Default, activity.PlanSlot{Weekday: d.Weekday, Focus: d.Focus})
	}
	return out, true, nil
}

func (p *planner) PlanVersions(context.Context, uuid.UUID) ([]workouts.PlanVersion, error) {
	return p.versions, nil
}

func (p *planner) RecordedWeeks(_ context.Context, _ uuid.UUID, since, until time.Time) ([]workouts.StoredWeek, error) {
	var out []workouts.StoredWeek
	for _, w := range p.recorded {
		if !w.Start.Before(since) && w.Start.Before(until) {
			out = append(out, w)
		}
	}
	return out, nil
}

func (p *planner) ListBetween(_ context.Context, _ uuid.UUID, rg timerange.Range) ([]activity.Session, error) {
	var out []activity.Session
	for _, s := range p.sessions {
		if !s.StartedAt.Before(rg.Since) && s.StartedAt.Before(rg.Until) {
			out = append(out, s)
		}
	}
	return out, nil
}

func (p *planner) MatchExercises(_ context.Context, names []string) (map[string]string, error) {
	out := map[string]string{}
	for _, n := range names {
		if slug, ok := p.names[n]; ok {
			out[n] = slug
		}
	}
	return out, nil
}

func (p *planner) Resolve(_ context.Context, slugs []string) (map[string]exercise.Exercise, error) {
	out := map[string]exercise.Exercise{}
	for _, s := range slugs {
		if e, ok := p.catalog[s]; ok {
			out[s] = e
		}
	}
	return out, nil
}

var catalogue = map[string]exercise.Exercise{
	"bench-press":       {Slug: "bench-press", Primary: []string{"chest"}, Secondary: []string{"triceps", "delts"}},
	"dumbbell-press":    {Slug: "dumbbell-press", Primary: []string{"chest"}, Secondary: []string{"triceps"}},
	"barbell-row":       {Slug: "barbell-row", Primary: []string{"lats", "rhomboids"}, Secondary: []string{"biceps"}},
	"barbell-squat":     {Slug: "barbell-squat", Primary: []string{"quads"}, Secondary: []string{"glutes"}},
	"romanian-deadlift": {Slug: "romanian-deadlift", Primary: []string{"hamstrings", "glutes"}, Secondary: []string{"erectors"}},
}

// upperLower is a two-day plan that shows every way an exercise can be
// known: the coach's own (slug and muscles), one with a slug and no
// muscles, one imported with only a name the catalogue knows, and one
// nothing knows.
func upperLower() workouts.Plan {
	return workouts.Plan{Name: "Upper Lower", Days: []workouts.PlanDay{
		{Weekday: "Monday", Focus: "Upper", Exercises: []workouts.Exercise{
			{Name: "Bench Press", CatalogSlug: "bench-press", Sets: 4, Primary: []string{"chest"}, Secondary: []string{"triceps", "delts"}, Substitute: "Dumbbell Press"},
			{Name: "Barbell Row", Sets: 3},
			{Name: "Mystery Machine", Sets: 2},
		}},
		{Weekday: "Thursday", Focus: "Lower", Exercises: []workouts.Exercise{
			{Name: "Barbell Squat", CatalogSlug: "barbell-squat", Sets: 4, Primary: []string{"quads"}, Secondary: []string{"glutes"}},
			{Name: "Romanian Deadlift", CatalogSlug: "romanian-deadlift", Sets: 3},
		}},
	}}
}

// on is a moment in the week starting weeks Mondays before this one.
func on(weeksAgo int, weekday time.Weekday, hour int) time.Time {
	monday := time.Date(2026, 11, 16, 0, 0, 0, 0, time.UTC).AddDate(0, 0, -7*weeksAgo)
	return monday.AddDate(0, 0, (int(weekday)+6)%7).Add(time.Duration(hour) * time.Hour)
}

func did(slug, name string, when time.Time, n int) []lift.Set {
	out := make([]lift.Set, n)
	for i := range out {
		out[i] = lift.Set{ExerciseSlug: slug, ExerciseName: name, Kind: lift.KindWork, SetNumber: i + 1, WeightKg: 60, Reps: 8, PerformedAt: when}
	}
	return out
}

func session(when time.Time) activity.Session {
	return activity.Session{ActivityCode: "strength_training", Status: activity.StatusCompleted, StartedAt: when}
}

// follower has followed upperLower since Wednesday 7 October 2026, the
// week six Mondays before this one, and edited it three weeks later.
//
//	6 weeks ago  written on the Wednesday; trained Monday (before it) and Thursday
//	5, 4         both days, as prescribed
//	3            Monday only
//	2            a deload week, both days at the lighter sets
//	1            both days; dumbbell presses stood in for the bench, plus sled pushes
//	this week    both days already, on a Friday
//
// The mystery machine is never done.
func follower() person {
	p := person{units: preferences.UnitsMetric, weights: lift.Weights{}}
	for slug, e := range catalogue {
		p.weights[slug] = lift.MuscleWeights(e.Primary, e.Secondary)
	}
	pl := upperLower()
	p.plans = &planner{
		plan: &pl,
		versions: []workouts.PlanVersion{
			{IntakeID: planID, Name: "Upper Lower", Source: workouts.SourceAI, CreatedAt: on(6, time.Wednesday, 9)},
			{IntakeID: planID, Name: "Upper Lower", Source: workouts.SourceEdited, CreatedAt: on(3, time.Wednesday, 20)},
		},
		volumes: map[string]workouts.Volume{on(2, time.Monday, 0).Format(time.DateOnly): workouts.VolumeDeload},
		names:   map[string]string{"Barbell Row": "barbell-row", "Dumbbell Press": "dumbbell-press"},
		catalog: catalogue,
	}
	upper := func(weeksAgo, press, row int, pressSlug, pressName string) {
		when := on(weeksAgo, time.Monday, 18)
		p.plans.sessions = append(p.plans.sessions, session(when))
		p.sets = append(p.sets, did(pressSlug, pressName, when, press)...)
		p.sets = append(p.sets, did("barbell-row", "Barbell Row", when, row)...)
	}
	lower := func(weeksAgo, squat, rdl int) {
		when := on(weeksAgo, time.Thursday, 18)
		p.plans.sessions = append(p.plans.sessions, session(when))
		p.sets = append(p.sets, did("barbell-squat", "Barbell Squat", when, squat)...)
		p.sets = append(p.sets, did("romanian-deadlift", "Romanian Deadlift", when, rdl)...)
	}
	for _, w := range []int{6, 5, 4, 3, 0} {
		upper(w, 4, 3, "bench-press", "Bench Press")
	}
	for _, w := range []int{6, 5, 4, 1, 0} {
		lower(w, 4, 3)
	}
	upper(2, 2, 2, "bench-press", "Bench Press")
	lower(2, 2, 2)
	upper(1, 4, 3, "dumbbell-press", "Dumbbell Press")
	p.sets = append(p.sets, did("", "Sled Push", on(1, time.Monday, 19), 3)...)
	return p
}

func muscle(t *testing.T, w BalanceWeek, key string) tstat.MuscleDose {
	t.Helper()
	for _, d := range w.Muscles {
		if d.Muscle == key {
			return d
		}
	}
	t.Fatalf("no %s in the week of %s: %+v", key, w.Start.Format(time.DateOnly), w.Muscles)
	return tstat.MuscleDose{}
}

func TestBalanceSetsTheWeekAgainstThePlanInForce(t *testing.T) {
	b, err := service(follower()).Balance(context.Background(), user, 8)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Weeks) != 8 || !b.Weeks[7].Start.Equal(on(0, time.Monday, 0)) || !b.Ready() {
		t.Fatalf("weeks = %d ending %v", len(b.Weeks), b.Weeks[len(b.Weeks)-1].Start)
	}
	for _, w := range b.Weeks[1:] {
		if len(w.Muscles) != len(b.Weeks[0].Muscles) {
			t.Fatal("every week must list the same muscles")
		}
	}

	// Seven weeks ago there was no plan yet: sets, but nothing to set them
	// against.
	if d := muscle(t, b.Weeks[0], "chest"); d.HasPlan || d.Sets != 0 {
		t.Errorf("before the plan: %+v", d)
	}
	// A usual week. Chest is the bench's four sets.
	usual := b.Weeks[3] // four weeks ago
	if d := muscle(t, usual, "chest"); !d.HasPlan || d.Planned != 4 || d.Sets != 4 || d.Previous != 4 || d.Position() != tstat.DoseInside {
		t.Errorf("chest in a usual week: %+v", d)
	}
	// The row is imported: no slug, no muscles. Its name matches the
	// catalogue's barbell row, so its three sets are planned for the lats.
	if d := muscle(t, usual, "lats"); d.Planned != 3 || d.Sets != 3 {
		t.Errorf("lats, from an exercise the plan says nothing about: %+v", d)
	}
	// The deadlift has a slug and no muscles: the catalogue's are used, with
	// the squat's glutes on top. 3 + 0.4*4 planned.
	if d := muscle(t, usual, "glutes"); d.Planned < 4.59 || d.Planned > 4.61 {
		t.Errorf("glutes planned = %v, want 4.6", d.Planned)
	}
	// The deload week asks for less, and the band moves with it: two sets of
	// bench done against two planned is inside, where against the usual four
	// it would be below.
	deload := b.Weeks[5]
	d := muscle(t, deload, "chest")
	low, high := tstat.Band(d.Planned)
	if d.Planned != 2 || low != 1.6 || high != 2.4 || d.Sets != 2 || d.Position() != tstat.DoseInside || d.Previous != 4 {
		t.Errorf("chest in the deload week: %+v band %v-%v", d, low, high)
	}

	// The sled pushes are typed in: counted as unmapped, never dropped.
	if b.UnmappedSets != 3 || b.Last.Unmapped != 3 {
		t.Errorf("unmapped = %d", b.UnmappedSets)
	}
	// The mystery machine is in nobody's planned count, and the read says so.
	if b.Last.PlannedUnmapped != 1 {
		t.Errorf("planned unmapped = %d, want the mystery machine", b.Last.PlannedUnmapped)
	}
	read := ProjectBalance(context.Background(), b).Read
	for _, want := range []string{"planned range", "3 working sets in these weeks were exercises outside the catalog", "1 planned exercise has no muscles listed"} {
		if !strings.Contains(read, want) {
			t.Errorf("read %q does not say %q", read, want)
		}
	}

	// Push and pull by prime mover. The deadlift leads with hamstrings: pull
	// and lower. Sled pushes are on no side.
	pp, ul := b.Pairs[0], b.Pairs[1]
	// Presses 26 and squats 22 push; rows 20 and deadlifts 17 pull.
	if pp.A != 26+22 || pp.B != 20+17 || ul.A != 26+20 || ul.B != 22+17 {
		t.Errorf("pairs = %+v", b.Pairs)
	}
	if pp.PlanA == 0 || pp.PlanB == 0 {
		t.Errorf("the plan's own ratio is missing: %+v", pp)
	}

	if !b.Load.Ready() || len(b.Load.Weekly) != 8 || b.Load.Weekly[6].Sets != 17 || !b.Load.Last.Start.Equal(on(1, time.Monday, 0)) {
		t.Errorf("load = %+v", b.Load)
	}
}

func TestBalanceWithoutAPlanHasNoBand(t *testing.T) {
	for name, p := range map[string]person{
		"never wired":   func() person { p := follower(); p.plans = nil; return p }(),
		"never planned": func() person { p := follower(); p.plans.plan, p.plans.versions = nil, nil; return p }(),
	} {
		t.Run(name, func(t *testing.T) {
			b, err := service(p).Balance(context.Background(), user, 4)
			if err != nil {
				t.Fatal(err)
			}
			for _, w := range b.Weeks {
				for _, d := range w.Muscles {
					if d.HasPlan {
						t.Fatalf("%s has a plan in %s", d.Muscle, w.Start.Format(time.DateOnly))
					}
				}
			}
			view := ProjectBalance(context.Background(), b)
			if m := view.Weeks[2].Muscles[0]; m.Planned != nil || m.PlannedLow != nil || m.PlannedHigh != nil {
				t.Errorf("planned figures must be null without a plan: %+v", m)
			}
			if !strings.Contains(view.Read, "went mostly to") {
				t.Errorf("read = %q", view.Read)
			}
			if b.Pairs[0].PlanA != 0 || b.Pairs[0].A == 0 {
				t.Errorf("pairs = %+v", b.Pairs)
			}
		})
	}
}

func TestBalanceOfTheRunningWeekAloneStillReadsTheLastFinishedOne(t *testing.T) {
	b, err := service(follower()).Balance(context.Background(), user, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Weeks) != 1 || b.Sets != 14 || b.UnmappedSets != 0 {
		t.Fatalf("weeks %d sets %d unmapped %d", len(b.Weeks), b.Sets, b.UnmappedSets)
	}
	if b.Last.WeekSets != 17 || muscle(t, b.Weeks[0], "chest").Previous != 4 {
		t.Errorf("last week = %+v", b.Last)
	}
}

func TestPlanCountsFinishedWeeksThatHadAPlan(t *testing.T) {
	p := follower()
	stats, err := service(p).Plan(context.Background(), user, 8)
	if err != nil {
		t.Fatal(err)
	}
	if !stats.HasPlan || !stats.Ready() || len(stats.Weeks) != 8 {
		t.Fatalf("plan = %+v", stats)
	}
	type row struct {
		hasPlan, onTarget, counted       bool
		planned, done, prescribed, doneS int
	}
	want := []row{
		{},                                // seven weeks ago: before the plan
		{true, true, true, 1, 1, 7, 7},    // written on the Wednesday: only Thursday counts
		{true, true, true, 2, 2, 16, 14},  // the mystery machine's two sets are never done
		{true, true, true, 2, 2, 16, 14},  //
		{true, false, true, 2, 1, 16, 7},  // Thursday skipped
		{true, true, true, 2, 2, 9, 8},    // deload: 4,3,2,4,3 become 2,2,1,2,2
		{true, true, true, 2, 2, 16, 14},  // dumbbell presses count for the bench
		{true, true, false, 2, 2, 16, 14}, // this week: shown, not counted
	}
	for i, w := range stats.Weeks {
		got := row{w.HasPlan, w.OnTarget(), w.Counted(), w.Planned, w.Done, w.SetsPrescribed, w.SetsDone}
		if got != want[i] {
			t.Errorf("week of %s = %+v, want %+v", w.Start.Format(time.DateOnly), got, want[i])
		}
	}
	if stats.Total != (tstat.Adherence{WeeksCounted: 6, WeeksOnTarget: 5, Planned: 11, Done: 10, SetsPrescribed: 80, SetsDone: 64}) {
		t.Errorf("total = %+v", stats.Total)
	}

	// The counted weeks add up to what the insights page counts over the
	// same days, from the day the plan was written to the end of last week:
	// it is the same function over the same schedule and sessions.
	schedule, _, _ := p.plans.RecordedSchedule(context.Background(), user, timerange.Range{})
	whole := activity.PlanAdherence(schedule, p.plans.sessions, time.UTC, on(6, time.Wednesday, 0), on(0, time.Monday, 0))
	if whole.Planned != stats.Total.Planned || whole.Done != stats.Total.Done {
		t.Errorf("weeks add up to %d of %d; one count over the span is %d of %d",
			stats.Total.Done, stats.Total.Planned, whole.Done, whole.Planned)
	}

	if len(stats.Revisions) != 2 || stats.Revisions[0].Kind != tstat.RevisionGenerated || stats.Revisions[1].Kind != tstat.RevisionEdited {
		t.Errorf("revisions = %+v", stats.Revisions)
	}
	view := ProjectPlan(context.Background(), stats)
	if want := "5 of 6 weeks on target. 10 of 11 planned sessions done (91%), and 80% of the prescribed sets."; view.Read != want {
		t.Errorf("read = %q, want %q", view.Read, want)
	}
	if *view.SessionsPct != 91 || *view.SetsPct != 80 || view.State != StateReady {
		t.Errorf("view = %+v", view)
	}
}

func TestPlanWithoutAPlanIsNotAnError(t *testing.T) {
	for name, p := range map[string]person{
		"never wired":   beginner(),
		"never planned": func() person { p := follower(); p.plans.plan, p.plans.versions = nil, nil; return p }(),
	} {
		t.Run(name, func(t *testing.T) {
			stats, err := service(p).Plan(context.Background(), user, 12)
			if err != nil {
				t.Fatal(err)
			}
			view := ProjectPlan(context.Background(), stats)
			if view.HasPlan || view.State != StateNeedsData || len(view.Weeks) != 0 || view.SessionsPct != nil || view.SetsPct != nil {
				t.Errorf("view = %+v", view)
			}
			if len(view.Needs) != 1 || view.Needs[0].Code != NeedPlan || view.Needs[0].Text == "" || view.Read == "" {
				t.Errorf("needs = %+v read %q", view.Needs, view.Read)
			}
		})
	}
}

func TestAPlanInItsFirstWeekHasNothingCountedYet(t *testing.T) {
	p := follower()
	p.plans.versions = []workouts.PlanVersion{{IntakeID: planID, Name: "Upper Lower", Source: workouts.SourceImported, CreatedAt: on(0, time.Tuesday, 9)}}
	stats, err := service(p).Plan(context.Background(), user, 4)
	if err != nil {
		t.Fatal(err)
	}
	if !stats.HasPlan || stats.Ready() || stats.Total.WeeksCounted != 0 {
		t.Fatalf("plan = %+v", stats)
	}
	// Only Thursday is left of the week it was imported in.
	if last := stats.Weeks[3]; !last.HasPlan || last.Planned != 1 || last.Done != 1 || last.SetsPrescribed != 7 {
		t.Errorf("this week = %+v", last)
	}
	view := ProjectPlan(context.Background(), stats)
	if view.Needs[0].Code != NeedPlanWeeks || view.Revisions[0].Text != "Plan imported: Upper Lower" {
		t.Errorf("view = %+v", view)
	}
}

func TestStrengthMarksPlanRevisionsInsideTheRange(t *testing.T) {
	p := follower()
	p.plans.recorded = []workouts.StoredWeek{
		{Start: on(3, time.Monday, 0), Slots: []workouts.Slot{{Weekday: "Monday", IntakeID: planID}}},
	}
	cases := []struct {
		rangeKey string
		kinds    []string
	}{
		{"week", nil},
		{"month", []string{tstat.RevisionEdited}},
		{"quarter", []string{tstat.RevisionGenerated, tstat.RevisionEdited}},
	}
	for _, tc := range cases {
		st, err := service(p).Strength(context.Background(), user, tc.rangeKey)
		if err != nil {
			t.Fatal(err)
		}
		var kinds []string
		for _, r := range st.Revisions {
			kinds = append(kinds, r.Kind)
		}
		if strings.Join(kinds, ",") != strings.Join(tc.kinds, ",") {
			t.Errorf("%s: revisions %v, want %v", tc.rangeKey, kinds, tc.kinds)
		}
		if view := ProjectStrength(context.Background(), st); view.Revisions == nil {
			t.Errorf("%s: revisions must encode as a list, never null", tc.rangeKey)
		}
	}
	// Nobody wired: an empty list.
	p.plans = nil
	st, err := service(p).Strength(context.Background(), user, "month")
	if err != nil || len(st.Revisions) != 0 || ProjectStrength(context.Background(), st).Revisions == nil {
		t.Errorf("without plans: %+v %v", st.Revisions, err)
	}
}

func TestWeeksParameter(t *testing.T) {
	e := echo.NewWithConfig(echo.Config{HTTPErrorHandler: echox.ErrorHandler})
	g := e.Group("")
	NewAPI(service(follower())).Register(g)

	cases := []struct {
		path string
		want int
	}{
		{"/training-stats/balance", http.StatusOK},
		{"/training-stats/balance?weeks=1", http.StatusOK},
		{"/training-stats/balance?weeks=26", http.StatusOK},
		{"/training-stats/balance?weeks=0", http.StatusUnprocessableEntity},
		{"/training-stats/balance?weeks=27", http.StatusUnprocessableEntity},
		{"/training-stats/plan", http.StatusOK},
		{"/training-stats/plan?weeks=12", http.StatusOK},
		{"/training-stats/plan?weeks=many", http.StatusUnprocessableEntity},
		{"/training-stats/plan?weeks=-3", http.StatusUnprocessableEntity},
	}
	for _, tc := range cases {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		e.ServeHTTP(rec, req.WithContext(auth.ContextWithUser(req.Context(), user)))
		if rec.Code != tc.want {
			t.Errorf("GET %s = %d, want %d: %s", tc.path, rec.Code, tc.want, rec.Body)
		}
	}
}
