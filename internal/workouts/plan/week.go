package plan

import (
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/google/uuid"
)

// A week of training is chosen, not fixed. A plan is an ordered rotation of
// sessions; a week is a set of weekdays, each given the next session of that
// rotation. Training three days instead of the usual four takes the next three
// sessions, and the week after resumes with the one that was left over —
// nothing is skipped for good because a week was short.
//
// The plan's own weekdays are only its default week. A Slot is what binds a
// session to a day, and it names the plan it came from, so one week can mix
// sessions from several saved plans.

// Slot is one training day of one week: on Weekday, train the day at DayIndex
// of the plan whose versions share IntakeID. It names the plan rather than a
// plan version so that exercise edits made after the week was set show up in
// it.
type Slot struct {
	Weekday  string    `json:"weekday"`
	IntakeID uuid.UUID `json:"intake_id"`
	DayIndex int       `json:"day_index"`

	// Seq is the session's place in the order its week was laid, kept when it
	// is moved (see Week). Zero on a week nothing has changed yet, whose
	// order is its weekdays'.
	Seq int `json:"seq,omitempty"`
}

// spreads are the suggested weekdays for each number of training days: as
// evenly apart as a Monday–Sunday week allows, Sunday kept free until seven.
var spreads = map[int][]time.Weekday{
	1: {time.Wednesday},
	2: {time.Monday, time.Thursday},
	3: {time.Monday, time.Wednesday, time.Friday},
	4: {time.Monday, time.Tuesday, time.Thursday, time.Friday},
	5: {time.Monday, time.Tuesday, time.Wednesday, time.Friday, time.Saturday},
	6: {time.Monday, time.Tuesday, time.Wednesday, time.Thursday, time.Friday, time.Saturday},
	7: {time.Monday, time.Tuesday, time.Wednesday, time.Thursday, time.Friday, time.Saturday, time.Sunday},
}

// SpreadWeekdays suggests which weekdays to train n days a week on, Monday
// first. n outside 1–7 is no days.
func SpreadWeekdays(n int) []string {
	days := spreads[n]
	out := make([]string, 0, len(days))
	for _, d := range days {
		out = append(out, d.String())
	}
	return out
}

// SuggestWeekdays suggests n training days for a week already under way:
// the days in locked (trained already) count towards n, and the rest are
// spread over the days from today on. today is today's position, Monday 0, or
// -1 for a week not yet started, which gets SpreadWeekdays.
func SuggestWeekdays(n, today int, locked []string) []string {
	if today <= 0 && len(locked) == 0 {
		return SpreadWeekdays(n)
	}
	taken := weekdaySet(locked)
	out := make([]string, 0, n)
	for wd := range taken {
		out = append(out, wd)
	}
	var open []string
	for pos := max(today, 0); pos < 7; pos++ {
		wd := time.Weekday((pos + 1) % 7).String()
		if !taken[wd] {
			open = append(open, wd)
		}
	}
	need := n - len(out)
	switch {
	case need <= 0:
	case need >= len(open):
		out = append(out, open...)
	case need == 1:
		out = append(out, open[0])
	default:
		// Evenly apart, first and last open day included.
		for i := range need {
			out = append(out, open[i*(len(open)-1)/(need-1)])
		}
	}
	days, _ := NormalizeWeekdays(out)
	return days
}

// CanonicalWeekday is label as time.Weekday spells it ("monday" → "Monday"),
// or false when it names no weekday.
func CanonicalWeekday(label string) (string, bool) {
	wd, ok := parseWeekday(label)
	if !ok {
		return "", false
	}
	return wd.String(), true
}

// NormalizeWeekdays canonicalises labels and orders them Monday first. Unknown
// and repeated weekdays are errors: a week trains each day at most once.
func NormalizeWeekdays(labels []string) ([]string, error) {
	seen := make(map[string]bool, len(labels))
	out := make([]string, 0, len(labels))
	for _, label := range labels {
		wd, ok := CanonicalWeekday(label)
		if !ok {
			return nil, fmt.Errorf("%q is not a day of the week", label)
		}
		if seen[wd] {
			return nil, fmt.Errorf("%s is listed twice", wd)
		}
		seen[wd] = true
		out = append(out, wd)
	}
	sort.SliceStable(out, func(i, j int) bool { return WeekPosition(out[i]) < WeekPosition(out[j]) })
	return out, nil
}

// WeekPosition counts from Monday: Monday is 0, Sunday 6, anything else 7.
func WeekPosition(label string) int {
	wd, ok := parseWeekday(label)
	if !ok {
		return 7
	}
	return (int(wd) + 6) % 7
}

// DefaultWeekdays are the weekdays p is written for, Monday first. A plan
// whose labels are not one distinct weekday per day gets the suggested spread
// for its number of days instead, so it still has a week to follow.
func DefaultWeekdays(p Plan) []string {
	labels := make([]string, 0, len(p.Days))
	for _, d := range p.Days {
		labels = append(labels, d.Weekday)
	}
	if days, err := NormalizeWeekdays(labels); err == nil && len(days) > 0 {
		return days
	}
	return SpreadWeekdays(len(p.Days))
}

// RotationOrder is the order p's days are trained in: by the weekday each is
// written for, Monday first, so a plan as written is followed exactly as
// before. Days with no recognisable weekday keep their written order, last.
func RotationOrder(p Plan) []int {
	order := make([]int, len(p.Days))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool {
		return WeekPosition(p.Days[order[a]].Weekday) < WeekPosition(p.Days[order[b]].Weekday)
	})
	return order
}

// After is the rotation position that follows the day at dayIndex: where the
// plan resumes once that day is trained.
func After(p Plan, dayIndex int) int {
	return positionOf(p, dayIndex) + 1
}

// positionOf is where the day at dayIndex sits in the rotation, or 0 when p
// has no such day.
func positionOf(p Plan, dayIndex int) int {
	for pos, i := range RotationOrder(p) {
		if i == dayIndex {
			return pos
		}
	}
	return 0
}

// Fill gives each weekday the next session of p's rotation, starting at
// position start and wrapping, so six days of a four-day plan repeat its first
// two. weekdays must already be normalised.
func Fill(p Plan, intake uuid.UUID, weekdays []string, start int) []Slot {
	order := RotationOrder(p)
	if len(order) == 0 {
		return nil
	}
	slots := make([]Slot, 0, len(weekdays))
	for i, wd := range weekdays {
		slots = append(slots, Slot{Weekday: wd, IntakeID: intake, DayIndex: order[mod(start+i, len(order))]})
	}
	return slots
}

// DefaultWeek is p's usual week: its own weekdays, filled from position start.
func DefaultWeek(p Plan, intake uuid.UUID, start int) []Slot {
	return Fill(p, intake, DefaultWeekdays(p), start)
}

// Resume is the rotation position of intake's plan p in the week after week:
// just past the last of its sessions that was done, or, when none was, the
// first of its sessions that week, which is owed again. Sessions skipped after
// that point are stepped over. ok is false when the week had none of p's
// sessions.
func Resume(p Plan, intake uuid.UUID, week Week, done []string) (int, bool) {
	finished := weekdaySet(done)
	ours := slices.DeleteFunc(week.numbered().inOrder(), func(e entry) bool { return e.IntakeID != intake })
	if len(ours) == 0 {
		return 0, false
	}
	cursor, after := positionOf(p, ours[0].DayIndex), 0
	for i, e := range ours {
		if !e.skipped && finished[e.Weekday] {
			cursor, after = After(p, e.DayIndex), i+1
		}
	}
	order := RotationOrder(p)
	for _, e := range ours[after:] {
		if !e.skipped || len(order) == 0 || e.DayIndex != order[mod(cursor, len(order))] {
			break
		}
		cursor++
	}
	return cursor, true
}

// Change is a person choosing what the rest of a week trains.
type Change struct {
	// Today is today's position in the week, Monday 0. -1 is a week that has
	// not started, where every day is still to come.
	Today int

	// Existing is the week before the change, and Done the weekdays already
	// finished. What already happened stays whatever the change says: a
	// finished session, and one whose day passed without it.
	Existing Week
	Done     []string

	// Weekdays are the days to train, normalised. Assign pins a weekday to a
	// specific session; every other weekday takes the next session of
	// Source's rotation.
	Weekdays []string
	Assign   map[string]Slot

	Source       Plan
	SourceIntake uuid.UUID

	// Cursor is Source's rotation position at the start of the week. A
	// finished Source session this week moves it on.
	Cursor int
}

// Rebuild applies a change to a week. Finished sessions are kept, and the
// chosen days from today on are filled in order, so changing four days to
// three halfway through the week carries on from what was already done.
//
// A past day that was not trained is kept too, as missed. When the new days
// train that session after all, it is recorded as moved there instead, so the
// week never shows one session both missed and planned.
func Rebuild(c Change) Week {
	r := c.begin()
	for _, wd := range c.Weekdays {
		if _, pinned := c.Assign[wd]; !pinned && r.open(wd) {
			r.planNext(wd)
		}
	}
	r.reach(len(r.ahead))
	for _, wd := range c.Weekdays {
		if slot, pinned := c.Assign[wd]; pinned && r.open(wd) {
			r.pin(wd, slot)
		}
	}
	return r.settle()
}

// Usual puts a week back to Source's own days. It has as many sessions as
// Weekdays, those already finished included; when some were finished on other
// days, the past days are the ones left empty, so the week never claims a
// session was missed on a day it was not planned for.
func Usual(c Change) Week {
	r := c.begin()
	var free []string
	for _, wd := range c.Weekdays {
		if _, taken := SlotOn(r.trained, wd); !taken {
			free = append(free, wd)
		}
	}
	sessions := max(len(c.Weekdays)-len(r.trained), 0)
	for len(free) > sessions && WeekPosition(free[0]) < c.Today {
		free = free[1:]
	}
	r.ahead = nil
	for _, wd := range free[:min(len(free), sessions)] {
		r.planNext(wd)
	}

	week := Week{Slots: sortedSlots(append(r.trained, r.planned...))}
	// A move that was trained is still how the week went.
	for _, o := range r.Existing.Left {
		if o.Kind == Moved && slices.ContainsFunc(r.trained, func(s Slot) bool { return s.Seq == o.Seq }) {
			week.Left = append(week.Left, o)
		}
	}
	return week
}

// rebuilding is a week part way through a Change.
type rebuilding struct {
	Change
	order []int

	trained []Slot  // finished, and staying where they are
	untried []entry // every other session the week had, skipped ones included
	ahead   []entry // those of Source the rotation has still to reach

	planned []Slot
	// went is the weekday each session of untried is now planned on, by Seq.
	went map[int]string
	// reseq is the new Seq of each session of ahead. They are numbered again
	// as the rotation reaches them, because it may put new ones in between.
	reseq map[int]int
	last  int // the highest Seq given out
}

// begin sorts what the week already was, and finds where Source's rotation
// stands after it.
func (c Change) begin() *rebuilding {
	c.Existing = c.Existing.numbered()
	r := &rebuilding{Change: c, order: RotationOrder(c.Source), went: map[int]string{}, reseq: map[int]int{}}
	done := weekdaySet(c.Done)
	for _, e := range c.Existing.inOrder() {
		r.last = max(r.last, e.Seq)
		ours := e.IntakeID == c.SourceIntake
		if e.skipped || !done[e.Weekday] {
			r.untried = append(r.untried, e)
			if ours {
				r.ahead = append(r.ahead, e)
			}
			continue
		}
		r.trained = append(r.trained, e.Slot)
		if ours {
			r.Cursor, r.ahead = After(c.Source, e.DayIndex), nil
		}
	}
	return r
}

// open says whether weekday can still be given a session.
func (r *rebuilding) open(weekday string) bool {
	_, taken := SlotOn(r.trained, weekday)
	return !taken && WeekPosition(weekday) >= r.Today
}

// planNext gives weekday the next session of the rotation, stepping over the
// skipped ones. When the week already had that session it is the same one.
func (r *rebuilding) planNext(weekday string) {
	for len(r.order) > 0 {
		next := Slot{IntakeID: r.SourceIntake, DayIndex: r.order[mod(r.Cursor, len(r.order))]}
		r.Cursor++
		i := r.find(weekday, next)
		if i < 0 {
			r.place(weekday, next)
			return
		}
		found := r.ahead[i]
		r.reach(i + 1)
		if !found.skipped {
			r.place(weekday, found.Slot)
			return
		}
	}
}

// find is the index in ahead of session, or -1. The one already on weekday is
// preferred to a missed one, which then stays missed: a day that keeps its
// session has not taken over another day's.
func (r *rebuilding) find(weekday string, session Slot) int {
	for i, e := range r.ahead {
		if !e.skipped && e.Weekday == weekday && sameSession(e.Slot, session) {
			return i
		}
		if e.skipped || WeekPosition(e.Weekday) >= r.Today {
			break
		}
	}
	return slices.IndexFunc(r.ahead, func(e entry) bool { return sameSession(e.Slot, session) })
}

// reach takes the first n sessions off ahead, in their new order.
func (r *rebuilding) reach(n int) {
	for _, e := range r.ahead[:n] {
		r.last++
		r.reseq[e.Seq] = r.last
	}
	r.ahead = r.ahead[n:]
}

// pin gives weekday the session someone chose for it. One the week had and
// that no other day took is that same session, a skipped one taken up again.
// One it did not have is pulled forward from the weeks after.
func (r *rebuilding) pin(weekday string, slot Slot) {
	slot.Seq = 0
	best := 0
	for _, e := range r.untried {
		if _, went := r.went[e.Seq]; went || !sameSession(e.Slot, slot) {
			continue
		}
		fit := 2
		switch {
		case e.skipped:
			fit = 1
		case e.Weekday == weekday:
			fit = 3
		}
		if fit > best {
			best, slot.Seq = fit, e.Seq
		}
	}
	r.place(weekday, slot)
}

func (r *rebuilding) place(weekday string, slot Slot) {
	if slot.Seq == 0 {
		r.last++
		slot.Seq = r.last
	} else {
		r.went[slot.Seq] = weekday
	}
	slot.Weekday = weekday
	r.planned = append(r.planned, slot)
}

// settle joins what was trained and planned with the days that passed
// untrained, and brings the record up to date.
func (r *rebuilding) settle() Week {
	week := Week{Slots: append(slices.Clone(r.trained), r.planned...), Left: slices.Clone(r.Existing.Left)}
	var dropped []Slot
	for _, e := range r.untried {
		to, went := r.went[e.Seq]
		passed := WeekPosition(e.Weekday) < r.Today
		if e.skipped {
			if !went {
				continue
			}
			week.Left = slices.DeleteFunc(week.Left, func(o Outcome) bool { return o.Kind == Skipped && o.Seq == e.Seq })
		}
		switch {
		case went && passed:
			week.Left = append(week.Left, Outcome{Slot: e.Slot, Kind: Moved, To: to})
		case went && to != e.Weekday:
			week.Left = replanned(week.Left, e.Slot, to)
		case went:
		case passed:
			week.Slots = append(week.Slots, e.Slot)
		default:
			dropped = append(dropped, e.Slot)
		}
	}
	// A session moved to a day that is no longer trained is missed again, on
	// the last day it passed.
	for _, s := range dropped {
		for i := arrival(week.Left, s); i >= 0; i = arrival(week.Left, s) {
			s = week.Left[i].Slot
			week.Left = slices.Delete(week.Left, i, i+1)
			if _, taken := SlotOn(week.Slots, s.Weekday); !taken && WeekPosition(s.Weekday) < r.Today {
				week.Slots = append(week.Slots, s)
				break
			}
		}
	}
	week = r.restWeek(week, dropped)

	for i, s := range week.Slots {
		if seq, ok := r.reseq[s.Seq]; ok {
			week.Slots[i].Seq = seq
		}
	}
	for i, o := range week.Left {
		if seq, ok := r.reseq[o.Seq]; ok {
			week.Left[i].Seq = seq
		}
	}
	week.Slots = sortedSlots(week.Slots)
	return week
}

// restWeek forgets what was skipped after a dropped session once the week has
// none of Source's left. The rotation goes on from the first session a week
// knows of, and that would be past the dropped one.
func (r *rebuilding) restWeek(week Week, dropped []Slot) Week {
	ours := func(s Slot) bool { return s.IntakeID == r.SourceIntake }
	first := slices.IndexFunc(dropped, ours)
	if first < 0 || slices.ContainsFunc(week.Slots, ours) {
		return week
	}
	week.Left = slices.DeleteFunc(week.Left, func(o Outcome) bool {
		return o.Kind == Skipped && ours(o.Slot) && o.Seq > dropped[first].Seq
	})
	return week
}

// NextSlot is the slot to train next in a week: today's when it is not done,
// otherwise the first open one after it. ok is false when nothing is left this
// week.
func NextSlot(slots []Slot, now time.Time, done []string) (Slot, bool) {
	finished := weekdaySet(done)
	today := daysIntoWeek(now)
	for _, s := range sortedSlots(slots) {
		if WeekPosition(s.Weekday) < today || finished[s.Weekday] {
			continue
		}
		return s, true
	}
	return Slot{}, false
}

// SlotOn is the slot on weekday, if the week trains that day.
func SlotOn(slots []Slot, weekday string) (Slot, bool) {
	wd, ok := CanonicalWeekday(weekday)
	if !ok {
		return Slot{}, false
	}
	for _, s := range slots {
		if s.Weekday == wd {
			return s, true
		}
	}
	return Slot{}, false
}

func sortedSlots(slots []Slot) []Slot {
	out := append([]Slot(nil), slots...)
	sort.SliceStable(out, func(i, j int) bool { return WeekPosition(out[i].Weekday) < WeekPosition(out[j].Weekday) })
	return out
}

func weekdaySet(labels []string) map[string]bool {
	out := make(map[string]bool, len(labels))
	for _, l := range labels {
		if wd, ok := CanonicalWeekday(l); ok {
			out[wd] = true
		}
	}
	return out
}

func mod(a, n int) int {
	return ((a % n) + n) % n
}
