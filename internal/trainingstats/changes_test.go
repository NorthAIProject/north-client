package trainingstats

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/labstack/echo/v5"

	"github.com/NorthAIProject/north-client/internal/activity/activity"
	"github.com/NorthAIProject/north-client/internal/auth"
	"github.com/NorthAIProject/north-client/internal/exercises/exercise"
	"github.com/NorthAIProject/north-client/internal/health"
	"github.com/NorthAIProject/north-client/internal/horizon"
	"github.com/NorthAIProject/north-client/internal/lifts/lift"
	"github.com/NorthAIProject/north-client/internal/preferences"
	"github.com/NorthAIProject/north-client/internal/shared/apitest"
	"github.com/NorthAIProject/north-client/internal/shared/echox"
	"github.com/NorthAIProject/north-client/internal/trainingstats/tstat"
)

// heavy is one working set of eight at a weight.
func heavy(slug, name string, when time.Time, kg float64) lift.Set {
	return lift.Set{ExerciseSlug: slug, ExerciseName: name, Kind: lift.KindWork, SetNumber: 9, WeightKg: kg, Reps: 8, PerformedAt: when}
}

// changer is follower with a November unlike their October. Read on Friday
// 20 November, the month so far is twenty days against 1 to 20 October.
//
//	squat   a 70 kg set in November: best estimated max up a sixth
//	bench   a 66 kg set in October: down
//	row     a 62 kg set in November: up a little, a third lift
//	curls   six sets on three November days, a lift not done in October
//	        (the biceps still had a little there, as a row's second muscle)
//	plan    Thursday 12 November skipped
//	weight  80 kg through October, then falling 80 g a day
func changer() person {
	p := follower()
	p.plans.catalog = map[string]exercise.Exercise{"barbell-curl": {Slug: "barbell-curl", Primary: []string{"biceps"}, Secondary: []string{"forearms"}}}
	for slug, e := range catalogue {
		p.plans.catalog[slug] = e
	}
	p.weights["barbell-curl"] = lift.MuscleWeights([]string{"biceps"}, []string{"forearms"})

	p.sets = append(p.sets,
		heavy("barbell-squat", "Barbell Squat", on(0, time.Thursday, 18), 70),
		heavy("bench-press", "Bench Press", on(5, time.Monday, 18), 66),
		heavy("barbell-row", "Barbell Row", on(0, time.Monday, 18), 62),
	)
	for _, w := range []int{2, 1, 0} {
		p.sets = append(p.sets, did("barbell-curl", "Barbell Curl", on(w, time.Monday, 19), 6)...)
	}

	skipped := on(1, time.Thursday, 18)
	var kept []activity.Session
	for _, s := range p.plans.sessions {
		if !s.StartedAt.Equal(skipped) {
			kept = append(kept, s)
		}
	}
	p.plans.sessions = kept

	for day := time.Date(2026, 9, 25, 7, 0, 0, 0, time.UTC); day.Before(at); day = day.AddDate(0, 0, 1) {
		kg := 80.0
		if november := day.Sub(time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)); november > 0 {
			kg -= 0.08 * november.Hours() / 24
		}
		p.synced = append(p.synced, health.Stored{Source: "health_connect", Metric: horizon.MetricBodyMass, Value: kg, StartedAt: day})
	}
	return p
}

func item(t *testing.T, ch Changes, family, key string) tstat.Change {
	t.Helper()
	for _, c := range ch.Items {
		if c.Family == family && c.Key == key {
			return c
		}
	}
	t.Fatalf("no %s %s in %+v", family, key, ch.Items)
	return tstat.Change{}
}

func TestChangesOfTheRunningMonthAreReadDayForDay(t *testing.T) {
	ch, err := service(changer()).Changes(context.Background(), user, "")
	if err != nil {
		t.Fatal(err)
	}
	if ch.Month.Format("2006-01") != "2026-11" || !ch.Running || ch.Current.Days() != 20 || ch.Previous.Days() != 20 {
		t.Fatalf("month %s running %v, %d days against %d", ch.Month.Format("2006-01"), ch.Running, ch.Current.Days(), ch.Previous.Days())
	}
	if !ch.Previous.Until.Equal(time.Date(2026, 10, 21, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("October is read to %s, want the 21st: twenty days, like November so far", ch.Previous.Until)
	}
	if !ch.Ready() || len(ch.Items) != tstat.MaxChanges {
		t.Fatalf("ready %v with %d items: %+v", ch.Ready(), len(ch.Items), ch.Items)
	}

	// Strength: the squat's best went from 60x8 to 70x8, the bench's from
	// 66x8 down to 60x8. The row moved too, by less: two of a family at most.
	squat := item(t, ch, tstat.FamilyStrength, "barbell-squat")
	if squat.Direction() != tstat.DirectionUp || squat.Magnitude() < 16.6 || squat.Magnitude() > 16.7 {
		t.Errorf("squat = %+v", squat)
	}
	if bench := item(t, ch, tstat.FamilyStrength, "bench-press"); bench.Direction() != tstat.DirectionDown {
		t.Errorf("bench = %+v", bench)
	}
	perFamily := map[string]int{}
	for i, c := range ch.Items {
		perFamily[c.Family]++
		if c.Key == "barbell-row" || c.Key == "barbell-curl" {
			t.Errorf("%s must not be listed: the row is a third lift, the curl was not done in October", c.Key)
		}
		if i > 0 && c.Score() > ch.Items[i-1].Score() {
			t.Errorf("items are not biggest first: %+v", ch.Items)
		}
		if c.Score() < 1 {
			t.Errorf("%s %s is under its floor", c.Family, c.Key)
		}
	}
	for family, n := range perFamily {
		if n > tstat.MaxChangesPerFamily {
			t.Errorf("%d items of %s", n, family)
		}
	}

	// Dose: eighteen curl sets in twenty days, against the little the rows
	// gave the biceps in October's twenty.
	biceps := item(t, ch, tstat.FamilyDose, "biceps")
	if biceps.Direction() != tstat.DirectionUp || biceps.To-biceps.From < 6 {
		t.Errorf("biceps = %+v", biceps)
	}
	// Adherence: the finished weeks with a Monday in each stretch. October
	// 5, 12 and 19: five of five. November 2 and 9: three of four; the week
	// of the 16th is still running.
	if a := item(t, ch, tstat.FamilyAdherence, "sessions"); a.From != 100 || a.To != 75 {
		t.Errorf("adherence = %+v", a)
	}
	// Body: the trend at the last weigh-in of each stretch.
	if w := item(t, ch, tstat.FamilyBody, "trend_weight"); w.From != 80 || w.Direction() != tstat.DirectionDown || w.Magnitude() < 0.5 || w.Magnitude() > 1.4 {
		t.Errorf("weight = %+v", w)
	}

	view := ProjectChanges(context.Background(), ch)
	if view.Read != "The month so far, 20 days, against the first 20 days of the month before." {
		t.Errorf("read = %q", view.Read)
	}
	for _, it := range view.Items {
		if it.Text == "" || it.Magnitude <= 0 || (it.Direction != "up" && it.Direction != "down") || it.Unit == "" {
			t.Errorf("item = %+v", it)
		}
	}
}

// On 30 March the month so far is thirty days and February has twenty-eight:
// February is compared whole, and the sets a week are averaged over each
// stretch's own length, so the shorter month is not read as lighter.
func TestMarchSoFarIsSetAgainstTheWholeOfFebruary(t *testing.T) {
	p := person{now: time.Date(2026, 3, 30, 12, 0, 0, 0, time.UTC), weights: lift.Weights{
		"bench-press": lift.MuscleWeights([]string{"chest"}, nil),
	}}
	// Three sets of bench every day of both months: 21 a week in February
	// and in March alike.
	for day := time.Date(2026, 2, 1, 18, 0, 0, 0, time.UTC); day.Before(p.now); day = day.AddDate(0, 0, 1) {
		p.sets = append(p.sets, did("bench-press", "Bench Press", day, 3)...)
	}
	ch, err := service(p).Changes(context.Background(), user, "")
	if err != nil {
		t.Fatal(err)
	}
	if !ch.Running || ch.Current.Days() != 30 || ch.Previous.Days() != 28 {
		t.Fatalf("%d days against %d, want 30 against February's 28", ch.Current.Days(), ch.Previous.Days())
	}
	if !ch.Previous.Since.Equal(time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)) || !ch.Previous.Until.Equal(time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("February is read %s to %s", ch.Previous.Since, ch.Previous.Until)
	}
	// 21 sets a week in both: nothing changed, though March holds more sets.
	if !ch.Ready() || len(ch.Items) != 0 {
		t.Errorf("the same training reads as a change: %+v", ch.Items)
	}
	if read := ProjectChanges(context.Background(), ch).Read; !strings.HasPrefix(read, "The month so far, 30 days, against the first 28 days of the month before.") {
		t.Errorf("read = %q", read)
	}

	// On the 10th it is ten days against February's first ten.
	p.now = time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)
	ch, err = service(p).Changes(context.Background(), user, "2026-03")
	if err != nil || ch.Current.Days() != 10 || ch.Previous.Days() != 10 || !ch.Previous.Until.Equal(time.Date(2026, 2, 11, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("10 March: %d against %d to %s (%v)", ch.Current.Days(), ch.Previous.Days(), ch.Previous.Until, err)
	}
}

func TestAThingIsComparedOnlyWhenMeasuredInBothMonths(t *testing.T) {
	// October against September: the plan, the sets and the weigh-ins all
	// start too late in September to give it anything but a weight.
	p := changer()
	ch, err := service(p).Changes(context.Background(), user, "2026-10")
	if err != nil {
		t.Fatal(err)
	}
	if ch.Running || ch.Current.Days() != 31 || ch.Previous.Days() != 30 {
		t.Fatalf("a finished month: running %v, %d against %d", ch.Running, ch.Current.Days(), ch.Previous.Days())
	}
	// Flat weight in both: comparable, and nothing to report.
	if !ch.Ready() || len(ch.Items) != 0 {
		t.Fatalf("October = ready %v %+v, want ready and quiet", ch.Ready(), ch.Items)
	}
	if read := ProjectChanges(context.Background(), ch).Read; !strings.Contains(read, "whole month") || !strings.Contains(read, "much like the one before") {
		t.Errorf("read = %q", read)
	}

	// Without the weigh-ins there is nothing in September at all.
	p.synced = nil
	ch, err = service(p).Changes(context.Background(), user, "2026-10")
	if err != nil {
		t.Fatal(err)
	}
	view := ProjectChanges(context.Background(), ch)
	if ch.Ready() || len(view.Items) != 0 || view.State != StateNeedsData || len(view.Needs) != 1 || view.Needs[0].Code != NeedChangesData || view.Needs[0].Text == "" {
		t.Errorf("October with nothing in September = %+v", view)
	}

	// Nobody wired for plans or weight: sets alone still compare.
	p = changer()
	p.plans, p.synced = nil, nil
	ch, err = service(p).Changes(context.Background(), user, "2026-11")
	if err != nil || !ch.Ready() {
		t.Fatalf("sets alone: %+v %v", ch, err)
	}
	for _, c := range ch.Items {
		if c.Family == tstat.FamilyAdherence || c.Family == tstat.FamilyBody {
			t.Errorf("%s reported with nothing to read it from", c.Family)
		}
	}
}

func TestAQuietMonthIsReadyAndSaysSo(t *testing.T) {
	ch, err := service(follower()).Changes(context.Background(), user, "2026-11")
	if err != nil {
		t.Fatal(err)
	}
	view := ProjectChanges(context.Background(), ch)
	if view.State != StateReady || len(view.Items) != 0 || len(view.Needs) != 0 {
		t.Fatalf("view = %+v", view)
	}
	if !strings.HasSuffix(view.Read, "a month much like the one before.") {
		t.Errorf("read = %q", view.Read)
	}
}

func TestChangesMonthMustBeARealMonthThatHasStarted(t *testing.T) {
	svc := service(changer())
	for _, month := range []string{"2026-12", "2027-01", "2026-13", "2026-1", "november", "2026-11-01", "26-11"} {
		if _, err := svc.Changes(context.Background(), user, month); !errors.Is(err, ErrMonth) {
			t.Errorf("month %q: %v, want ErrMonth", month, err)
		}
	}
	for _, month := range []string{"", "2026-11", "2026-10", "2025-12", "2019-01"} {
		if _, err := svc.Changes(context.Background(), user, month); err != nil {
			t.Errorf("month %q: %v", month, err)
		}
	}

	e := echo.NewWithConfig(echo.Config{HTTPErrorHandler: echox.ErrorHandler})
	NewAPI(svc).Register(e.Group(""))
	for path, want := range map[string]int{
		"/training-stats/changes":               http.StatusOK,
		"/training-stats/changes?month=2026-10": http.StatusOK,
		"/training-stats/changes?month=2026-12": http.StatusUnprocessableEntity,
		"/training-stats/changes?month=soon":    http.StatusUnprocessableEntity,
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		e.ServeHTTP(rec, req.WithContext(auth.ContextWithUser(req.Context(), user)))
		if rec.Code != want {
			t.Errorf("GET %s = %d, want %d: %s", path, rec.Code, want, rec.Body)
		}
	}
}

func TestChangesAreWrittenInThePersonsUnits(t *testing.T) {
	p := changer()
	p.units = preferences.UnitsImperial
	ch, err := service(p).Changes(context.Background(), user, "")
	if err != nil {
		t.Fatal(err)
	}
	view := ProjectChanges(context.Background(), ch)
	if view.Units != preferences.UnitsImperial {
		t.Fatalf("units = %q", view.Units)
	}
	for _, it := range view.Items {
		switch it.Family {
		case tstat.FamilyStrength, tstat.FamilyBody:
			if !strings.Contains(it.Text, " lb") || strings.Contains(it.Text, " kg") {
				t.Errorf("%s text %q is not in pounds", it.Key, it.Text)
			}
		}
		// The number on the wire stays kilograms.
		if it.Key == "trend_weight" && (it.Unit != tstat.UnitKg || it.Magnitude > 1.4) {
			t.Errorf("weight on the wire = %+v", it)
		}
	}
}

func TestChangesShape(t *testing.T) {
	ch, err := service(changer()).Changes(context.Background(), user, "")
	if err != nil {
		t.Fatal(err)
	}
	apitest.AssertGolden(t, "trainingstats_changes.golden.json", ProjectChanges(context.Background(), ch))
}

func TestChangesNeedsDataShape(t *testing.T) {
	ch, err := service(person{}).Changes(context.Background(), user, "")
	if err != nil {
		t.Fatal(err)
	}
	apitest.AssertGolden(t, "trainingstats_changes_needs_data.golden.json", ProjectChanges(context.Background(), ch))
}

// The sets read reach back a year. A month whose month before starts earlier
// would be set against part of a period, so its sets are left out.
func TestAMonthBeyondTheYearOfSetsIsNotComparedOnSets(t *testing.T) {
	var p person
	p.weights = lift.Weights{"bench-press": lift.MuscleWeights([]string{"chest"}, nil)}
	// Bench every day from 25 November 2025, a year before at less five
	// days, and three times the sets from January on.
	for day := time.Date(2025, 11, 25, 18, 0, 0, 0, time.UTC); day.Before(at); day = day.AddDate(0, 0, 1) {
		n := 1
		if day.Year() == 2026 {
			n = 3
		}
		p.sets = append(p.sets, did("bench-press", "Bench Press", day, n)...)
	}
	// December 2025 against a November that the year cuts into: six days of
	// sets spread over thirty would read as a rise. Nothing is compared.
	ch, err := service(p).Changes(context.Background(), user, "2025-12")
	if err != nil {
		t.Fatal(err)
	}
	if ch.Ready() || len(ch.Items) != 0 {
		t.Errorf("December 2025 = ready %v %+v, want nothing to compare", ch.Ready(), ch.Items)
	}
	// January 2026 against the whole of December: inside the year.
	ch, err = service(p).Changes(context.Background(), user, "2026-01")
	if err != nil {
		t.Fatal(err)
	}
	if chest := item(t, ch, tstat.FamilyDose, "chest"); chest.From < 6.99 || chest.From > 7.01 || chest.To < 20.99 || chest.To > 21.01 {
		t.Errorf("chest = %+v, want 7 to 21 sets a week", chest)
	}
}

// One session in the first days of a month would average out to weeks' worth
// of sets, so until a week has passed the last full month is shown.
func TestTheFirstDaysOfAMonthShowTheMonthBefore(t *testing.T) {
	t.Parallel()
	p := person{weights: lift.Weights{"bench-press": {"chest": 1}}}
	for day := time.Date(2026, 8, 1, 18, 0, 0, 0, time.UTC); day.Before(time.Date(2026, 10, 4, 0, 0, 0, 0, time.UTC)); day = day.AddDate(0, 0, 7) {
		p.sets = append(p.sets, heavy("bench-press", "Bench Press", day, 80))
	}
	for _, c := range []struct {
		name, month, want string
		day               int
		ready             bool
	}{
		{"six days in, by default", "", "2026-09", 6, true},
		{"six days in, asked for by name", "2026-10", "2026-10", 6, false},
		{"seven days in, by default", "", "2026-10", 7, true},
	} {
		p.now = time.Date(2026, 10, c.day, 12, 0, 0, 0, time.UTC)
		ch, err := service(p).Changes(t.Context(), user, c.month)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := ch.Month.Format("2006-01"); got != c.want || ch.Ready() != c.ready {
			t.Errorf("%s: month %s ready %v, want %s %v", c.name, got, ch.Ready(), c.want, c.ready)
		}
	}
}
