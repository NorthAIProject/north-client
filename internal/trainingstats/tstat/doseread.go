package tstat

import (
	"math"
	"sort"
	"strings"

	"github.com/NorthAIProject/north-client/internal/shared/i18n"
)

// The reads of the balance and plan blocks. Like the others they are chosen
// here by fixed rules and only worded by the catalogue. They state counts
// and ratios; none says what somebody ought to have done.

// listed is the most muscles a read names before it stops.
const listed = 3

// BalanceRead is what the sets-per-muscle read is chosen from. It reads the
// last finished week: the week still running is always short of a full
// week's plan.
type BalanceRead struct {
	// HasSets is false when no working set was logged in the weeks shown.
	HasSets bool
	// WeekSets is the working sets logged in the last finished week, mapped
	// to a muscle or not, and Week its row for every muscle.
	WeekSets int
	Week     []MuscleDose
	// Unmapped is the working sets, over the weeks shown, whose exercise has
	// no known muscles.
	Unmapped int
	// PlannedUnmapped is the plan exercises of the last finished week with
	// no known muscles, which the planned range leaves out.
	PlannedUnmapped int
}

// Variant names the main sentence: the last part of its catalogue key. Empty
// when the week's sets were all of unmapped exercises and there is no plan,
// which leaves only the note about them.
func (r BalanceRead) Variant() string {
	planned, inside := r.planned()
	mapped := 0.0
	for _, d := range r.Week {
		mapped += d.Sets
	}
	switch {
	case !r.HasSets:
		return "needs_data"
	case r.WeekSets == 0:
		return "rest"
	case planned > 0 && inside == planned:
		return "in_band_all"
	case planned > 0:
		return "in_band"
	case mapped > 0:
		return "no_plan"
	}
	return ""
}

// planned counts the muscles the plan asked something of in the week, and
// how many of them landed inside the band.
func (r BalanceRead) planned() (planned, inside int) {
	for _, d := range r.Week {
		switch d.Position() {
		case DoseInside:
			planned, inside = planned+1, inside+1
		case DoseBelow, DoseAbove:
			planned++
		}
	}
	return planned, inside
}

// In is the read in tag's language: the main sentence, then which muscles
// fell outside the band, then what could not be counted.
func (r BalanceRead) In(tag string) string {
	const prefix = "trainingstats.balance.read."
	var parts []string
	switch variant := r.Variant(); variant {
	case "":
	case "in_band_all":
		planned, _ := r.planned()
		parts = append(parts, i18n.TranslateF(tag, prefix+variant, planned))
	case "in_band":
		planned, inside := r.planned()
		parts = append(parts, i18n.TranslateF(tag, prefix+variant, inside, planned))
		if below := r.outside(tag, DoseBelow); below != "" {
			parts = append(parts, i18n.TranslateF(tag, prefix+"below", below))
		}
		if above := r.outside(tag, DoseAbove); above != "" {
			parts = append(parts, i18n.TranslateF(tag, prefix+"above", above))
		}
	case "no_plan":
		parts = append(parts, i18n.TranslateF(tag, prefix+variant, r.most(tag)))
	default:
		parts = append(parts, i18n.TranslateF(tag, prefix+variant))
	}
	if !r.HasSets {
		return strings.Join(parts, " ")
	}
	if r.Unmapped > 0 {
		parts = append(parts, i18n.TranslateF(tag, prefix+"unmapped."+plural(r.Unmapped), r.Unmapped))
	}
	if r.PlannedUnmapped > 0 {
		parts = append(parts, i18n.TranslateF(tag, prefix+"planned_unmapped."+plural(r.PlannedUnmapped), r.PlannedUnmapped))
	}
	return strings.Join(parts, " ")
}

// outside names the muscles at position, furthest from the plan first.
func (r BalanceRead) outside(tag, position string) string {
	var rows []MuscleDose
	for _, d := range r.Week {
		if d.Position() == position {
			rows = append(rows, d)
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		return math.Abs(rows[i].Sets-rows[i].Planned) > math.Abs(rows[j].Sets-rows[j].Planned)
	})
	names := make([]string, 0, listed)
	for _, d := range rows[:min(len(rows), listed)] {
		names = append(names, MuscleLabel(tag, d.Muscle))
	}
	return strings.Join(names, ", ")
}

// most names the muscles with the most sets, each with its count.
func (r BalanceRead) most(tag string) string {
	rows := make([]MuscleDose, 0, len(r.Week))
	for _, d := range r.Week {
		if d.Sets > 0 {
			rows = append(rows, d)
		}
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].Sets > rows[j].Sets })
	names := make([]string, 0, listed)
	for _, d := range rows[:min(len(rows), listed)] {
		names = append(names, MuscleLabel(tag, d.Muscle)+" ("+setCount(tag, d.Sets)+")")
	}
	return strings.Join(names, ", ")
}

// MuscleLabel is a muscle's name in tag's language.
func MuscleLabel(tag, muscle string) string {
	return i18n.Translate(tag, "exercises.muscle."+muscle)
}

// SideLabel is the name of one side of a pair in tag's language.
func SideLabel(tag, side string) string {
	return i18n.Translate(tag, "trainingstats.side."+side)
}

// setCount writes fractional sets: whole when they are, else to one place.
func setCount(tag string, sets float64) string {
	sets = round1(sets)
	if sets == math.Trunc(sets) {
		return i18n.FormatDecimal(tag, sets, 0)
	}
	return i18n.FormatDecimal(tag, sets, 1)
}

func plural(n int) string {
	if n == 1 {
		return "one"
	}
	return "many"
}

// Variant names the pair's sentence: the last part of its catalogue key.
func (p Pair) Variant() string {
	_, ratio := p.Ratio()
	_, planned := p.PlanRatio()
	switch {
	case p.A == 0 && p.B == 0:
		return "empty"
	case !ratio:
		return "uneven"
	case planned:
		return "ratio_plan"
	default:
		return "ratio"
	}
}

// In is the pair's read in tag's language: the two counts and their ratio,
// beside the ratio of the plan as written when there is one. It compares;
// it does not say which ratio is right.
func (p Pair) In(tag string) string {
	key := "trainingstats.pair.read." + p.Variant()
	a, b := SideLabel(tag, p.AKey), SideLabel(tag, p.BKey)
	ratio, _ := p.Ratio()
	planned, _ := p.PlanRatio()
	switch p.Variant() {
	case "empty":
		return i18n.TranslateF(tag, key)
	case "uneven":
		return i18n.TranslateF(tag, key, a, p.A, b, p.B)
	case "ratio_plan":
		return i18n.TranslateF(tag, key, a, p.A, b, p.B, i18n.FormatDecimal(tag, ratio, 2), i18n.FormatDecimal(tag, planned, 2))
	default:
		return i18n.TranslateF(tag, key, a, p.A, b, p.B, i18n.FormatDecimal(tag, ratio, 2))
	}
}

// LoadRead is what the weekly-load read is chosen from.
type LoadRead struct {
	Days  int
	Ready bool
	// Recent is false when the history is long enough but holds no recent
	// training to make a baseline of.
	Recent bool
	// Sets, Baseline and Position are the last finished week's.
	Sets     int
	Baseline float64
	Position string
}

// Read is what the load's read is chosen from.
func (l Load) Read() LoadRead {
	return LoadRead{Days: l.Days, Ready: l.Ready(), Recent: l.Recent(), Sets: l.Last.Sets, Baseline: l.Last.Baseline, Position: l.Position()}
}

// Variant names the sentence: the last part of its catalogue key.
func (r LoadRead) Variant() string {
	switch {
	case r.Days >= LoadMinDays && !r.Recent:
		return "needs_recent"
	case !r.Ready || r.Position == "":
		return "needs_data"
	}
	return r.Position
}

// In is the read in tag's language.
func (r LoadRead) In(tag string) string {
	key := "trainingstats.load.read." + r.Variant()
	switch r.Variant() {
	case "needs_data":
		return i18n.TranslateF(tag, key, min(r.Days, LoadMinDays), LoadMinDays)
	case "needs_recent":
		return i18n.TranslateF(tag, key)
	}
	return i18n.TranslateF(tag, key, r.Sets, int(math.Round(r.Baseline)))
}

// PlanRead is what the plan block's read is chosen from.
type PlanRead struct {
	HasPlan bool
	Adherence
}

// Variant names the sentence: the last part of its catalogue key.
func (r PlanRead) Variant() string {
	_, sets := r.SetsPct()
	switch {
	case !r.HasPlan:
		return "no_plan"
	case r.WeeksCounted == 0:
		return "needs_weeks"
	case sets:
		return "ready"
	default:
		return "ready_sessions"
	}
}

// In is the read in tag's language: weeks on target first, because a week is
// the unit a plan is followed in, then the sessions and sets behind them.
func (r PlanRead) In(tag string) string {
	key := "trainingstats.plan.read." + r.Variant()
	sessions, _ := r.SessionsPct()
	sets, _ := r.SetsPct()
	switch r.Variant() {
	case "ready":
		return i18n.TranslateF(tag, key, r.WeeksOnTarget, r.WeeksCounted, r.Done, r.Planned, sessions, sets)
	case "ready_sessions":
		return i18n.TranslateF(tag, key, r.WeeksOnTarget, r.WeeksCounted, r.Done, r.Planned, sessions)
	default:
		return i18n.TranslateF(tag, key)
	}
}
