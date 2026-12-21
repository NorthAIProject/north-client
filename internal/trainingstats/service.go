// Package trainingstats is the history side of training: each lift's
// estimated max over time with its records marked, the heaviest set at each
// rep count, body weight with the trend under its noise, where the sets
// went against where the plan sent them, and the plan against what was done.
//
// It owns no tables and decides nothing twice. Sets come from the lifts
// slice, weights from the three places a weight can land (read by the same
// rules Horizon reads them by), and a lift's state is Horizon's own
// classifier, so a lift reads the same here as on the forecast. Horizon
// shows where a number is heading; this shows where it has been. The
// arithmetic and the wording of each chart's one-line read live in tstat.
package trainingstats

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/NorthAIProject/north-client/internal/activity/activity"
	"github.com/NorthAIProject/north-client/internal/exercises/exercise"
	"github.com/NorthAIProject/north-client/internal/horizon"
	"github.com/NorthAIProject/north-client/internal/horizon/forecast"
	"github.com/NorthAIProject/north-client/internal/lifts/lift"
	"github.com/NorthAIProject/north-client/internal/preferences/preference"
	"github.com/NorthAIProject/north-client/internal/progresschecks/progresscheck"
	apperr "github.com/NorthAIProject/north-client/internal/shared/errors"
	"github.com/NorthAIProject/north-client/internal/shared/timerange"
	"github.com/NorthAIProject/north-client/internal/trainingstats/tstat"
	"github.com/NorthAIProject/north-client/internal/users"
	"github.com/NorthAIProject/north-client/internal/workouts"
)

// Sources are the slices the stats read, in the shapes Horizon reads them
// in. Lifts is required. A nil anything else leaves its part empty rather
// than failing the page.
type Sources struct {
	// Lifts is a year of sets and the moment they were read at.
	Lifts interface {
		History(ctx context.Context, user users.User) ([]lift.Set, lift.Weights, time.Time, error)
	}
	// Plans is the plan as it stood in past weeks, read without recording
	// anything. Nil reads as nobody having a plan.
	Plans interface {
		PlannedWeeks(ctx context.Context, user users.User, since, until, now time.Time) ([]workouts.PlannedWeek, bool, error)
		RecordedSchedule(ctx context.Context, user users.User, rg timerange.Range) (activity.Schedule, bool, error)
		PlanVersions(ctx context.Context, userID uuid.UUID) ([]workouts.PlanVersion, error)
		RecordedWeeks(ctx context.Context, userID uuid.UUID, since, until time.Time) ([]workouts.StoredWeek, error)
	}
	// Sessions are the activity sessions that finish plan days.
	Sessions interface {
		ListBetween(ctx context.Context, userID uuid.UUID, rg timerange.Range) ([]activity.Session, error)
	}
	// Names gives the catalogue slug a typed exercise name means, and
	// Catalog an exercise's muscles, prime mover first. They fill in what a
	// plan does not say about its own exercises.
	Names interface {
		MatchExercises(ctx context.Context, names []string) (map[string]string, error)
	}
	Catalog interface {
		Resolve(ctx context.Context, slugs []string) (map[string]exercise.Exercise, error)
	}
	// Measurements, Readings and Checks are where a weight can land: typed
	// in, synced from a phone or a scale (whichever make), or entered with a
	// progress check. Checks also carry the girths.
	Measurements horizon.Measurements
	Readings     horizon.Readings
	Checks       horizon.Checks
	// Preferences says which units sentences are written in.
	Preferences horizon.Targets
	// Records reads a lift's rep records.
	Records interface {
		LiftIdentity(ctx context.Context, userID uuid.UUID, key string) (slug, name string, err error)
		RepRecords(ctx context.Context, userID uuid.UUID, key string) ([]tstat.RepRecord, error)
	}
}

type Service struct {
	src Sources
	now func() time.Time
}

func NewService(src Sources) *Service { return &Service{src: src, now: time.Now} }

const (
	// MaxLifts is how many lifts the strength block shows: the ones trained
	// on the most days, the order Horizon picks its own by. Two more than
	// Horizon forecasts, because a history is worth showing for a lift
	// trained too rarely to forecast.
	MaxLifts = 8
	// DefaultRange is the window when none is asked for. A lift is trained
	// once or twice a week, so anything shorter than a quarter is a handful
	// of points.
	DefaultRange = timerange.KeyQuarter
	// trendLead is how far before the longest window weights are read from.
	// Weights are always read from the same day, the start of the year
	// window less this, whatever range is asked for: the trend moves per
	// reading, so one seeded at the start of each range would be a different
	// line in each. The lead lets it settle before anything is drawn.
	trendLead = 90 * forecast.Day
	// typedWeighInsRead is how many typed-in measurements are asked for: the
	// most the biometrics slice hands over at once.
	typedWeighInsRead = 100
	// NeedWeighInSpan is the need for weigh-ins over a longer stretch: there
	// are enough of them, all in the last few days.
	NeedWeighInSpan = "weigh_in_span"
)

// Window resolves a range key as of now. Only week, month, quarter and year
// mean anything for a trend; anything else, or nothing, is DefaultRange.
func Window(key string, loc *time.Location, now time.Time) timerange.Range {
	switch key {
	case timerange.KeyWeek, timerange.KeyMonth, timerange.KeyQuarter, timerange.KeyYear:
	default:
		key = DefaultRange
	}
	return timerange.ParseAt(key, loc, now)
}

// State of a block. Plain strings on the wire.
const (
	StateReady     = "ready"
	StateNeedsData = "needs_data"
)

// Strength is the strength block: the most-trained lifts over a window.
type Strength struct {
	Range    timerange.Range
	Imperial bool
	Lifts    []Lift
	// Revisions are the days the plan changed inside the window, oldest
	// first: what a chart marks so a change in a lift can be set beside a
	// change of plan.
	Revisions []tstat.Revision
}

// Lift is one lift's history over the window and what state it is in.
type Lift struct {
	Key  string
	Slug string
	Name string
	// Status is forecast.Progress's state, read as of now whatever the
	// window. Horizon classifies by the same function, but shows a state
	// only for a lift it can also forecast (six sessions over four weeks,
	// the last within three); here the classifier's own answer is shown.
	Status string
	// Sessions is how many the last six weeks hold.
	Sessions int
	// Needs says what is missing when Status is insufficient.
	Needs []forecast.Need
	// SlopePctPerWeek is the eight-week trend Status was read from.
	SlopePctPerWeek float64
	HasSlope        bool
	// ExposuresSincePR and MarkKg are read over the whole year, not the
	// window.
	ExposuresSincePR int
	MarkKg           float64
	// Points are the training days inside the window.
	Points []tstat.Point
}

// Ready reports whether the lift is trained often enough lately to read.
func (l Lift) Ready() bool { return l.Status != forecast.ProgressInsufficient }

// Read is what the lift's one-line read is chosen from.
func (l Lift) Read() tstat.LiftRead {
	return tstat.LiftRead{
		Status: l.Status, Sessions: l.Sessions,
		SlopePctPerWeek: l.SlopePctPerWeek, HasSlope: l.HasSlope,
		ExposuresSincePR: l.ExposuresSincePR, MarkKg: l.MarkKg,
	}
}

// Strength is the person's most-trained lifts over the window named by
// rangeKey.
func (s *Service) Strength(ctx context.Context, user users.User, rangeKey string) (Strength, error) {
	sets, _, now, err := s.src.Lifts.History(ctx, user)
	if err != nil {
		return Strength{}, err
	}
	imperial, err := s.imperial(ctx, user)
	if err != nil {
		return Strength{}, err
	}
	out := Strength{Range: Window(rangeKey, user.Location(), now), Imperial: imperial}

	histories := forecast.LiftHistories(sets)
	if len(histories) > MaxLifts {
		histories = histories[:MaxLifts]
	}
	records := lift.Records(sets)
	for _, h := range histories {
		out.Lifts = append(out.Lifts, liftOf(h, records, out.Range.Since, now))
	}
	out.Revisions, err = s.revisions(ctx, user, nil, out.Range.Since, now)
	if err != nil {
		return Strength{}, err
	}
	return out, nil
}

// liftOf reads one lift. The state, the slope and what is missing all come
// from the same evidence, so they cannot disagree.
func liftOf(h forecast.LiftHistory, records []lift.Record, since, now time.Time) Lift {
	whole := tstat.Series(h, records, time.Time{})
	sessions, _, _ := forecast.ProgressEvidence(h.Points, now)
	l := Lift{
		Key: h.Key, Slug: h.Slug, Name: h.Name,
		Status:           forecast.Progress(h.Points, now),
		Sessions:         sessions,
		ExposuresSincePR: tstat.ExposuresSincePR(whole),
		Points:           tstat.Series(h, records, since),
	}
	l.MarkKg, _ = tstat.MarkToBeat(whole)
	if l.Ready() {
		l.SlopePctPerWeek, l.HasSlope = tstat.Slope(h, now)
		return l
	}
	if sessions < forecast.ProgressMinSessions {
		l.Needs = []forecast.Need{{Code: forecast.NeedLiftSessions, Subject: h.Name, Have: sessions, Want: forecast.ProgressMinSessions}}
	} else {
		// Enough sessions in six weeks, none of them in the last four.
		l.Needs = []forecast.Need{{Code: forecast.NeedLiftRecent, Subject: h.Name, Have: 0, Want: 1}}
	}
	return l
}

// RepRecordTable is one lift's heaviest set at each rep count.
type RepRecordTable struct {
	Imperial bool
	Key      string
	Name     string
	Rows     []tstat.RepRecord
}

// RepRecords is the heaviest working set at each rep count from 1 to 12 for
// the lift with this key, over everything the person has logged.
// ErrNotFound for a lift they have never logged. A lift only ever done
// unloaded, or only past twelve reps, is found and has no rows.
func (s *Service) RepRecords(ctx context.Context, user users.User, key string) (RepRecordTable, error) {
	if s.src.Records == nil {
		return RepRecordTable{}, apperr.ErrNotFound
	}
	_, name, err := s.src.Records.LiftIdentity(ctx, user.ID, key)
	if err != nil {
		return RepRecordTable{}, err
	}
	rows, err := s.src.Records.RepRecords(ctx, user.ID, key)
	if err != nil {
		return RepRecordTable{}, err
	}
	imperial, err := s.imperial(ctx, user)
	if err != nil {
		return RepRecordTable{}, err
	}
	return RepRecordTable{Imperial: imperial, Key: key, Name: name, Rows: rows}, nil
}

// Body is the body block: weight with its trend, and the girths.
type Body struct {
	Range    timerange.Range
	Imperial bool
	Weight   Weight
	Girths   []tstat.Girth
}

// Weight is body weight over the window.
type Weight struct {
	// Raw is one point per day weighed (forecast.DailyMeans); Trend is the
	// trend at each of those days. Both are cut to the window.
	Raw   []forecast.Point
	Trend []forecast.Point
	// Readings is the days weighed in the last two weeks, and SpanDays how
	// many days the rate would be read across.
	Readings int
	SpanDays int
	// RateKgPerWeek is how fast the trend is moving now; HasRate is false
	// with too few recent weigh-ins to say.
	RateKgPerWeek float64
	HasRate       bool
	// TrendKg is the newest trend value, zero when there is none.
	TrendKg float64
}

// Ready reports whether there are enough recent weigh-ins to read a rate.
func (w Weight) Ready() bool { return w.HasRate }

// Needs is what is missing when the weight is not ready.
func (w Weight) Needs() []forecast.Need {
	switch {
	case w.Ready():
		return nil
	case w.Readings >= tstat.RateMinReadings:
		// Enough days weighed, but all inside the last few.
		return []forecast.Need{{Code: NeedWeighInSpan, Have: w.SpanDays, Want: tstat.RateMinSpanDays}}
	default:
		return []forecast.Need{{Code: forecast.NeedWeighIns, Have: w.Readings, Want: tstat.RateMinReadings}}
	}
}

// Read is what the weight's one-line read is chosen from.
func (w Weight) Read() tstat.WeightRead {
	return tstat.WeightRead{Readings: w.Readings, SpanDays: w.SpanDays, RateKgPerWeek: w.RateKgPerWeek, HasRate: w.HasRate, TrendKg: w.TrendKg}
}

// Body is the person's weight and girths over the window named by rangeKey.
func (s *Service) Body(ctx context.Context, user users.User, rangeKey string) (Body, error) {
	now := s.now().In(user.Location())
	imperial, err := s.imperial(ctx, user)
	if err != nil {
		return Body{}, err
	}
	out := Body{Range: Window(rangeKey, user.Location(), now), Imperial: imperial}

	from := Window(timerange.KeyYear, user.Location(), now).Since.Add(-trendLead)
	weighIns, checks, err := s.gather(ctx, user, from, now)
	if err != nil {
		return Body{}, err
	}
	out.Weight = weightOf(weighIns, out.Range.Since, now)
	out.Girths = tstat.Girths(checks, out.Range.Since)
	return out, nil
}

// weightOf reads the weight block from every weigh-in gathered. The trend
// and the rate are computed on all of them, then cut to the window.
func weightOf(weighIns []forecast.Point, since, now time.Time) Weight {
	var daily []forecast.Point
	for _, p := range forecast.DailyMeans(weighIns) {
		if !p.At.After(now) {
			daily = append(daily, p)
		}
	}
	trend := tstat.Trend(daily)
	w := Weight{
		Raw:      tstat.Since(daily, since),
		Trend:    tstat.Since(trend, since),
		Readings: tstat.RecentReadings(trend, now),
		SpanDays: tstat.RateSpanDays(trend, now),
	}
	w.RateKgPerWeek, w.HasRate = tstat.RatePerWeek(trend, now)
	if len(trend) > 0 {
		w.TrendKg = trend[len(trend)-1].Value
	}
	return w
}

// gather reads every weight given between since and now, and every progress
// check's measurements. The weights come from the same three places, by the
// same rules, as Horizon's: the functions are Horizon's own.
func (s *Service) gather(ctx context.Context, user users.User, since, now time.Time) ([]forecast.Point, []tstat.Measured, error) {
	var weighIns []forecast.Point
	var measured []tstat.Measured

	if s.src.Measurements != nil {
		rows, err := s.src.Measurements.History(ctx, user.ID, typedWeighInsRead)
		if err != nil {
			return nil, nil, err
		}
		weighIns = append(weighIns, horizon.TypedWeighIns(rows, user, since)...)
	}
	if s.src.Readings != nil {
		rows, err := s.src.Readings.Between(ctx, user.ID, horizon.MetricBodyMass, since, now)
		if err != nil {
			return nil, nil, err
		}
		weighIns = append(weighIns, horizon.SyncedWeighIns(rows, user)...)
	}
	if s.src.Checks != nil {
		checks, err := s.src.Checks.History(ctx, user)
		if err != nil {
			return nil, nil, err
		}
		for _, c := range checks {
			at, ok := checkedAt(c, user, now)
			if !ok {
				continue
			}
			measured = append(measured, tstat.Measured{At: at, Measurements: c.Measurements})
			if p, ok := horizon.CheckWeighIn(c, user); ok && !at.Before(since) {
				p.At = at
				weighIns = append(weighIns, p)
			}
		}
	}
	return weighIns, measured, nil
}

// checkedAt is the moment a check is dated to: Horizon's noon of its day,
// except that a check measured this morning is dated to now rather than to
// a noon that has not come yet, so it counts today. False for a check dated
// after today.
func checkedAt(c progresscheck.Check, user users.User, now time.Time) (time.Time, bool) {
	at := horizon.CheckTime(c, user)
	if !at.After(now) {
		return at, true
	}
	if timerange.StartOfDay(at).Equal(timerange.StartOfDay(now)) {
		return now, true
	}
	return time.Time{}, false
}

// imperial reports whether the person reads pounds. Metric when nothing
// says, or nobody has saved a preference.
func (s *Service) imperial(ctx context.Context, user users.User) (bool, error) {
	if s.src.Preferences == nil {
		return false, nil
	}
	prefs, err := s.src.Preferences.Get(ctx, user.ID)
	if apperr.Is(err, apperr.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return prefs.UnitsSystem == preference.UnitsImperial, nil
}
