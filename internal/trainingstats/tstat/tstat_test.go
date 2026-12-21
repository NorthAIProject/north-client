package tstat_test

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/NorthAIProject/north-client/internal/horizon/forecast"
	"github.com/NorthAIProject/north-client/internal/lifts/lift"
	"github.com/NorthAIProject/north-client/internal/progresschecks/progresscheck"
	"github.com/NorthAIProject/north-client/internal/trainingstats/tstat"
)

var now = time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)

// ago is noon the given days before now.
func ago(days int) time.Time { return now.AddDate(0, 0, -days) }

// history is a lift trained on the given days-ago, oldest first, at values.
func history(daysAgo []int, values []float64) forecast.LiftHistory {
	h := forecast.LiftHistory{Key: "squat", Name: "Squat"}
	for i, d := range daysAgo {
		h.Points = append(h.Points, forecast.Point{At: ago(d), Value: values[i]})
	}
	return h
}

// trained is a lift trained once on each of the given days-ago, oldest
// first: one single at each value, so each day's estimated max is the value.
// It returns the lift's history and every record, both read from the same
// sets the way the service reads them.
func trained(daysAgo []int, values []float64) (forecast.LiftHistory, []lift.Record) {
	var sets []lift.Set
	for i, d := range daysAgo {
		y, m, dd := ago(d).Date()
		sets = append(sets, lift.Set{
			ExerciseSlug: "squat", ExerciseName: "Squat", Kind: lift.KindWork,
			WeightKg: values[i], Reps: 1, PerformedAt: ago(d), LogDate: time.Date(y, m, dd, 0, 0, 0, 0, time.UTC),
		})
	}
	histories := forecast.LiftHistories(sets)
	if len(histories) == 0 {
		return forecast.LiftHistory{Key: "squat", Name: "Squat"}, nil
	}
	return histories[0], lift.Records(sets)
}

// Record days are exactly the days lift.Records finds a record on: the
// chart's dots, the records list and awards read one rule.
func TestSeriesMarksTheDaysLiftRecordsFinds(t *testing.T) {
	t.Parallel()
	days := []int{70, 63, 56, 49, 42, 35, 28}
	cases := []struct {
		name   string
		values []float64
		want   []bool
	}{
		{"the first day is the baseline, never a record", []float64{100, 100, 100, 100, 100, 100, 100}, []bool{false, false, false, false, false, false, false}},
		{"any gain over the best so far is a record", []float64{100, 102, 101, 104, 104, 103, 106}, []bool{false, true, false, true, false, false, true}},
		{"small steady gains are each a record", []float64{100, 100.6, 101.2, 101.8, 102.4, 103, 103.6}, []bool{false, true, true, true, true, true, true}},
		{"a record after a drop must beat the old best, not the drop", []float64{100, 90, 95, 100.5, 102, 80, 102.5}, []bool{false, false, false, true, true, false, true}},
		{"a gain inside the 0.05 kg margin is not a record", []float64{100, 100.04, 100.04, 100.04, 100.04, 100.04, 100.04}, []bool{false, false, false, false, false, false, false}},
	}
	for _, c := range cases {
		h, records := trained(days, c.values)
		got := tstat.Series(h, records, time.Time{})
		if len(got) != len(c.want) {
			t.Fatalf("%s: %d points", c.name, len(got))
		}
		highest := 0.0
		for i, p := range got {
			if p.PR != c.want[i] {
				t.Errorf("%s: day %d (%.2f) record = %v, want %v", c.name, i, p.E1RMKg, p.PR, c.want[i])
			}
			if p.PR && p.E1RMKg <= highest {
				t.Errorf("%s: day %d is marked a record at %.2f but %.2f came before", c.name, i, p.E1RMKg, highest)
			}
			highest = math.Max(highest, p.E1RMKg)
		}
	}
}

// Another lift's records never mark this one.
func TestSeriesReadsOnlyItsOwnLiftsRecords(t *testing.T) {
	t.Parallel()
	h, _ := trained([]int{14, 7}, []float64{100, 100})
	other := []lift.Record{{Set: lift.Set{ExerciseSlug: "bench", PerformedAt: ago(7)}}}
	for _, p := range tstat.Series(h, other, time.Time{}) {
		if p.PR {
			t.Errorf("day %v marked by another lift's record", p.At)
		}
	}
}

// A record is a record whatever range is being looked at: the range cuts
// the series, it does not move the baseline.
func TestSeriesJudgesRecordsOverTheWholeHistory(t *testing.T) {
	t.Parallel()
	h, records := trained([]int{70, 63, 56, 49, 42, 35, 28}, []float64{120, 100, 102, 104, 110, 121, 123})
	got := tstat.Series(h, records, ago(50))
	if len(got) != 4 || !got[0].At.Equal(ago(49)) {
		t.Fatalf("points = %+v, want the four on or after day 49", got)
	}
	// Against a baseline of the first day in range (104) 110 would be a
	// record. Against the real one (120) only 121 and 123 are.
	for i, want := range []bool{false, false, true, true} {
		if got[i].PR != want {
			t.Errorf("point %d (%.0f) record = %v, want %v", i, got[i].E1RMKg, got[i].PR, want)
		}
	}
	if len(tstat.Series(h, records, ago(1))) != 0 {
		t.Error("a range after the last session should be empty")
	}
}

func TestExposuresSincePRAndMarkToBeat(t *testing.T) {
	t.Parallel()
	days := []int{70, 63, 56, 49, 42, 35, 28}
	cases := []struct {
		name      string
		days      []int
		values    []float64
		exposures int
		mark      float64
		hasMark   bool
	}{
		{"never trained", nil, nil, 0, 0, false},
		{"one session", []int{7}, []float64{100}, 0, 100, true},
		{"no record yet counts from the first day", days, []float64{100, 100, 99, 100, 100, 100, 100}, 6, 100, true},
		{"the latest day is the record", days, []float64{100, 100, 100, 100, 100, 100, 105}, 0, 105, true},
		{"three sessions since", days, []float64{100, 100, 100, 105, 104, 105, 104.5}, 3, 105, true},
	}
	for _, c := range cases {
		h, records := trained(c.days, c.values)
		points := tstat.Series(h, records, time.Time{})
		if got := tstat.ExposuresSincePR(points); got != c.exposures {
			t.Errorf("%s: exposures = %d, want %d", c.name, got, c.exposures)
		}
		mark, ok := tstat.MarkToBeat(points)
		if ok != c.hasMark || mark != c.mark {
			t.Errorf("%s: mark = %.1f %v, want %.1f %v", c.name, mark, ok, c.mark, c.hasMark)
		}
	}
}

// The slope is the one forecast.Progress classifies by: a lift it calls
// progressing has a slope at or over its threshold, and sessions older than
// eight weeks do not move it.
func TestSlopeIsTheOneProgressReads(t *testing.T) {
	t.Parallel()
	rising := history([]int{49, 42, 35, 28, 21, 14, 7, 0}, []float64{100, 101, 102, 103, 104, 105, 106, 107})
	slope, ok := tstat.Slope(rising, now)
	if !ok || math.Abs(slope-100.0/107) > 0.01 {
		t.Errorf("slope = %.3f %v, want about %.3f%% a week (1 kg a week at 107)", slope, ok, 100.0/107)
	}
	if got := forecast.Progress(rising.Points, now); got != forecast.ProgressProgressing {
		t.Errorf("progress = %s", got)
	}

	old := history([]int{120, 110, 100, 49, 42, 35, 28, 21, 14, 7, 0}, []float64{300, 250, 200, 100, 101, 102, 103, 104, 105, 106, 107})
	if again, _ := tstat.Slope(old, now); math.Abs(again-slope) > 1e-9 {
		t.Errorf("slope with older sessions = %.4f, want %.4f: only eight weeks are read", again, slope)
	}

	if _, ok := tstat.Slope(history([]int{3}, []float64{100}), now); ok {
		t.Error("one session has no slope")
	}
}

func TestRepRecords(t *testing.T) {
	t.Parallel()
	day := func(d int) time.Time { return time.Date(2026, 9, d, 0, 0, 0, 0, time.UTC) }
	set := func(d int, kg float64, reps int, kind string) lift.Set {
		return lift.Set{ExerciseName: "Squat", LogDate: day(d), PerformedAt: day(d).Add(18 * time.Hour), WeightKg: kg, Reps: reps, Kind: kind}
	}
	got := tstat.RepRecords([]lift.Set{
		set(1, 100, 5, lift.KindWork),
		set(8, 105, 5, lift.KindWork),   // heavier: the record for five
		set(15, 105, 5, lift.KindWork),  // the same again: the earlier day keeps it
		set(3, 105, 5, lift.KindWarmup), // earlier still, but a warm-up
		set(2, 140, 1, lift.KindWork),   // a single
		set(4, 150, 1, lift.KindWarmup), // a heavier single that was a warm-up
		set(5, 60, 12, lift.KindDrop),   // a drop set is work
		set(6, 50, 13, lift.KindWork),   // past twelve reps
		set(7, 0, 8, lift.KindWork),     // bodyweight
		set(9, 80, 8, ""),               // logged before kinds existed: work
		set(10, 80, 8, lift.KindWork),   // tie on a later day
		set(11, 79.5, 8, lift.KindWork), // lighter
		set(12, 120, 3, lift.KindWork),
	})
	want := []tstat.RepRecord{
		{Reps: 1, WeightKg: 140, On: day(2)},
		{Reps: 3, WeightKg: 120, On: day(12)},
		{Reps: 5, WeightKg: 105, On: day(8)},
		{Reps: 8, WeightKg: 80, On: day(9)},
		{Reps: 12, WeightKg: 60, On: day(5)},
	}
	if len(got) != len(want) {
		t.Fatalf("records = %+v", got)
	}
	for i := range want {
		if got[i].Reps != want[i].Reps || got[i].WeightKg != want[i].WeightKg || !got[i].On.Equal(want[i].On) {
			t.Errorf("row %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	if rows := tstat.RepRecords(nil); len(rows) != 0 {
		t.Errorf("no sets gave %+v", rows)
	}
}

// daily is one weigh-in on each of the given days-ago, oldest first.
func daily(daysAgo []int, values []float64) []forecast.Point {
	out := make([]forecast.Point, len(daysAgo))
	for i, d := range daysAgo {
		out[i] = forecast.Point{At: ago(d), Value: values[i]}
	}
	return out
}

func TestTrend(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		days   []int
		values []float64
		want   []float64
	}{
		{"nothing", nil, nil, nil},
		{"the first reading seeds it", []int{5}, []float64{80}, []float64{80}},
		{"each reading moves it a tenth of the way", []int{3, 2, 1}, []float64{80, 81, 79}, []float64{80, 80.1, 79.99}},
		// Days 10 to 4 have no reading. The trend picks up where it was:
		// the same values as three consecutive days.
		{"a missed week does not advance it", []int{11, 3, 2}, []float64{80, 81, 79}, []float64{80, 80.1, 79.99}},
		{"a gap of exactly three weeks carries on", []int{30, 9}, []float64{80, 90}, []float64{80, 81}},
		{"a longer gap starts again from the new reading", []int{31, 9, 8}, []float64{80, 90, 91}, []float64{80, 90, 90.1}},
	}
	for _, c := range cases {
		in := daily(c.days, c.values)
		got := tstat.Trend(in)
		if len(got) != len(c.want) {
			t.Fatalf("%s: %d points", c.name, len(got))
		}
		for i := range got {
			if math.Abs(got[i].Value-c.want[i]) > 1e-9 || !got[i].At.Equal(in[i].At) {
				t.Errorf("%s: point %d = %.4f at %s, want %.4f", c.name, i, got[i].Value, got[i].At.Format(time.DateOnly), c.want[i])
			}
		}
	}
}

func TestRatePerWeek(t *testing.T) {
	t.Parallel()
	// line is a trend falling 0.1 a day, read on the given days-ago.
	line := func(daysAgo ...int) []forecast.Point {
		out := make([]forecast.Point, len(daysAgo))
		for i, d := range daysAgo {
			out[i] = forecast.Point{At: ago(d), Value: 80 + 0.1*float64(d)}
		}
		return out
	}
	cases := []struct {
		name  string
		trend []forecast.Point
		want  float64
		ok    bool
	}{
		{"nothing", nil, 0, false},
		{"four days weighed in two weeks is too few", line(30, 25, 20, 12, 8, 4, 0), 0, false},
		{"five days, read from the last value before the window", line(20, 12, 9, 6, 3, 0), -0.7, true},
		{"a reading exactly two weeks back is in the window", line(14, 10, 7, 3, 0), -0.7, true},
		{"readings after now are not counted", append(line(20, 12, 9, 6, 3), forecast.Point{At: now.AddDate(0, 0, 2), Value: 70}), 0, false},
		// Five days weighed, all in the last five: the trend is too young.
		{"started under a week ago", line(4, 3, 2, 1, 0), 0, false},
		{"started ten days ago: read from the first reading", line(10, 8, 6, 3, 0), -0.7, true},
		// The value before the window is across a reseed, so it belongs to
		// an older trend and is not compared with.
		{"a reseed just before the window", append([]forecast.Point{{At: ago(40), Value: 95}}, line(13, 10, 7, 3, 0)...), -0.7, true},
		{"a reseed leaves under a week of trend", append([]forecast.Point{{At: ago(40), Value: 95}}, line(5, 4, 3, 2, 0)...), 0, false},
	}
	for _, c := range cases {
		got, ok := tstat.RatePerWeek(c.trend, now)
		if ok != c.ok || math.Abs(got-c.want) > 1e-9 {
			t.Errorf("%s: rate = %.3f %v, want %.3f %v", c.name, got, ok, c.want, c.ok)
		}
	}
	if n := tstat.RecentReadings(line(30, 14, 10, 0), now); n != 3 {
		t.Errorf("recent readings = %d, want 3", n)
	}

	// The span is what a rate that cannot be read yet is short of.
	spans := []struct {
		name  string
		trend []forecast.Point
		want  int
	}{
		{"nothing", nil, 0},
		{"five days running", line(4, 3, 2, 1, 0), 4},
		{"from the last value before the window", line(20, 12, 9, 6, 3, 0), 20},
		{"not across a reseed", append([]forecast.Point{{At: ago(40), Value: 95}}, line(5, 4, 3, 2, 0)...), 5},
	}
	for _, c := range spans {
		if got := tstat.RateSpanDays(c.trend, now); got != c.want {
			t.Errorf("%s: span = %d days, want %d", c.name, got, c.want)
		}
	}
}

func TestGirths(t *testing.T) {
	t.Parallel()
	f := func(v float64) *float64 { return &v }
	checks := []tstat.Measured{
		{At: ago(10), Measurements: progresscheck.Measurements{WaistCm: f(84), ArmCm: f(36)}},
		{At: ago(40), Measurements: progresscheck.Measurements{WaistCm: f(86), HipsCm: f(0)}},
		{At: ago(200), Measurements: progresscheck.Measurements{WaistCm: f(90), ChestCm: f(101)}},
	}
	got := tstat.Girths(checks, ago(90))
	if len(got) != 2 || got[0].Key != tstat.GirthWaist || got[1].Key != tstat.GirthArm {
		t.Fatalf("girths = %+v, want waist then arm: chest is before the range and hips was never measured", got)
	}
	waist := got[0].Points
	if len(waist) != 2 || waist[0].Value != 86 || waist[1].Value != 84 {
		t.Errorf("waist = %+v, want 86 then 84, oldest first", waist)
	}
}

func TestLiftReadVariants(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		read tstat.LiftRead
		want string
	}{
		{"too few sessions", tstat.LiftRead{Status: forecast.ProgressInsufficient, Sessions: 2}, "insufficient"},
		{"enough sessions, none lately", tstat.LiftRead{Status: forecast.ProgressInsufficient, Sessions: 6}, "insufficient_recent"},
		{"rising", tstat.LiftRead{Status: forecast.ProgressProgressing, SlopePctPerWeek: 0.8, HasSlope: true, ExposuresSincePR: 2}, "progressing"},
		{"rising, record last time", tstat.LiftRead{Status: forecast.ProgressProgressing, SlopePctPerWeek: 0.8, HasSlope: true}, "progressing_record"},
		{"holding", tstat.LiftRead{Status: forecast.ProgressHolding, HasSlope: true, ExposuresSincePR: 1}, "holding"},
		{"flat, two sessions since a record", tstat.LiftRead{Status: forecast.ProgressPlateau, HasSlope: true, ExposuresSincePR: 2}, "plateau"},
		{"flat, three sessions since a record", tstat.LiftRead{Status: forecast.ProgressPlateau, HasSlope: true, ExposuresSincePR: 3}, "plateau_stalled"},
		{"sliding", tstat.LiftRead{Status: forecast.ProgressSliding, SlopePctPerWeek: -0.6, HasSlope: true}, "sliding"},
		{"sliding, slope too small to print", tstat.LiftRead{Status: forecast.ProgressSliding, SlopePctPerWeek: -0.04, HasSlope: true}, "sliding_slight"},
		{"a state added later gets no read", tstat.LiftRead{Status: "peaking"}, ""},
	}
	for _, c := range cases {
		if got := c.read.Variant(); got != c.want {
			t.Errorf("%s: variant = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestLiftReadSentences(t *testing.T) {
	t.Parallel()
	stalled := tstat.LiftRead{Status: forecast.ProgressPlateau, HasSlope: true, ExposuresSincePR: 5, MarkKg: 120}
	record := tstat.LiftRead{Status: forecast.ProgressProgressing, SlopePctPerWeek: 0.84, HasSlope: true, MarkKg: 142.5}
	cases := []struct {
		name     string
		got      string
		contains []string
	}{
		{"english, metric", stalled.In("en", false), []string{"No new best in 5 sessions", "120.0 kg"}},
		{"english, imperial: converted, then rounded", stalled.In("en", true), []string{"264.6 lb"}},
		{"spanish writes a decimal comma", record.In("es", false), []string{"0,8%", "142,5 kg"}},
		{"european portuguese", record.In("pt-PT", false), []string{"está a subir", "registo"}},
		{"brazilian portuguese", record.In("pt-BR", false), []string{"está subindo", "registro"}},
		{"too few sessions", tstat.LiftRead{Status: forecast.ProgressInsufficient, Sessions: 2}.In("en", false), []string{"2 of 6 sessions"}},
	}
	for _, c := range cases {
		for _, want := range c.contains {
			if !strings.Contains(c.got, want) {
				t.Errorf("%s: %q does not contain %q", c.name, c.got, want)
			}
		}
		if strings.ContainsAny(c.got, "!") || strings.Contains(c.got, "%!") {
			t.Errorf("%s: %q", c.name, c.got)
		}
	}
	if got := (tstat.LiftRead{Status: "peaking"}).In("en", false); got != "" {
		t.Errorf("unknown status read %q", got)
	}
}

func TestWeightRead(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		read     tstat.WeightRead
		variant  string
		imperial bool
		contains []string
	}{
		{"too few weigh-ins", tstat.WeightRead{Readings: 3}, "needs_data", false, []string{"3 of 5 days"}},
		{"enough weigh-ins, all in the last few days", tstat.WeightRead{Readings: 5, SpanDays: 4}, "needs_span", false, []string{"cover 4 of 7 days"}},
		{"under a hundred grams a week is steady", tstat.WeightRead{HasRate: true, RateKgPerWeek: -0.09, TrendKg: 80.04}, "steady", false, []string{"steady at about 80.0 kg"}},
		{"falling", tstat.WeightRead{HasRate: true, RateKgPerWeek: -0.354, TrendKg: 80}, "falling", false, []string{"80.0 kg", "falling about 0.35 kg a week"}},
		{"falling, in pounds", tstat.WeightRead{HasRate: true, RateKgPerWeek: -0.354, TrendKg: 80}, "falling", true, []string{"176.4 lb", "falling about 0.8 lb a week"}},
		{"exactly one percent a week is not yet fast", tstat.WeightRead{HasRate: true, RateKgPerWeek: -0.8, TrendKg: 80}, "falling", false, nil},
		{"over one percent a week says so", tstat.WeightRead{HasRate: true, RateKgPerWeek: -0.9, TrendKg: 80}, "falling_fast", false, []string{"more than 1% of body weight a week"}},
		{"rising", tstat.WeightRead{HasRate: true, RateKgPerWeek: 0.2, TrendKg: 70}, "rising", false, []string{"rising about 0.20 kg a week"}},
	}
	for _, c := range cases {
		if got := c.read.Variant(); got != c.variant {
			t.Errorf("%s: variant = %q, want %q", c.name, got, c.variant)
		}
		got := c.read.In("en", c.imperial)
		for _, want := range c.contains {
			if !strings.Contains(got, want) {
				t.Errorf("%s: %q does not contain %q", c.name, got, want)
			}
		}
		if strings.Contains(got, "%!") {
			t.Errorf("%s: %q", c.name, got)
		}
	}
}

// Every sentence a read can pick exists in every language the app serves,
// and takes the arguments it is given.
func TestEveryReadIsWordedInEveryLanguage(t *testing.T) {
	t.Parallel()
	lifts := []tstat.LiftRead{
		{Status: forecast.ProgressInsufficient, Sessions: 2},
		{Status: forecast.ProgressInsufficient, Sessions: 6},
		{Status: forecast.ProgressProgressing, SlopePctPerWeek: 0.8, HasSlope: true, ExposuresSincePR: 2},
		{Status: forecast.ProgressProgressing, SlopePctPerWeek: 0.8, HasSlope: true, MarkKg: 100},
		{Status: forecast.ProgressHolding},
		{Status: forecast.ProgressPlateau},
		{Status: forecast.ProgressPlateau, ExposuresSincePR: 4, MarkKg: 100},
		{Status: forecast.ProgressSliding, SlopePctPerWeek: -0.6, HasSlope: true},
		{Status: forecast.ProgressSliding},
	}
	weights := []tstat.WeightRead{
		{Readings: 1},
		{Readings: 5, SpanDays: 4},
		{HasRate: true, TrendKg: 80},
		{HasRate: true, RateKgPerWeek: -0.3, TrendKg: 80},
		{HasRate: true, RateKgPerWeek: -1.2, TrendKg: 80},
		{HasRate: true, RateKgPerWeek: 0.3, TrendKg: 80},
	}
	for _, tag := range []string{"en", "es", "pt-PT", "pt-BR"} {
		// Within one language no two reads say the same thing. (Across the
		// two Portugueses some rightly do.)
		seen := map[string]bool{}
		var sentences []string
		for _, r := range lifts {
			sentences = append(sentences, r.In(tag, false))
		}
		for _, r := range weights {
			sentences = append(sentences, r.In(tag, true))
		}
		for _, s := range sentences {
			if s == "" || strings.HasPrefix(s, "trainingstats.") || strings.Contains(s, "%!") || strings.Contains(s, "%%") || strings.Contains(s, "!") {
				t.Errorf("%s: bad sentence %q", tag, s)
			}
			if seen[s] {
				t.Errorf("%s: %q is the same as another read's", tag, s)
			}
			seen[s] = true
		}
	}
}
