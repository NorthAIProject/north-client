package tstat

import (
	"math"
	"sort"
	"time"

	"github.com/NorthAIProject/north-client/internal/horizon/forecast"
	"github.com/NorthAIProject/north-client/internal/lifts/lift"
	"github.com/NorthAIProject/north-client/internal/shared/i18n"
)

// What changed in a month: each thing measured in the month and in the one
// before, and the few that moved by more than their own noise. A change is
// a fact with a direction. Nothing here says whether up is good.

// Families of change. Plain strings on the wire.
const (
	FamilyStrength  = "strength"
	FamilyDose      = "dose"
	FamilyAdherence = "adherence"
	FamilyBody      = "body"
)

// Noise floors: a change smaller than its family's is not reported.
const (
	// FloorE1RMPct is in percent of a lift's best estimated max. Under it a
	// difference is a good or a bad day.
	FloorE1RMPct = 2.5
	// FloorSetsPerWeek is in sets a week for one muscle, on average.
	FloorSetsPerWeek = 2.0
	// FloorAdherencePoints is in percentage points of planned sessions done.
	FloorAdherencePoints = 10.0
	// FloorTrendKg is in kilograms of trend weight: about what the trend
	// moves on water alone.
	FloorTrendKg = 0.3
)

// Rank limits.
const (
	// MinChangeDays is how much of a running month it takes to compare it.
	// Under a week, one session averages out to several weeks' worth of sets.
	MinChangeDays       = 7
	MaxChanges          = 5
	MaxChangesPerFamily = 2
)

// Directions. Plain strings on the wire.
const (
	DirectionUp   = "up"
	DirectionDown = "down"
)

// Units of a change's magnitude. Plain strings on the wire.
const (
	UnitPercent     = "percent"
	UnitSetsPerWeek = "sets_per_week"
	UnitPoints      = "points"
	UnitKg          = "kg"
)

// familyOrder breaks ties between families, and fixes their floors and
// units.
var families = map[string]struct {
	order int
	floor float64
	unit  string
}{
	FamilyStrength:  {0, FloorE1RMPct, UnitPercent},
	FamilyAdherence: {1, FloorAdherencePoints, UnitPoints},
	FamilyDose:      {2, FloorSetsPerWeek, UnitSetsPerWeek},
	FamilyBody:      {3, FloorTrendKg, UnitKg},
}

// Change is one thing measured in two periods.
type Change struct {
	Family string
	// Key says what within the family: a lift's key, a muscle, "sessions" or
	// "trend_weight". Name is the lift's name, for a lift.
	Key  string
	Name string
	// From and To are the value in the earlier period and the later:
	// kilograms of estimated max, sets a week, percent of sessions done, or
	// kilograms of trend weight.
	From float64
	To   float64
}

// Delta is the change in the unit its floor is in: percent of From for
// strength, the plain difference for the rest.
func (c Change) Delta() float64 {
	if c.Family == FamilyStrength {
		if c.From <= 0 {
			return 0
		}
		return 100 * (c.To - c.From) / c.From
	}
	return c.To - c.From
}

// Magnitude is the size of the change, never negative.
func (c Change) Magnitude() float64 { return math.Abs(c.Delta()) }

// Unit is what Magnitude is in.
func (c Change) Unit() string { return families[c.Family].unit }

// Direction is up or down.
func (c Change) Direction() string {
	if c.Delta() < 0 {
		return DirectionDown
	}
	return DirectionUp
}

// Score is the change in multiples of its family's noise floor, which is
// what lets a percent be ranked against a kilogram. Zero for an unknown
// family.
func (c Change) Score() float64 {
	f, ok := families[c.Family]
	if !ok {
		return 0
	}
	return c.Magnitude() / f.floor
}

// Rank picks the changes worth telling: those at or over their floor, the
// furthest past it first, at most MaxChangesPerFamily of a family and
// MaxChanges in all. Equal scores fall in family order (strength,
// adherence, dose, body), then by key, so the same month always lists the
// same things in the same order. It never pads: a quiet month gives none.
func Rank(changes []Change) []Change {
	kept := make([]Change, 0, len(changes))
	for _, c := range changes {
		if c.Score() >= 1 {
			kept = append(kept, c)
		}
	}
	sort.SliceStable(kept, func(i, j int) bool {
		a, b := kept[i], kept[j]
		if a.Score() != b.Score() {
			return a.Score() > b.Score()
		}
		if a.Family != b.Family {
			return families[a.Family].order < families[b.Family].order
		}
		return a.Key < b.Key
	})
	out := make([]Change, 0, MaxChanges)
	perFamily := map[string]int{}
	for _, c := range kept {
		if len(out) == MaxChanges {
			break
		}
		if perFamily[c.Family] == MaxChangesPerFamily {
			continue
		}
		perFamily[c.Family]++
		out = append(out, c)
	}
	return out
}

// Period is a stretch of days, [Since, Until), on local midnights.
type Period struct {
	Since time.Time
	Until time.Time
}

// Days is how many calendar days the period holds.
func (p Period) Days() int { return int(math.Round(p.Until.Sub(p.Since).Hours() / 24)) }

// Holds reports whether t falls in the period.
func (p Period) Holds(t time.Time) bool { return !t.Before(p.Since) && t.Before(p.Until) }

// MonthPeriods is the month starting on month (a first of the month, local
// midnight) and the stretch of the month before to compare it with.
//
// A month that is over is compared with the whole month before. The month
// still running at now is compared over the same number of days: its days so
// far, today included, against as many from the start of the month before,
// so a half month is never set against a full one. When the month before is
// shorter than the days so far (30 March against February) it is compared
// whole.
func MonthPeriods(month, now time.Time) (current, previous Period, running bool) {
	next := month.AddDate(0, 1, 0)
	before := month.AddDate(0, -1, 0)
	current, previous = Period{month, next}, Period{before, month}
	if now.Before(next) {
		running = true
		now = now.In(month.Location())
		tomorrow := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, month.Location())
		current.Until = tomorrow
		if until := before.AddDate(0, 0, current.Days()); until.Before(month) {
			previous.Until = until
		}
	}
	return current, previous, running
}

// BestIn is the highest of points inside the period. False when none is.
func BestIn(points []forecast.Point, p Period) (float64, bool) {
	best, ok := 0.0, false
	for _, pt := range points {
		if p.Holds(pt.At) && (!ok || pt.Value > best) {
			best, ok = pt.Value, true
		}
	}
	return best, ok
}

// LastIn is the latest of points (oldest first) inside the period. False
// when none is.
func LastIn(points []forecast.Point, p Period) (float64, bool) {
	for i := len(points) - 1; i >= 0; i-- {
		if p.Holds(points[i].At) {
			return points[i].Value, true
		}
	}
	return 0, false
}

// SetsPerWeek is each muscle's working sets in the period as a weekly
// average, counted as DoneByMuscle counts them, and how many working sets
// the period holds in all.
func SetsPerWeek(sets []lift.Set, weights lift.Weights, p Period) (perWeek map[string]float64, working int) {
	perWeek = map[string]float64{}
	weeks := float64(p.Days()) / 7
	if weeks <= 0 {
		return perWeek, 0
	}
	for _, s := range lift.Working(sets) {
		if !p.Holds(s.PerformedAt) {
			continue
		}
		working++
		for m, w := range weights[s.ExerciseSlug] {
			perWeek[m] += w / weeks
		}
	}
	return perWeek, working
}

// In is the change as a sentence in tag's language, with weights in the
// person's unit. Values are converted first and rounded after.
func (c Change) In(tag string, imperial bool) string {
	key := "trainingstats.change." + c.Family + "." + c.Direction()
	switch c.Family {
	case FamilyStrength:
		from, unit := Mass(c.From, imperial)
		to, _ := Mass(c.To, imperial)
		return i18n.TranslateF(tag, key, c.Name, i18n.FormatDecimal(tag, c.Magnitude(), 1),
			i18n.FormatDecimal(tag, from, 1), i18n.FormatDecimal(tag, to, 1), unit)
	case FamilyDose:
		return i18n.TranslateF(tag, key, MuscleLabel(tag, c.Key), setCount(tag, c.From), setCount(tag, c.To))
	case FamilyAdherence:
		return i18n.TranslateF(tag, key, int(math.Round(c.From)), int(math.Round(c.To)))
	case FamilyBody:
		from, unit := Mass(c.From, imperial)
		to, _ := Mass(c.To, imperial)
		by, _ := Mass(c.Magnitude(), imperial)
		return i18n.TranslateF(tag, key, i18n.FormatDecimal(tag, by, 1),
			i18n.FormatDecimal(tag, from, 1), i18n.FormatDecimal(tag, to, 1), unit)
	}
	return ""
}

// ChangesRead is what the block's read is chosen from.
type ChangesRead struct {
	// Comparable is false when nothing was measured in both periods.
	Comparable bool
	// Items is how many changes were kept.
	Items int
	// Running is true for the month still under way; Days and PreviousDays
	// are how many days of each month are compared.
	Running      bool
	Days         int
	PreviousDays int
}

// In is the read in tag's language: which stretches are compared, and, when
// nothing moved past its floor, that the month was much like the one
// before.
func (r ChangesRead) In(tag string) string {
	const prefix = "trainingstats.changes.read."
	if !r.Comparable {
		return i18n.TranslateF(tag, prefix+"needs_data")
	}
	period := i18n.TranslateF(tag, prefix+"full")
	if r.Running {
		period = i18n.TranslateF(tag, prefix+"running", r.Days, r.PreviousDays)
	}
	if r.Items == 0 {
		return period + " " + i18n.TranslateF(tag, prefix+"quiet")
	}
	return period
}
