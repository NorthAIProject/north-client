package plan

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
)

var weekdays = []string{"Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday"}

// sessionsOn is a plan of S0, S1, … written for these weekdays.
func sessionsOn(labels ...string) Plan {
	var p Plan
	for i, wd := range labels {
		p.Days = append(p.Days, PlanDay{Weekday: wd, Focus: fmt.Sprintf("S%d", i)})
	}
	return p
}

// Every case here once repeated or lost a session in the week after.
func TestTheOrderOfAWeekSurvivesBeingChanged(t *testing.T) {
	t.Parallel()
	intake := uuid.New()
	laid := func(p Plan, days ...string) Week { return Week{Slots: Fill(p, intake, days, 0)} }
	edit := func(p Plan, w Week, today int, days ...string) Week {
		return Rebuild(Change{Today: today, Existing: w, Weekdays: days, Source: p, SourceIntake: intake})
	}
	next := func(t *testing.T, p Plan, w Week, want string, done ...string) {
		t.Helper()
		pos, ok := Resume(p, intake, w, done)
		if !ok {
			t.Fatal("the week had this plan's sessions")
		}
		if got := p.Days[RotationOrder(p)[mod(pos, len(p.Days))]].Focus; got != want {
			t.Errorf("after training %v, next = %s, want %s", done, got, want)
		}
	}

	t.Run("moved there and, missed again, back", func(t *testing.T) {
		p := sessionsOn("Tuesday", "Thursday", "Saturday")
		w := must(t)(laid(p, "Tuesday", "Thursday", "Saturday").Move("Thursday", "Monday", 0, nil))
		w = must(t)(w.Move("Monday", "Thursday", 1, nil))
		next(t, p, w, "S2", "Tuesday", "Thursday")
		next(t, p, w, "S0")
	})
	t.Run("skipped, then the days before it change", func(t *testing.T) {
		p := sessionsOn("Monday", "Wednesday", "Friday")
		w := must(t)(laid(p, "Monday", "Wednesday", "Friday").Skip("Wednesday", nil))
		w = edit(p, w, 0, "Thursday", "Friday")
		wantWeek(t, p, w, []string{"Thursday S0", "Friday S2"}, []string{"Wednesday S1 skipped"})
		next(t, p, w, "S0")
		next(t, p, w, "S2", "Thursday")
		next(t, p, w, "S0", "Thursday", "Friday")
	})
	t.Run("skipped, edited, and the skip undone", func(t *testing.T) {
		p := sessionsOn("Monday", "Thursday", "Friday", "Saturday")
		w := must(t)(laid(p, "Monday", "Thursday", "Friday", "Saturday").Skip("Thursday", nil))
		w = Rebuild(Change{Today: 1, Existing: w, Done: []string{"Monday"}, Weekdays: []string{"Wednesday", "Friday"}, Source: p, SourceIntake: intake})
		w = must(t)(w.Undo("Thursday", []string{"Monday"}))
		wantWeek(t, p, w, []string{"Monday S0", "Wednesday S2", "Thursday S1", "Friday S3"}, []string{})
		next(t, p, w, "S1", "Monday")
	})
	t.Run("moved earlier, then edited around", func(t *testing.T) {
		p := sessionsOn("Monday", "Thursday", "Saturday")
		w := must(t)(laid(p, "Monday", "Thursday", "Saturday").Move("Thursday", "Tuesday", 0, nil))
		w = edit(p, w, 0, "Monday", "Tuesday", "Wednesday")
		wantWeek(t, p, w, []string{"Monday S0", "Tuesday S1", "Wednesday S2"}, []string{"Thursday S1 moved Tuesday"})
		next(t, p, w, "S0", "Monday", "Tuesday", "Wednesday")
	})
	t.Run("skipped, then chosen for its day again", func(t *testing.T) {
		p := upperLower()
		w := must(t)(laid(p, "Monday", "Tuesday", "Thursday", "Friday").Skip("Thursday", nil))
		w = Rebuild(Change{
			Existing: w, Weekdays: DefaultWeekdays(p), Assign: map[string]Slot{"Thursday": {IntakeID: intake, DayIndex: 2}},
			Source: p, SourceIntake: intake,
		})
		wantWeek(t, p, w, []string{"Monday Upper A", "Tuesday Lower A", "Thursday Upper B", "Friday Lower B"}, []string{})
		next(t, p, w, "Upper B", "Monday", "Tuesday")
	})
	t.Run("a skip lets go of its own day, not the same session earlier", func(t *testing.T) {
		p := sessionsOn("Monday", "Tuesday", "Wednesday")
		w := must(t)(laid(p, weekdays[:6]...).Skip("Saturday", nil))
		next(t, p, w, "S2", "Monday", "Tuesday")
		wantWeek(t, p, edit(p, w, 0, weekdays[:5]...),
			[]string{"Monday S0", "Tuesday S1", "Wednesday S2", "Thursday S0", "Friday S1"}, []string{"Saturday S2 skipped"})
	})
	t.Run("a session new to the week goes before the skip it comes before", func(t *testing.T) {
		p := sessionsOn("Monday", "Tuesday", "Wednesday", "Thursday")
		w := must(t)(laid(p, "Monday", "Tuesday", "Wednesday").Skip("Wednesday", nil))
		w = edit(p, edit(p, w, 0, "Monday"), 0, "Monday", "Tuesday", "Friday")
		wantWeek(t, p, w, []string{"Monday S0", "Tuesday S1", "Friday S3"}, []string{"Wednesday S2 skipped"})
		next(t, p, w, "S1", "Monday")
		next(t, p, w, "S3", "Monday", "Tuesday")
	})
	t.Run("a rest week after a skip does not let go of what came before it", func(t *testing.T) {
		p := sessionsOn("Monday", "Tuesday", "Wednesday")
		w := must(t)(laid(p, "Monday", "Tuesday", "Wednesday").Skip("Tuesday", nil))
		if pos, ok := Resume(p, intake, edit(p, w, 0), nil); ok {
			t.Errorf("resume = %d, want the week to say nothing, so S0 is still owed", pos)
		}
	})
	t.Run("a day that keeps its session has not taken over a missed one", func(t *testing.T) {
		p := sessionsOn("Monday")
		w := laid(p, "Monday", "Wednesday", "Friday")
		wantWeek(t, p, edit(p, w, 2, "Monday", "Wednesday", "Friday"), []string{"Monday S0", "Wednesday S0", "Friday S0"}, []string{})
	})
}

// A skipped session stays on show when its day trains another one.
func TestASkipIsShownBesideTheSessionThatTookItsDay(t *testing.T) {
	t.Parallel()
	p, intake := upperLower(), uuid.New()
	w := must(t)(Week{Slots: DefaultWeek(p, intake, 0)}.Skip("Thursday", nil))
	w = must(t)(w.Move("Friday", "Thursday", 0, nil))
	got := left(p, Week{Left: w.Gone()})
	if want := []string{"Thursday Upper B skipped", "Friday Lower B moved Thursday"}; !slices.Equal(got, want) {
		t.Errorf("gone = %v, want %v", got, want)
	}
}

// A server from before Left existed writes a week's slots and leaves the old
// record beside them. That record is about another week than the slots are.
func TestARecordOlderThanItsSlotsIsDropped(t *testing.T) {
	t.Parallel()
	p, intake := upperLower(), uuid.New()
	w := must(t)(Week{Slots: DefaultWeek(p, intake, 0)}.Skip("Thursday", nil))
	w.Slots = DefaultWeek(p, intake, 0)
	if gone := w.Gone(); len(gone) != 0 {
		t.Errorf("gone = %+v, want nothing", gone)
	}
	if pos, _ := Resume(p, intake, w, []string{"Monday", "Tuesday"}); pos != 2 {
		t.Errorf("resume = %d, want 2: Upper B is planned again, and was missed", pos)
	}
}

// Any run of moves, skips, undos, edits and training, on a week that trains no
// session twice. The rotation must always owe the session it would reach
// next, and no session may vanish from the week's record.
func TestNoRunOfChangesBreaksTheRotation(t *testing.T) {
	t.Parallel()
	for seed := range uint64(30000) {
		r := &run{rand: rand.New(rand.NewPCG(seed, 0)), intake: uuid.New()}
		if problem := r.play(); problem != "" {
			t.Fatalf("seed %d: %s\n%s", seed, problem, strings.Join(r.log, "\n"))
		}
	}
}

type run struct {
	rand   *rand.Rand
	p      Plan
	intake uuid.UUID
	start  int
	week   Week
	done   []string
	today  int
	log    []string
}

func (r *run) days(n int) []string {
	picked := slices.Clone(weekdays)
	r.rand.Shuffle(len(picked), func(i, j int) { picked[i], picked[j] = picked[j], picked[i] })
	out, _ := NormalizeWeekdays(picked[:n])
	return out
}

func (r *run) play() string {
	n := 2 + r.rand.IntN(4)
	r.p, r.start = sessionsOn(r.days(n)...), r.rand.IntN(n)
	r.week = Week{Slots: Fill(r.p, r.intake, r.days(1+r.rand.IntN(n)), r.start)}.numbered()
	r.note("laid")
	for range 1 + r.rand.IntN(8) {
		before, from, to := r.week, weekdays[r.rand.IntN(7)], weekdays[r.rand.IntN(7)]
		var err error
		switch r.rand.IntN(6) {
		case 0:
			r.week, err = before.Move(from, to, r.today, r.done)
			r.note("move " + from + " " + to)
		case 1:
			r.week, err = before.Skip(from, r.done)
			r.note("skip " + from)
		case 2:
			r.week, err = before.Undo(from, r.done)
			r.note("undo " + from)
		case 3:
			if _, ok := SlotOn(before.Slots, weekdays[r.today]); ok && !slices.Contains(r.done, weekdays[r.today]) {
				r.done = append(r.done, weekdays[r.today])
			}
			r.note("train")
			continue
		case 4:
			r.today = min(r.today+1, 6)
			r.note("next day")
			continue
		default:
			days := r.days(r.rand.IntN(n + 1))
			r.week = Rebuild(Change{
				Today: r.today, Existing: before, Done: r.done, Weekdays: days,
				Source: r.p, SourceIntake: r.intake, Cursor: r.start,
			})
			r.note(fmt.Sprintf("edit %v", days))
			if problem := r.edited(before); problem != "" {
				return problem
			}
			continue
		}
		if err != nil {
			r.week = before
			continue
		}
		// The same sessions, each in its place: only their days differ.
		if was, is := places(before), places(r.week); !slices.Equal(was, is) {
			return fmt.Sprintf("sessions were %v, now %v", was, is)
		}
	}
	return ""
}

func (r *run) note(what string) {
	r.log = append(r.log, fmt.Sprintf("%-24s today %d, done %v, slots %v, left %v", what, r.today, r.done, focuses(r.p, r.week.Slots), left(r.p, r.week)))
}

// places are the week's sessions in order, the skipped ones included.
func places(w Week) []string {
	var out []string
	for _, e := range w.inOrder() {
		out = append(out, fmt.Sprintf("%d:S%d", e.Seq, e.DayIndex))
	}
	return out
}

// edited checks a week just rebuilt.
func (r *run) edited(before Week) string {
	seen, on := map[int]bool{}, map[string]bool{}
	for _, e := range r.week.inOrder() {
		if e.Seq == 0 || seen[e.Seq] || (!e.skipped && on[e.Weekday]) {
			return fmt.Sprintf("two sessions share a place or a day: %+v", r.week)
		}
		seen[e.Seq] = true
		on[e.Weekday] = on[e.Weekday] || !e.skipped
	}

	// A session whose day had passed is still there, or is planned again and
	// on record as moved.
	for _, s := range before.Slots {
		if WeekPosition(s.Weekday) >= r.today {
			continue
		}
		stays, ok := SlotOn(r.week.Slots, s.Weekday)
		moved := slices.ContainsFunc(r.week.Left, func(o Outcome) bool {
			return o.Kind == Moved && o.Weekday == s.Weekday && sameSession(o.Slot, s)
		})
		if (!ok || !sameSession(stays, s)) && !moved {
			return s.Weekday + "'s session is gone without a word"
		}
	}

	// Trained one by one, the planned sessions are each what was owed next.
	var planned []Slot
	for _, s := range r.week.Slots {
		if WeekPosition(s.Weekday) >= r.today && !slices.Contains(r.done, s.Weekday) {
			planned = append(planned, s)
		}
	}
	order, done := RotationOrder(r.p), slices.Clone(r.done)
	for _, s := range planned {
		pos, ok := Resume(r.p, r.intake, r.week, done)
		if owed := order[mod(pos, len(order))]; !ok || owed != s.DayIndex {
			return fmt.Sprintf("after %v the rotation owes S%d, but %s trains S%d", done, owed, s.Weekday, s.DayIndex)
		}
		done = append(done, s.Weekday)
	}
	return ""
}
