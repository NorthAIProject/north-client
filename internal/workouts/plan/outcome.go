package plan

import (
	"errors"
	"fmt"
	"slices"
	"strings"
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
//
// Each session of the week has a Seq, its place in the order the week was
// laid in. It goes with the session wherever that is moved, so the rotation
// never has to guess the order from the weekdays.
type Week struct {
	Slots []Slot
	Left  []Outcome
}

// numbered is w with a Seq on every session. A week laid but not changed yet
// has none, and is numbered by its weekdays. So is one written by a version
// of the server that knew nothing of Left: whatever Left says then is about
// the week before that change, and is dropped.
func (w Week) numbered() Week {
	if !slices.ContainsFunc(w.Slots, func(s Slot) bool { return s.Seq == 0 }) {
		return w
	}
	slots := sortedSlots(w.Slots)
	for i := range slots {
		slots[i].Seq = i + 1
	}
	return Week{Slots: slots}
}

// entry is a session of the week, trained or not, or skipped.
type entry struct {
	Slot
	skipped bool
}

// inOrder are the week's sessions in the order they were laid, the skipped
// ones in their place. w must be numbered.
func (w Week) inOrder() []entry {
	out := make([]entry, 0, len(w.Slots)+len(w.Left))
	for _, s := range w.Slots {
		out = append(out, entry{Slot: s})
	}
	for _, o := range w.Left {
		if o.Kind == Skipped {
			out = append(out, entry{Slot: o.Slot, skipped: true})
		}
	}
	slices.SortStableFunc(out, func(a, b entry) int { return a.Seq - b.Seq })
	return out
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
	w = w.numbered()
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

	if WeekPosition(slot.Weekday) < today || arrival(out.Left, slot) < 0 {
		out.Left = append(out.Left, Outcome{Slot: slot, Kind: Moved, To: target})
	} else {
		out.Left = replanned(out.Left, slot, target)
	}
	return out, nil
}

// Skip lets the session on weekday go: it is not trained this week, and the
// rotation does not bring it back next week as it would a missed one.
func (w Week) Skip(weekday string, done []string) (Week, error) {
	w = w.numbered()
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
	w = w.numbered()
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
		if !held || now.Seq != was.Seq {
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

// Gone are the outcomes worth showing, Monday first: every skipped session,
// and, for a weekday with no session now, the latest one that moved away. A
// skipped session's weekday may train another one since.
func (w Week) Gone() []Outcome {
	w = w.numbered()
	var out []Outcome
	for i, o := range w.Left {
		if o.Kind == Moved {
			_, taken := SlotOn(w.Slots, o.Weekday)
			later := slices.ContainsFunc(w.Left[i+1:], func(l Outcome) bool { return l.Kind == Moved && l.Weekday == o.Weekday })
			if taken || later {
				continue
			}
		}
		out = append(out, o)
	}
	slices.SortStableFunc(out, func(a, b Outcome) int { return WeekPosition(a.Weekday) - WeekPosition(b.Weekday) })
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

// arrival is the index in left of the move that put slot on its weekday, or -1.
func arrival(left []Outcome, slot Slot) int {
	for i, o := range slices.Backward(left) {
		if o.Kind == Moved && o.Seq == slot.Seq && o.To == slot.Weekday {
			return i
		}
	}
	return -1
}

// replanned is left once the session that a move put on slot's weekday goes
// to another one before that day has come: the same move, to a new day. Back
// where it began there is no move to record. left is changed in place.
func replanned(left []Outcome, slot Slot, to string) []Outcome {
	i := arrival(left, slot)
	if i < 0 {
		return left
	}
	if left[i].Weekday == to {
		return slices.Delete(left, i, i+1)
	}
	left[i].To = to
	return left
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
