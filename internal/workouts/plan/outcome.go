package plan

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/google/uuid"
)

// What became of a session that left its day.
const (
	Moved   = "moved"
	Skipped = "skipped"
)

// Why a session could not be moved, skipped or put back. A person reads these
// in their own language (see workouts.refusal), so each is its own error.
var (
	ErrNotADay       = errors.New("that is not a day of the week")
	ErrNoSession     = errors.New("that day has no session")
	ErrTrained       = errors.New("that session is already trained")
	ErrDayPassed     = errors.New("that day has already passed")
	ErrDayTaken      = errors.New("that day already has a session")
	ErrNothingToUndo = errors.New("nothing was moved or skipped on that day")
	ErrChangedSince  = errors.New("the session has changed since; undo the later change first")
)

// Outcome records a session that left its weekday this week: moved to another
// day, or skipped. A session that was simply not trained has no outcome; its
// slot stays on its day, which is what makes it missed.
type Outcome struct {
	Slot
	Kind string `json:"outcome"`
	// To is the weekday a moved session went to.
	To string `json:"to,omitempty"`
}

// Week is one week of training: the sessions it trains, and a record of the
// ones that left their day. Left is in the order things were decided, and may
// name a weekday that has since been given another session.
type Week struct {
	Slots []Slot
	Left  []Outcome
}

// sameSession reports whether two slots train the same session of a plan, on
// whatever day.
func sameSession(a, b Slot) bool {
	return a.IntakeID == b.IntakeID && a.DayIndex == b.DayIndex
}

// Move puts the session on from onto to, leaving every other day as it is.
// today is today's position in the week; nothing moves into the past, onto a
// day with a session, or onto a day already trained.
//
// A session moved again before its new day has come was only re-planned, so
// the record still reads from where it began. One that was missed again keeps
// both steps.
func (w Week) Move(from, to string, today int, done []string) (Week, error) {
	slot, err := w.open(from, done)
	if err != nil {
		return Week{}, err
	}
	target, ok := CanonicalWeekday(to)
	if !ok {
		return Week{}, ErrNotADay
	}
	if target == slot.Weekday {
		return Week{}, ErrDayTaken
	}
	if WeekPosition(target) < today {
		return Week{}, ErrDayPassed
	}
	if _, taken := SlotOn(w.Slots, target); taken || weekdaySet(done)[target] {
		return Week{}, ErrDayTaken
	}

	out := Week{Slots: w.without(slot), Left: slices.Clone(w.Left)}
	moved := slot
	moved.Weekday = target
	out.Slots = sortedSlots(append(out.Slots, moved))

	if i := w.arrival(slot); i >= 0 && WeekPosition(slot.Weekday) >= today {
		if out.Left[i].Weekday == target {
			out.Left = slices.Delete(out.Left, i, i+1)
		} else {
			out.Left[i].To = target
		}
		return out, nil
	}
	out.Left = append(out.Left, Outcome{Slot: slot, Kind: Moved, To: target})
	return out, nil
}

// Skip lets the session on weekday go: it is not trained this week, and the
// rotation does not bring it back next week as it would a missed one.
func (w Week) Skip(weekday string, done []string) (Week, error) {
	slot, err := w.open(weekday, done)
	if err != nil {
		return Week{}, err
	}
	return Week{
		Slots: w.without(slot),
		Left:  append(slices.Clone(w.Left), Outcome{Slot: slot, Kind: Skipped}),
	}, nil
}

// Undo puts the session that left weekday back on it.
func (w Week) Undo(weekday string, done []string) (Week, error) {
	wd, ok := CanonicalWeekday(weekday)
	if !ok {
		return Week{}, ErrNotADay
	}
	at := -1
	for i, o := range w.Left {
		if o.Weekday == wd {
			at = i
		}
	}
	if at < 0 {
		return Week{}, ErrNothingToUndo
	}
	if _, taken := SlotOn(w.Slots, wd); taken {
		return Week{}, ErrDayTaken
	}
	was := w.Left[at]
	slots := w.Slots
	if was.Kind == Moved {
		now, held := SlotOn(w.Slots, was.To)
		if !held || !sameSession(now, was.Slot) {
			return Week{}, ErrChangedSince
		}
		if weekdaySet(done)[was.To] {
			return Week{}, ErrTrained
		}
		slots = w.without(now)
	}
	return Week{
		Slots: sortedSlots(append(slices.Clone(slots), was.Slot)),
		Left:  slices.Delete(slices.Clone(w.Left), at, at+1),
	}, nil
}

// Gone are the outcomes worth showing: the latest for each weekday that has
// no session of its own now, Monday first.
func (w Week) Gone() []Outcome {
	latest := map[string]Outcome{}
	for _, o := range w.Left {
		if _, taken := SlotOn(w.Slots, o.Weekday); !taken {
			latest[o.Weekday] = o
		}
	}
	out := make([]Outcome, 0, len(latest))
	for _, o := range latest {
		out = append(out, o)
	}
	sort.Slice(out, func(i, j int) bool { return WeekPosition(out[i].Weekday) < WeekPosition(out[j].Weekday) })
	return out
}

// open is the session on weekday, when there is one still to train.
func (w Week) open(weekday string, done []string) (Slot, error) {
	wd, ok := CanonicalWeekday(weekday)
	if !ok {
		return Slot{}, ErrNotADay
	}
	slot, ok := SlotOn(w.Slots, wd)
	if !ok {
		return Slot{}, ErrNoSession
	}
	if weekdaySet(done)[wd] {
		return Slot{}, ErrTrained
	}
	return slot, nil
}

func (w Week) without(slot Slot) []Slot {
	return slices.DeleteFunc(slices.Clone(w.Slots), func(s Slot) bool { return s.Weekday == slot.Weekday })
}

// arrival is the index of the move that put slot on its weekday, or -1.
func (w Week) arrival(slot Slot) int {
	for i := len(w.Left) - 1; i >= 0; i-- {
		if o := w.Left[i]; o.Kind == Moved && o.To == slot.Weekday && sameSession(o.Slot, slot) {
			return i
		}
	}
	return -1
}

// origin is the position of the day slot was first planned for. The rotation
// reads the week in that order: Monday's session trained on Saturday is still
// the first of the week, and what follows it is Tuesday's.
func (w Week) origin(slot Slot) int {
	for range 7 {
		i := w.arrival(slot)
		if i < 0 {
			break
		}
		slot = w.Left[i].Slot
	}
	return WeekPosition(slot.Weekday)
}

// inPlanOrder are the week's slots in the order they were planned.
func (w Week) inPlanOrder() []Slot {
	out := sortedSlots(w.Slots)
	sort.SliceStable(out, func(i, j int) bool { return w.origin(out[i]) < w.origin(out[j]) })
	return out
}

// skips are the plan days of intake skipped after position after: the
// sessions the rotation must step over when it reaches them. An earlier skip
// has already been passed.
func (w Week) skips(intake uuid.UUID, after int) []int {
	var out []int
	for _, o := range w.Left {
		if o.Kind == Skipped && o.IntakeID == intake && w.origin(o.Slot) > after {
			out = append(out, o.DayIndex)
		}
	}
	return out
}

// stepOver advances cursor past sessions that were skipped, spending each
// skip once.
func stepOver(order []int, cursor int, skips []int) (int, []int) {
	for len(order) > 0 {
		i := slices.Index(skips, order[mod(cursor, len(order))])
		if i < 0 {
			break
		}
		skips = slices.Delete(slices.Clone(skips), i, i+1)
		cursor++
	}
	return cursor, skips
}

// Labels are the names to show p's days by. A trailing A or B is dropped when
// every day sharing the name trains the same exercises for the same sets and
// reps: "Upper A" and "Upper B" that are one session twice are both "Upper".
// A letter that tells two sessions apart stays.
func Labels(p Plan) []string {
	groups := map[string][]int{}
	for i, d := range p.Days {
		if base, ok := lettered(d.Focus); ok {
			key := strings.ToLower(base)
			groups[key] = append(groups[key], i)
		}
	}
	out := make([]string, len(p.Days))
	for i, d := range p.Days {
		out[i] = d.Focus
	}
	for _, days := range groups {
		if len(days) < 2 {
			continue
		}
		twins := true
		for _, i := range days[1:] {
			twins = twins && sameWork(p.Days[days[0]], p.Days[i])
		}
		if !twins {
			continue
		}
		for _, i := range days {
			out[i], _ = lettered(p.Days[i].Focus)
		}
	}
	return out
}

// lettered splits "Upper A" into "Upper"; ok is false for a name that does
// not end in a lone letter A to D.
func lettered(focus string) (string, bool) {
	focus = strings.TrimSpace(focus)
	cut := strings.LastIndexByte(focus, ' ')
	if cut <= 0 || len(focus)-cut != 2 || !strings.Contains("ABCD", strings.ToUpper(focus[cut+1:])) {
		return "", false
	}
	return strings.TrimSpace(focus[:cut]), true
}

func sameWork(a, b PlanDay) bool {
	return slices.EqualFunc(a.Exercises, b.Exercises, func(x, y Exercise) bool {
		return strings.EqualFold(strings.TrimSpace(x.Name), strings.TrimSpace(y.Name)) &&
			x.Sets == y.Sets && strings.TrimSpace(x.Reps) == strings.TrimSpace(y.Reps)
	})
}

// SetsReps is the prescription every exercise of p shares, "4 × 8", or empty
// when they differ or one does not say, as an imported plan may not.
func SetsReps(p Plan) string {
	var out string
	for _, d := range p.Days {
		for _, e := range d.Exercises {
			reps := strings.TrimSpace(e.Reps)
			one := fmt.Sprintf("%d × %s", e.Sets, reps)
			if e.Sets <= 0 || reps == "" || (out != "" && one != out) {
				return ""
			}
			out = one
		}
	}
	return out
}
