package tstat

// Which way an exercise moves and which half of the body it trains, read
// from its prime mover: the first primary muscle listed. One muscle decides,
// so a set is counted once, on one side or on neither.
//
// The split, for every key of plan.MuscleGroups:
//
//	push:  chest, delts, triceps, quads, calves
//	pull:  lats, rhomboids, traps, biceps, forearms, hamstrings, glutes, erectors
//	none:  abs, serratus, neck, adductors
//
//	upper: chest, delts, triceps, lats, rhomboids, traps, biceps, forearms,
//	       serratus, neck
//	lower: quads, hamstrings, glutes, calves, adductors, erectors
//	none:  abs
//
// Erectors are pull and lower: the exercises they lead are hip hinges
// (deadlifts, good mornings, back extensions), which pull and are trained
// with the legs. Abs are on neither side of either split: the trunk is
// between the halves and neither pushes nor pulls. Serratus and neck move
// with the upper body but in neither direction.
const (
	PatternPush = "push"
	PatternPull = "pull"
	RegionUpper = "upper"
	RegionLower = "lower"
)

// Pair keys.
const (
	PairPushPull   = "push_pull"
	PairUpperLower = "upper_lower"
)

// sides is where each muscle falls in the two splits; "" is neither.
var sides = map[string]struct{ pattern, region string }{
	"chest":      {PatternPush, RegionUpper},
	"delts":      {PatternPush, RegionUpper},
	"triceps":    {PatternPush, RegionUpper},
	"quads":      {PatternPush, RegionLower},
	"calves":     {PatternPush, RegionLower},
	"lats":       {PatternPull, RegionUpper},
	"rhomboids":  {PatternPull, RegionUpper},
	"traps":      {PatternPull, RegionUpper},
	"biceps":     {PatternPull, RegionUpper},
	"forearms":   {PatternPull, RegionUpper},
	"hamstrings": {PatternPull, RegionLower},
	"glutes":     {PatternPull, RegionLower},
	"erectors":   {PatternPull, RegionLower},
	"abs":        {"", ""},
	"serratus":   {"", RegionUpper},
	"neck":       {"", RegionUpper},
	"adductors":  {"", RegionLower},
}

// PatternOf is push or pull for an exercise with these primary muscles, or
// "" when its prime mover is neither, or unknown.
func PatternOf(primary []string) string {
	if len(primary) == 0 {
		return ""
	}
	return sides[primary[0]].pattern
}

// RegionOf is upper or lower for an exercise with these primary muscles, or
// "" when its prime mover is the trunk, or unknown.
func RegionOf(primary []string) string {
	if len(primary) == 0 {
		return ""
	}
	return sides[primary[0]].region
}

// Pair is two sides of one split: how many sets went to each, and how many
// the plan asked of each over the same weeks.
type Pair struct {
	// Key is PairPushPull or PairUpperLower; AKey and BKey name its sides.
	Key        string
	AKey, BKey string
	// A and B are working sets done.
	A, B int
	// PlanA and PlanB are sets planned; both zero without a plan.
	PlanA, PlanB int
}

// Tally counts sets into the two pairs.
type Tally struct {
	push, pull, upper, lower             int
	planPush, planPull, planUp, planDown int
}

// Done adds n working sets of an exercise with these primary muscles.
func (t *Tally) Done(primary []string, n int) {
	switch PatternOf(primary) {
	case PatternPush:
		t.push += n
	case PatternPull:
		t.pull += n
	}
	switch RegionOf(primary) {
	case RegionUpper:
		t.upper += n
	case RegionLower:
		t.lower += n
	}
}

// Planned adds n planned sets of an exercise with these primary muscles.
func (t *Tally) Planned(primary []string, n int) {
	switch PatternOf(primary) {
	case PatternPush:
		t.planPush += n
	case PatternPull:
		t.planPull += n
	}
	switch RegionOf(primary) {
	case RegionUpper:
		t.planUp += n
	case RegionLower:
		t.planDown += n
	}
}

// Pairs is the two pairs, push and pull first.
func (t Tally) Pairs() []Pair {
	return []Pair{
		{Key: PairPushPull, AKey: PatternPush, BKey: PatternPull, A: t.push, B: t.pull, PlanA: t.planPush, PlanB: t.planPull},
		{Key: PairUpperLower, AKey: RegionUpper, BKey: RegionLower, A: t.upper, B: t.lower, PlanA: t.planUp, PlanB: t.planDown},
	}
}

// Ratio is sets on side A for each set on side B. False when either side
// has none: there is no ratio to state.
func (p Pair) Ratio() (float64, bool) {
	if p.A <= 0 || p.B <= 0 {
		return 0, false
	}
	return float64(p.A) / float64(p.B), true
}

// PlanRatio is Ratio of what the plan asked for.
func (p Pair) PlanRatio() (float64, bool) {
	if p.PlanA <= 0 || p.PlanB <= 0 {
		return 0, false
	}
	return float64(p.PlanA) / float64(p.PlanB), true
}
