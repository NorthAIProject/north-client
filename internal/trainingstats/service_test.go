package trainingstats

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/NorthAIProject/north-client/internal/biometrics"
	"github.com/NorthAIProject/north-client/internal/health"
	"github.com/NorthAIProject/north-client/internal/horizon"
	"github.com/NorthAIProject/north-client/internal/horizon/forecast"
	"github.com/NorthAIProject/north-client/internal/lifts/lift"
	"github.com/NorthAIProject/north-client/internal/preferences"
	"github.com/NorthAIProject/north-client/internal/progresschecks/progresscheck"
	apperr "github.com/NorthAIProject/north-client/internal/shared/errors"
	"github.com/NorthAIProject/north-client/internal/trainingstats/tstat"
	"github.com/NorthAIProject/north-client/internal/users"
	"github.com/NorthAIProject/north-client/internal/workouts"
)

// at is the moment every test reads the person at: a Friday noon.
var at = time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)

var user = users.User{ID: uuid.MustParse("11111111-1111-1111-1111-111111111111"), Timezone: "UTC"}

// person is a fake of every slice the stats read.
type person struct {
	sets     []lift.Set
	synced   []health.Stored
	typed    []biometrics.Biometric
	checks   []progresscheck.Check
	units    string
	noPrefs  bool
	identity map[string]string
	records  map[string][]tstat.RepRecord
	// now is the moment the sets are read at, when it is not at.
	now time.Time
	// weights are the catalogue muscle weights of the logged exercises.
	weights lift.Weights
	// plans is the plan side; nil is somebody the workouts slice was never
	// wired for.
	plans *planner
	// asked records the metric and window the synced weights were read by.
	asked *[]string
}

func (p person) History(context.Context, users.User) ([]lift.Set, lift.Weights, time.Time, error) {
	if !p.now.IsZero() {
		return p.sets, p.weights, p.now, nil
	}
	return p.sets, p.weights, at, nil
}

func (p person) Between(_ context.Context, _ uuid.UUID, metric string, since, until time.Time) ([]health.Stored, error) {
	if p.asked != nil {
		*p.asked = append(*p.asked, metric)
	}
	var out []health.Stored
	for _, r := range p.synced {
		if !r.StartedAt.Before(since) && !r.StartedAt.After(until) {
			out = append(out, r)
		}
	}
	return out, nil
}

func (p person) Get(context.Context, uuid.UUID) (preferences.Preferences, error) {
	if p.noPrefs {
		return preferences.Preferences{}, apperr.ErrNotFound
	}
	return preferences.Preferences{UnitsSystem: p.units}, nil
}

func (p person) LiftIdentity(_ context.Context, _ uuid.UUID, key string) (string, string, error) {
	name, ok := p.identity[key]
	if !ok {
		return "", "", apperr.ErrNotFound
	}
	return "", name, nil
}

func (p person) RepRecords(_ context.Context, _ uuid.UUID, key string) ([]tstat.RepRecord, error) {
	return p.records[key], nil
}

type typed struct{ rows []biometrics.Biometric }

func (t typed) History(context.Context, uuid.UUID, int) ([]biometrics.Biometric, error) {
	return t.rows, nil
}

type checks struct{ rows []progresscheck.Check }

func (c checks) History(context.Context, users.User) ([]progresscheck.Check, error) {
	return c.rows, nil
}

func service(p person) *Service {
	src := Sources{
		Lifts: p, Readings: p, Preferences: p, Records: p,
		Measurements: typed{p.typed}, Checks: checks{p.checks},
	}
	if p.plans != nil {
		src.Plans, src.Sessions, src.Names, src.Catalog = p.plans, p.plans, p.plans, p.plans
	}
	s := NewService(src)
	s.now = func() time.Time { return at }
	return s
}

// trained is weeks of a lift done twice a week, three sets of five, its
// estimated max ending at endKg after rising perDay.
func trained(slug, name string, weeks int, endKg, perDay float64) []lift.Set {
	var out []lift.Set
	for d := float64(weeks * 7); d >= 0; d -= 3.5 {
		when := at.Add(-time.Duration(d * float64(forecast.Day)))
		y, m, dd := when.Date()
		w := (endKg - perDay*d) * 6 / 7
		for n := 1; n <= 3; n++ {
			out = append(out, lift.Set{
				ExerciseSlug: slug, ExerciseName: name, Kind: lift.KindWork, SetNumber: n,
				WeightKg: w, Reps: 5, PerformedAt: when, LogDate: time.Date(y, m, dd, 0, 0, 0, 0, time.UTC),
			})
		}
	}
	return out
}

// weighIns is a synced weight every step days over the last days, ending at
// endKg after changing perDay, with a fixed wobble so it is not a line.
func weighIns(days, step int, endKg, perDay float64) []health.Stored {
	var out []health.Stored
	for d := days; d >= 0; d -= step {
		wobble := float64((d*7)%5-2) * 0.15
		out = append(out, health.Stored{
			Source: "health_connect", Metric: horizon.MetricBodyMass,
			Value: endKg - perDay*float64(d) + wobble, StartedAt: at.AddDate(0, 0, -d).Add(-4 * time.Hour),
		})
	}
	return out
}

func f(v float64) *float64 { return &v }

// regular is somebody with a rising squat, a flat bench, a curl done twice,
// two months of weigh-ins and two progress checks.
func regular() person {
	var sets []lift.Set
	sets = append(sets, trained("barbell-squat", "Barbell Squat", 10, 140, 0.15)...)
	sets = append(sets, trained("bench-press", "Bench Press", 10, 90, 0)...)
	sets = append(sets, trained("", "Cable Curl", 0, 30, 0)...)
	sets = append(sets, lift.Set{
		ExerciseName: "cable curl ", Kind: lift.KindWork, SetNumber: 1, WeightKg: 24, Reps: 8,
		PerformedAt: at.AddDate(0, 0, -9), LogDate: at.AddDate(0, 0, -9).Truncate(24 * time.Hour),
	})
	carried := 81.0
	return person{
		sets:   sets,
		synced: weighIns(60, 2, 80, -0.05),
		typed:  []biometrics.Biometric{{WeightKg: 80.9, HeightCm: 178, CreatedAt: at.AddDate(0, 0, -15)}},
		checks: []progresscheck.Check{
			{MeasuredOn: at.AddDate(0, 0, -5), Measurements: progresscheck.Measurements{WeightKg: &carried, WaistCm: f(84.5), HipsCm: f(98)}, WeightCarried: true},
			{MeasuredOn: at.AddDate(0, 0, -26), Measurements: progresscheck.Measurements{WeightKg: f(81.4), WaistCm: f(86), HipsCm: f(98.5), ArmCm: f(36)}},
			{MeasuredOn: at.AddDate(0, 0, -120), Measurements: progresscheck.Measurements{WaistCm: f(90), ChestCm: f(102)}},
		},
		units:    preferences.UnitsMetric,
		identity: map[string]string{"barbell-squat": "Barbell Squat", "cable curl": "Cable Curl"},
		// A plan written seven weeks ago and edited three weeks ago: the
		// edit is inside a month's window, the writing is not.
		plans: &planner{versions: []workouts.PlanVersion{
			{IntakeID: planID, Name: "Upper Lower", Source: workouts.SourceAI, CreatedAt: at.AddDate(0, 0, -49)},
			{IntakeID: planID, Name: "Upper Lower", Source: workouts.SourceEdited, CreatedAt: at.AddDate(0, 0, -23)},
		}},
		records: map[string][]tstat.RepRecord{"barbell-squat": {
			{Reps: 1, WeightKg: 132.5, On: time.Date(2026, 10, 2, 0, 0, 0, 0, time.UTC)},
			{Reps: 5, WeightKg: 120, On: time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)},
			{Reps: 8, WeightKg: 102.5, On: time.Date(2026, 6, 14, 0, 0, 0, 0, time.UTC)},
		}},
	}
}

// beginner has logged one lift twice and weighed in twice.
func beginner() person {
	return person{
		sets:   trained("", "Goblet Squat", 1, 40, 0)[3:],
		synced: weighIns(4, 4, 70, 0),
		units:  preferences.UnitsMetric,
	}
}

func liftNamed(t *testing.T, st Strength, key string) Lift {
	t.Helper()
	for _, l := range st.Lifts {
		if l.Key == key {
			return l
		}
	}
	t.Fatalf("no lift %q in %+v", key, st.Lifts)
	return Lift{}
}

// A lift's state here comes from Horizon's classifier on Horizon's series,
// so a lift both can read gets the same word on both screens.
func TestStrengthReadsEachLiftAsHorizonDoes(t *testing.T) {
	p := regular()
	st, err := service(p).Strength(context.Background(), user, "quarter")
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Lifts) != 3 || st.Lifts[2].Key != "cable curl" {
		t.Fatalf("lifts = %+v, want squat and bench, then the curl trained least", st.Lifts)
	}
	histories := forecast.LiftHistories(p.sets)
	for i, l := range st.Lifts {
		if want := forecast.ForecastLift(histories[i], at, forecast.Pause{}).Plateau; l.Key != histories[i].Key || l.Status != want {
			t.Errorf("%s: status %q, Horizon says %q", l.Key, l.Status, want)
		}
	}

	squat := liftNamed(t, st, "barbell-squat")
	if squat.Status != forecast.ProgressProgressing || !squat.Ready() || len(squat.Needs) != 0 {
		t.Errorf("squat = %+v", squat)
	}
	if !squat.HasSlope || squat.SlopePctPerWeek < 0.7 || squat.SlopePctPerWeek > 0.8 {
		t.Errorf("squat slope = %.3f %v, want about 0.75%% a week (0.15 kg a day at 140)", squat.SlopePctPerWeek, squat.HasSlope)
	}
	records := 0
	for _, p := range squat.Points {
		if p.PR {
			records++
		}
	}
	if records == 0 || squat.Points[0].At.Before(st.Range.Since) {
		t.Errorf("squat has %d records in %d points from %s", records, len(squat.Points), squat.Points[0].At)
	}
	if got := squat.Read().Variant(); !strings.HasPrefix(got, "progressing") {
		t.Errorf("squat read = %q", got)
	}

	bench := liftNamed(t, st, "bench-press")
	if bench.Status != forecast.ProgressPlateau || bench.ExposuresSincePR != 20 || bench.MarkKg != 90 {
		t.Errorf("bench = status %q, %d sessions since a record, mark %.1f; want a plateau, 20 and 90", bench.Status, bench.ExposuresSincePR, bench.MarkKg)
	}
	if got := bench.Read().Variant(); got != "plateau_stalled" {
		t.Errorf("bench read = %q", got)
	}
}

// What is missing is counted by the classifier's own rule (six sessions in
// six weeks), not the forecast's (six in twelve): a lift that is not ready
// always says what it needs, and never "6 of 6".
func TestALiftThatIsNotReadySaysWhatItNeeds(t *testing.T) {
	st, err := service(regular()).Strength(context.Background(), user, "")
	if err != nil {
		t.Fatal(err)
	}
	curl := liftNamed(t, st, "cable curl")
	if curl.Ready() || curl.HasSlope || len(curl.Needs) != 1 {
		t.Fatalf("curl = %+v", curl)
	}
	if n := curl.Needs[0]; n.Code != forecast.NeedLiftSessions || n.Have != 2 || n.Want != 6 || n.Subject != "Cable Curl" {
		t.Errorf("need = %+v", n)
	}
	if len(curl.Points) != 2 {
		t.Errorf("curl has %d points; a lift that is not ready still shows its history", len(curl.Points))
	}

	// Eight sessions in twelve weeks would do for a forecast. Only four of
	// them are in the last six weeks.
	sparse := person{sets: trained("deadlift", "Deadlift", 12, 180, 0.1)}
	var thinned []lift.Set
	for _, s := range sparse.sets {
		if int(at.Sub(s.PerformedAt).Hours()/24)%10 < 2 {
			thinned = append(thinned, s)
		}
	}
	st, err = service(person{sets: thinned}).Strength(context.Background(), user, "")
	if err != nil {
		t.Fatal(err)
	}
	l := st.Lifts[0]
	if l.Ready() || len(l.Needs) != 1 || l.Needs[0].Have >= l.Needs[0].Want || l.Needs[0].Have != l.Sessions {
		t.Errorf("sparse lift = status %q, needs %+v, sessions %d", l.Status, l.Needs, l.Sessions)
	}

	// Six sessions inside six weeks, none inside the last four.
	var stale []lift.Set
	for d := 41; d >= 31; d -= 2 {
		when := at.AddDate(0, 0, -d)
		stale = append(stale, lift.Set{ExerciseName: "Row", Kind: lift.KindWork, WeightKg: 60, Reps: 8, PerformedAt: when, LogDate: when.Truncate(24 * time.Hour)})
	}
	st, err = service(person{sets: stale}).Strength(context.Background(), user, "")
	if err != nil {
		t.Fatal(err)
	}
	l = st.Lifts[0]
	if l.Ready() || len(l.Needs) != 1 || l.Needs[0].Code != forecast.NeedLiftRecent {
		t.Errorf("stale lift = status %q, needs %+v", l.Status, l.Needs)
	}
	if got := l.Read().Variant(); got != "insufficient_recent" {
		t.Errorf("stale read = %q", got)
	}
}

// Horizon shows a state only for a lift it can also forecast: six sessions
// over at least four weeks, the last within three. The classifier itself
// asks for six sessions in six weeks, and that is what is shown here, so a
// lift trained hard for three weeks has a state here before Horizon gives
// it one. The two never give different states, only a state and none.
func TestALiftTooNewToForecastStillHasAState(t *testing.T) {
	var sets []lift.Set
	for i, d := range []int{20, 16, 12, 8, 4, 0} {
		when := at.AddDate(0, 0, -d)
		sets = append(sets, lift.Set{
			ExerciseSlug: "overhead-press", ExerciseName: "Overhead Press", Kind: lift.KindWork,
			WeightKg: 40 + float64(i), Reps: 5, PerformedAt: when, LogDate: when.Truncate(24 * time.Hour),
		})
	}
	st, err := service(person{sets: sets}).Strength(context.Background(), user, "")
	if err != nil {
		t.Fatal(err)
	}
	l := st.Lifts[0]
	if l.Status != forecast.ProgressProgressing || !l.Ready() || !l.HasSlope || len(l.Needs) != 0 {
		t.Errorf("lift = %+v, want it progressing and ready", l)
	}
	if got := forecast.ForecastLift(forecast.LiftHistories(sets)[0], at, forecast.Pause{}).Plateau; got != forecast.ProgressInsufficient {
		t.Errorf("Horizon reads it %q; this test is about a lift Horizon cannot forecast yet", got)
	}
}

// The range cuts what is drawn. It does not change what is a record, the
// state, or how long since the last record.
func TestTheRangeOnlyCutsThePoints(t *testing.T) {
	svc := service(regular())
	year, err := svc.Strength(context.Background(), user, "year")
	if err != nil {
		t.Fatal(err)
	}
	week, err := svc.Strength(context.Background(), user, "week")
	if err != nil {
		t.Fatal(err)
	}
	for i, wide := range year.Lifts {
		narrow := week.Lifts[i]
		if narrow.Status != wide.Status || narrow.ExposuresSincePR != wide.ExposuresSincePR || narrow.SlopePctPerWeek != wide.SlopePctPerWeek {
			t.Errorf("%s reads differently by range: %+v against %+v", wide.Key, narrow, wide)
		}
		if len(narrow.Points) >= len(wide.Points) && wide.Key != "cable curl" {
			t.Errorf("%s: %d points in a week, %d in a year", wide.Key, len(narrow.Points), len(wide.Points))
		}
		tail := wide.Points[len(wide.Points)-len(narrow.Points):]
		for j := range narrow.Points {
			if narrow.Points[j] != tail[j] {
				t.Errorf("%s: point %d is %+v in a week and %+v in a year", wide.Key, j, narrow.Points[j], tail[j])
			}
		}
	}
}

func TestStrengthShowsTheMostTrainedLifts(t *testing.T) {
	var sets []lift.Set
	names := []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j"}
	for i, name := range names {
		sets = append(sets, trained("", name, i+1, 100, 0)...)
	}
	st, err := service(person{sets: sets}).Strength(context.Background(), user, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Lifts) != MaxLifts || st.Lifts[0].Key != "j" || st.Lifts[MaxLifts-1].Key != "c" {
		t.Errorf("%d lifts, first %q", len(st.Lifts), st.Lifts[0].Key)
	}
	if st.Range.Key != DefaultRange {
		t.Errorf("range = %q, want %q when none is asked for", st.Range.Key, DefaultRange)
	}

	none, err := service(person{}).Strength(context.Background(), user, "")
	if err != nil || len(none.Lifts) != 0 {
		t.Errorf("no sets gave %+v %v", none.Lifts, err)
	}
}

func TestWindow(t *testing.T) {
	for key, want := range map[string]string{
		"": "quarter", "week": "week", "month": "month", "quarter": "quarter", "year": "year",
		"today": "quarter", "yesterday": "quarter", "forever": "quarter",
	} {
		if got := Window(key, time.UTC, at); got.Key != want || !got.Contains(at) {
			t.Errorf("Window(%q) = %q containing now %v, want %q", key, got.Key, got.Contains(at), want)
		}
	}
}

// Weights are read from all three places one can land, whichever phone or
// scale synced them, and a weight a check only carried over is not one.
func TestBodyGathersEveryWeighIn(t *testing.T) {
	p := regular()
	var asked []string
	p.asked = &asked
	b, err := service(p).Body(context.Background(), user, "month")
	if err != nil {
		t.Fatal(err)
	}
	if len(asked) != 1 || asked[0] != "body_mass" {
		t.Errorf("synced weights were read as %v", asked)
	}
	on := func(daysAgo int) (float64, bool) {
		day := at.AddDate(0, 0, -daysAgo).Format(time.DateOnly)
		for _, p := range b.Weight.Raw {
			if p.At.Format(time.DateOnly) == day {
				return p.Value, true
			}
		}
		return 0, false
	}
	// Day 15 has only the typed weight, day 26 the mean of the synced
	// weight and the check's, and day 5 only the check's carried one.
	if v, ok := on(15); !ok || v != 80.9 {
		t.Errorf("typed weigh-in = %.2f %v", v, ok)
	}
	synced26 := 80 + 0.05*26 + float64((26*7)%5-2)*0.15
	if v, ok := on(26); !ok || math.Abs(v-(synced26+81.4)/2) > 1e-9 {
		t.Errorf("day 26 = %.3f %v, want the mean of %.2f and 81.4", v, ok, synced26)
	}
	if _, ok := on(5); ok {
		t.Error("a carried weight was read as a weigh-in")
	}
	if len(b.Weight.Raw) != len(b.Weight.Trend) || b.Weight.Raw[0].At.Before(b.Range.Since) {
		t.Errorf("%d raw and %d trend points from %s", len(b.Weight.Raw), len(b.Weight.Trend), b.Weight.Raw[0].At)
	}
	if !b.Weight.Ready() || len(b.Weight.Needs()) != 0 || b.Weight.Readings < tstat.RateMinReadings {
		t.Fatalf("weight = %+v", b.Weight)
	}
	// Losing 0.05 kg a day is 0.35 kg a week; the trend lags and the
	// wobble is not symmetric, so only the neighbourhood is asserted.
	if b.Weight.RateKgPerWeek > -0.2 || b.Weight.RateKgPerWeek < -0.5 {
		t.Errorf("rate = %.3f kg a week, want about -0.35", b.Weight.RateKgPerWeek)
	}
	if got := b.Weight.Read().Variant(); got != "falling" {
		t.Errorf("read = %q", got)
	}

	if len(b.Girths) != 3 || b.Girths[0].Key != tstat.GirthWaist || b.Girths[1].Key != tstat.GirthHips || b.Girths[2].Key != tstat.GirthArm {
		t.Fatalf("girths = %+v, want waist, hips and arm: the chest was measured before the month", b.Girths)
	}
	if w := b.Girths[0].Points; len(w) != 2 || w[0].Value != 86 || w[1].Value != 84.5 {
		t.Errorf("waist = %+v", w)
	}
}

// The trend line is the same line whatever range it is looked at through.
// It moves per weigh-in, so for somebody who weighs once a week it takes
// months to forget where it started: it is always started from the same
// day, well before the longest range, and never from the range asked for.
func TestTheWeightTrendDoesNotDependOnTheRange(t *testing.T) {
	for name, p := range map[string]person{
		"every other day": regular(),
		"once a week":     {synced: weighIns(700, 7, 80, -0.02)},
	} {
		svc := service(p)
		var first Body
		for i, key := range []string{"year", "quarter", "month", "week"} {
			b, err := svc.Body(context.Background(), user, key)
			if err != nil {
				t.Fatal(err)
			}
			if i == 0 {
				first = b
				continue
			}
			if len(b.Weight.Trend) == 0 || len(b.Weight.Trend) > len(first.Weight.Trend) {
				t.Fatalf("%s: %d points in a %s, %d in a year", name, len(b.Weight.Trend), key, len(first.Weight.Trend))
			}
			tail := first.Weight.Trend[len(first.Weight.Trend)-len(b.Weight.Trend):]
			for j, pt := range b.Weight.Trend {
				if !pt.At.Equal(tail[j].At) || pt.Value != tail[j].Value {
					t.Errorf("%s: point %d is %.4f in a %s and %.4f in a year", name, j, pt.Value, key, tail[j].Value)
				}
			}
			if b.Weight.RateKgPerWeek != first.Weight.RateKgPerWeek || b.Weight.TrendKg != first.Weight.TrendKg || b.Weight.HasRate != first.Weight.HasRate {
				t.Errorf("%s: rate and level differ in a %s: %+v against %+v", name, key, b.Weight, first.Weight)
			}
		}
	}

	svc := service(regular())
	month, err := svc.Body(context.Background(), user, "month")
	if err != nil {
		t.Fatal(err)
	}
	week, err := svc.Body(context.Background(), user, "week")
	if err != nil {
		t.Fatal(err)
	}
	if len(week.Weight.Trend) == 0 || len(week.Weight.Trend) >= len(month.Weight.Trend) {
		t.Fatalf("%d points in a week, %d in a month", len(week.Weight.Trend), len(month.Weight.Trend))
	}
	tail := month.Weight.Trend[len(month.Weight.Trend)-len(week.Weight.Trend):]
	for i, p := range week.Weight.Trend {
		if !p.At.Equal(tail[i].At) || math.Abs(p.Value-tail[i].Value) > 1e-3 {
			t.Errorf("point %d: %.4f in a week, %.4f in a month", i, p.Value, tail[i].Value)
		}
	}
	if week.Weight.RateKgPerWeek != month.Weight.RateKgPerWeek || week.Weight.TrendKg != month.Weight.TrendKg {
		t.Errorf("rate and level differ by range: %+v against %+v", week.Weight, month.Weight)
	}
	// The first trend value of the window is not its first raw value: the
	// trend was already running when the window opened.
	if week.Weight.Trend[0].Value == week.Weight.Raw[0].Value {
		t.Error("the trend was seeded at the start of the window")
	}
}

func TestBodyWithTooLittleSaysWhatItNeeds(t *testing.T) {
	b, err := service(beginner()).Body(context.Background(), user, "")
	if err != nil {
		t.Fatal(err)
	}
	needs := b.Weight.Needs()
	if b.Weight.Ready() || len(needs) != 1 || needs[0].Code != forecast.NeedWeighIns || needs[0].Have != 2 || needs[0].Want != 5 {
		t.Errorf("weight = %+v, needs %+v", b.Weight, needs)
	}
	if len(b.Weight.Raw) != 2 || len(b.Girths) != 0 {
		t.Errorf("raw = %+v, girths = %+v", b.Weight.Raw, b.Girths)
	}

	// Five days weighed, all in the last five: enough readings, too short a
	// stretch. It says which, and never "5 of 5".
	b, err = service(person{synced: weighIns(4, 1, 70, 0)}).Body(context.Background(), user, "")
	if err != nil {
		t.Fatal(err)
	}
	needs = b.Weight.Needs()
	if b.Weight.Ready() || b.Weight.Readings != 5 || len(needs) != 1 || needs[0].Code != NeedWeighInSpan || needs[0].Have != 4 || needs[0].Want != 7 {
		t.Errorf("weight = %+v, needs %+v", b.Weight, needs)
	}
	if got := b.Weight.Read().Variant(); got != "needs_span" {
		t.Errorf("read = %q", got)
	}
	view := ProjectBody(context.Background(), b)
	if view.Weight.State != StateNeedsData || view.Weight.RatePerWeekKg != nil || !strings.Contains(view.Weight.Needs[0].Text, "4 of 7 days") {
		t.Errorf("view = %+v", view.Weight)
	}

	// With every source absent there is simply nothing, not an error.
	empty, err := NewService(Sources{Lifts: person{}}).Body(context.Background(), user, "")
	if err != nil || empty.Weight.Ready() || len(empty.Weight.Raw) != 0 || empty.Imperial {
		t.Errorf("no sources gave %+v %v", empty, err)
	}
}

// A check measured this morning is dated to noon, which has not come yet.
// It still counts today.
func TestACheckMeasuredThisMorningCounts(t *testing.T) {
	p := person{checks: []progresscheck.Check{
		{MeasuredOn: time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC), Measurements: progresscheck.Measurements{WeightKg: f(79.5), WaistCm: f(84)}},
		{MeasuredOn: time.Date(2026, 11, 21, 0, 0, 0, 0, time.UTC), Measurements: progresscheck.Measurements{WeightKg: f(60), WaistCm: f(60)}},
	}}
	svc := service(p)
	svc.now = func() time.Time { return time.Date(2026, 11, 20, 7, 30, 0, 0, time.UTC) }
	b, err := svc.Body(context.Background(), user, "week")
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Weight.Raw) != 1 || b.Weight.Raw[0].Value != 79.5 {
		t.Errorf("raw = %+v, want this morning's 79.5 and not tomorrow's", b.Weight.Raw)
	}
	if len(b.Girths) != 1 || len(b.Girths[0].Points) != 1 || b.Girths[0].Points[0].Value != 84 {
		t.Errorf("girths = %+v", b.Girths)
	}
}

func TestUnitsFollowThePreference(t *testing.T) {
	p := regular()
	p.units = preferences.UnitsImperial
	st, err := service(p).Strength(context.Background(), user, "")
	if err != nil || !st.Imperial {
		t.Fatalf("imperial = %v %v", st.Imperial, err)
	}
	view := ProjectStrength(context.Background(), st)
	bench := view.Lifts[1]
	// 90 kg is 198.4 lb. The wire stays in kilograms.
	if view.Units != "imperial" || !strings.Contains(bench.Read, "198.4 lb") || bench.Points[0].E1RMKg != 90 {
		t.Errorf("units %q, read %q, first point %.1f", view.Units, bench.Read, bench.Points[0].E1RMKg)
	}

	// Nobody has saved a preference: metric, not an error.
	p.noPrefs = true
	b, err := service(p).Body(context.Background(), user, "")
	if err != nil || b.Imperial {
		t.Errorf("no preferences gave imperial = %v, %v", b.Imperial, err)
	}
}

func TestRepRecordsOfALiftNeverLoggedIsNotFound(t *testing.T) {
	svc := service(regular())
	if _, err := svc.RepRecords(context.Background(), user, "zercher squat"); !errors.Is(err, apperr.ErrNotFound) {
		t.Errorf("err = %v, want not found", err)
	}
	// Logged, with no set that counts toward a rep record: found, no rows.
	table, err := svc.RepRecords(context.Background(), user, "cable curl")
	if err != nil || table.Name != "Cable Curl" || len(table.Rows) != 0 {
		t.Errorf("table = %+v %v", table, err)
	}
	table, err = svc.RepRecords(context.Background(), user, "barbell-squat")
	if err != nil || len(table.Rows) != 3 || table.Key != "barbell-squat" {
		t.Errorf("table = %+v %v", table, err)
	}
}
