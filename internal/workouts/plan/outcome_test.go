package plan

import (
	"slices"
	"testing"

	"github.com/google/uuid"
)

// left reads a week's record as "Tuesday Lower A moved Saturday".
func left(p Plan, w Week) []string {
	out := make([]string, 0, len(w.Left))
	for _, o := range w.Left {
		line := o.Weekday + " " + p.Days[o.DayIndex].Focus + " " + o.Kind
		if o.To != "" {
			line += " " + o.To
		}
		out = append(out, line)
	}
	return out
}

func wantWeek(t *testing.T, p Plan, w Week, slots, record []string) {
	t.Helper()
	if got := focuses(p, w.Slots); !slices.Equal(got, slots) {
		t.Errorf("slots = %v, want %v", got, slots)
	}
	if got := left(p, w); !slices.Equal(got, record) {
		t.Errorf("left = %v, want %v", got, record)
	}
}

func must(t *testing.T) func(Week, error) Week {
	return func(w Week, err error) Week {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return w
	}
}

func TestMovingASession(t *testing.T) {
	t.Parallel()
	p, intake := upperLower(), uuid.New()
	usual := Week{Slots: DefaultWeek(p, intake, 0)}
	done := []string{"Monday"}
	const wednesday = 2

	moved := must(t)(usual.Move("Tuesday", "saturday", wednesday, done))
	wantWeek(t, p, moved,
		[]string{"Monday Upper A", "Thursday Upper B", "Friday Lower B", "Saturday Lower A"},
		[]string{"Tuesday Lower A moved Saturday"})
	wantWeek(t, p, usual, []string{"Monday Upper A", "Tuesday Lower A", "Thursday Upper B", "Friday Lower B"}, []string{})

	t.Run("moving it again before its day keeps one record, from where it began", func(t *testing.T) {
		again := must(t)(moved.Move("Saturday", "Sunday", wednesday, done))
		wantWeek(t, p, again,
			[]string{"Monday Upper A", "Thursday Upper B", "Friday Lower B", "Sunday Lower A"},
			[]string{"Tuesday Lower A moved Sunday"})
	})
	t.Run("missed again, both days are on record", func(t *testing.T) {
		thursdayFree := must(t)(usual.Move("Thursday", "Sunday", wednesday, done))
		onThursday := must(t)(thursdayFree.Move("Tuesday", "Thursday", wednesday, done))
		again := must(t)(onThursday.Move("Thursday", "Saturday", 4, done))
		wantWeek(t, p, again,
			[]string{"Monday Upper A", "Friday Lower B", "Saturday Lower A", "Sunday Upper B"},
			[]string{"Thursday Upper B moved Sunday", "Tuesday Lower A moved Thursday", "Thursday Lower A moved Saturday"})
	})
	t.Run("moving it back leaves no record", func(t *testing.T) {
		out := must(t)(usual.Move("Friday", "Saturday", wednesday, done))
		back := must(t)(out.Move("Saturday", "Friday", wednesday, done))
		wantWeek(t, p, back, focuses(p, usual.Slots), []string{})
	})

	for name, c := range map[string]struct{ from, to string }{
		"a rest day has nothing to move":    {"Wednesday", "Saturday"},
		"a trained session stays":           {"Monday", "Saturday"},
		"not into the past":                 {"Thursday", "Tuesday"},
		"not onto another session":          {"Tuesday", "Thursday"},
		"not onto itself":                   {"Thursday", "Thursday"},
		"only onto a day of the week":       {"Tuesday", "someday"},
		"only from a day of the week":       {"someday", "Saturday"},
		"not onto a day already trained on": {"Tuesday", "Wednesday"},
	} {
		t.Run(name, func(t *testing.T) {
			if got, err := usual.Move(c.from, c.to, wednesday, []string{"Monday", "Wednesday"}); err == nil {
				t.Fatalf("got %+v, want it refused", got)
			}
		})
	}
}

func TestSkippingAndUndoing(t *testing.T) {
	t.Parallel()
	p, intake := upperLower(), uuid.New()
	usual := Week{Slots: DefaultWeek(p, intake, 0)}
	done := []string{"Monday"}
	const wednesday = 2

	skipped := must(t)(usual.Skip("Tuesday", done))
	wantWeek(t, p, skipped,
		[]string{"Monday Upper A", "Thursday Upper B", "Friday Lower B"},
		[]string{"Tuesday Lower A skipped"})
	wantWeek(t, p, must(t)(skipped.Undo("Tuesday", done)), focuses(p, usual.Slots), []string{})

	moved := must(t)(usual.Move("Tuesday", "Saturday", wednesday, done))
	wantWeek(t, p, must(t)(moved.Undo("Tuesday", done)), focuses(p, usual.Slots), []string{})

	if _, err := usual.Skip("Monday", done); err == nil {
		t.Error("a trained session cannot be skipped")
	}
	if _, err := usual.Undo("Tuesday", done); err == nil {
		t.Error("nothing was decided about Tuesday, so there is nothing to undo")
	}
	if _, err := moved.Undo("Tuesday", []string{"Monday", "Saturday"}); err == nil {
		t.Error("once trained on Saturday, the move stands")
	}
	thenSkipped := must(t)(moved.Skip("Saturday", done))
	if _, err := thenSkipped.Undo("Tuesday", done); err == nil {
		t.Error("the later skip has to be undone first")
	}
	back := must(t)(must(t)(thenSkipped.Undo("Saturday", done)).Undo("Tuesday", done))
	wantWeek(t, p, back, focuses(p, usual.Slots), []string{})
}

// The rotation must neither repeat a session nor lose one, whatever was moved
// or skipped the week before.
func TestTheRotationAfterMovesAndSkips(t *testing.T) {
	t.Parallel()
	p, intake := upperLower(), uuid.New()
	usual := Week{Slots: DefaultWeek(p, intake, 0)}

	next := func(w Week, done ...string) string {
		pos, ok := Resume(p, intake, w, done)
		if !ok {
			t.Fatal("the week had this plan's sessions")
		}
		return p.Days[RotationOrder(p)[mod(pos, len(p.Days))]].Focus
	}

	// Upper A missed on Monday and trained on Saturday, after the other three:
	// the whole cycle is done, so it starts again.
	outOfOrder := must(t)(usual.Move("Monday", "Saturday", 2, nil))
	if got := next(outOfOrder, "Tuesday", "Thursday", "Friday", "Saturday"); got != "Upper A" {
		t.Errorf("after a full cycle trained out of order, next = %s, want Upper A", got)
	}
	// Nothing trained at all: the week is owed again from its first session,
	// wherever that was moved to.
	if got := next(outOfOrder); got != "Upper A" {
		t.Errorf("after an untrained week, next = %s, want Upper A", got)
	}
	// Left over and skipped are different: a skipped session is let go.
	lastSkipped := must(t)(usual.Skip("Friday", nil))
	if got := next(lastSkipped, "Monday", "Tuesday", "Thursday"); got != "Upper A" {
		t.Errorf("after skipping Lower B, next = %s, want Upper A", got)
	}
	if got := next(usual, "Monday", "Tuesday", "Thursday"); got != "Lower B" {
		t.Errorf("after missing Lower B, next = %s, want Lower B", got)
	}
	// A skip already passed by a trained session is spent.
	firstSkipped := must(t)(usual.Skip("Monday", nil))
	if got := next(firstSkipped, "Tuesday", "Thursday", "Friday"); got != "Upper A" {
		t.Errorf("after skipping Monday and training the rest, next = %s, want Upper A", got)
	}
	// Every session skipped: the week is let go entirely, not repeated.
	allSkipped := usual
	for _, s := range usual.Slots {
		allSkipped = must(t)(allSkipped.Skip(s.Weekday, nil))
	}
	if got := next(allSkipped); got != "Upper A" {
		t.Errorf("after skipping the whole cycle, next = %s, want Upper A", got)
	}
}

func TestRebuildKeepsTheRecord(t *testing.T) {
	t.Parallel()
	p, intake := upperLower(), uuid.New()
	usual := Week{Slots: DefaultWeek(p, intake, 0)}
	change := func(w Week, today int, done []string, weekdays ...string) Change {
		return Change{Today: today, Existing: w, Done: done, Weekdays: weekdays, Source: p, SourceIntake: intake}
	}

	t.Run("a missed session the new days do not train stays missed", func(t *testing.T) {
		got := Rebuild(change(usual, 2, []string{"Monday"}))
		wantWeek(t, p, got, []string{"Monday Upper A", "Tuesday Lower A"}, []string{})
	})
	t.Run("a missed session the rotation trains later has moved there", func(t *testing.T) {
		got := Rebuild(change(usual, 2, []string{"Monday"}, "Wednesday", "Friday"))
		wantWeek(t, p, got,
			[]string{"Monday Upper A", "Wednesday Lower A", "Friday Upper B"},
			[]string{"Tuesday Lower A moved Wednesday"})
	})
	t.Run("a repeat that was already planned is not the missed one", func(t *testing.T) {
		six := Week{Slots: Fill(p, intake, SpreadWeekdays(6), 0)}
		c := change(six, 2, []string{"Tuesday"}, "Friday")
		c.Assign = map[string]Slot{"Friday": {IntakeID: intake, DayIndex: 0}}
		got := Rebuild(c)
		wantWeek(t, p, got, []string{"Monday Upper A", "Tuesday Lower A", "Friday Upper A"}, []string{})
	})
	t.Run("a move survives an edit that keeps its day", func(t *testing.T) {
		moved := must(t)(usual.Move("Tuesday", "Saturday", 2, []string{"Monday"}))
		c := change(moved, 2, []string{"Monday"}, "Thursday", "Saturday")
		c.Assign = map[string]Slot{"Thursday": moved.Slots[1], "Saturday": moved.Slots[3]}
		wantWeek(t, p, Rebuild(c),
			[]string{"Monday Upper A", "Thursday Upper B", "Saturday Lower A"},
			[]string{"Tuesday Lower A moved Saturday"})
	})
	t.Run("a move whose day is dropped follows the session, or is missed again", func(t *testing.T) {
		moved := must(t)(usual.Move("Tuesday", "Saturday", 2, []string{"Monday"}))
		wantWeek(t, p, Rebuild(change(moved, 2, []string{"Monday"}, "Thursday", "Friday")),
			[]string{"Monday Upper A", "Thursday Lower A", "Friday Upper B"},
			[]string{"Tuesday Lower A moved Thursday"})
		wantWeek(t, p, Rebuild(change(moved, 2, []string{"Monday"})),
			[]string{"Monday Upper A", "Tuesday Lower A"}, []string{})
	})
	t.Run("a skipped session is not handed out again", func(t *testing.T) {
		skipped := must(t)(usual.Skip("Tuesday", []string{"Monday"}))
		wantWeek(t, p, Rebuild(change(skipped, 2, []string{"Monday"}, "Wednesday", "Friday")),
			[]string{"Monday Upper A", "Wednesday Upper B", "Friday Lower B"},
			[]string{"Tuesday Lower A skipped"})
	})
	t.Run("nor is one skipped ahead, and the days before it are unaffected", func(t *testing.T) {
		skipped := must(t)(usual.Skip("Friday", []string{"Monday"}))
		wantWeek(t, p, Rebuild(change(skipped, 1, []string{"Monday"}, "Tuesday", "Thursday", "Saturday")),
			[]string{"Monday Upper A", "Tuesday Lower A", "Thursday Upper B", "Saturday Upper A"},
			[]string{"Friday Lower B skipped"})
	})
}

func TestUsualWeek(t *testing.T) {
	t.Parallel()
	p, intake := upperLower(), uuid.New()
	usual := Week{Slots: DefaultWeek(p, intake, 0)}
	reset := func(w Week, today int, done ...string) Week {
		return Usual(Change{Today: today, Existing: w, Done: done, Weekdays: DefaultWeekdays(p), Source: p, SourceIntake: intake})
	}

	// Trained on the usual days: exactly the plan again, a missed day included.
	skipped := must(t)(usual.Skip("Thursday", nil))
	wantWeek(t, p, reset(skipped, 2, "Monday"), focuses(p, usual.Slots), []string{})

	// Lower A trained on Wednesday instead: Tuesday does not come back with a
	// session nobody ever planned for it.
	moved := must(t)(usual.Move("Tuesday", "Wednesday", 2, []string{"Monday"}))
	wantWeek(t, p, reset(moved, 3, "Monday", "Wednesday"),
		[]string{"Monday Upper A", "Wednesday Lower A", "Thursday Upper B", "Friday Lower B"},
		[]string{"Tuesday Lower A moved Wednesday"})
}

func TestLabels(t *testing.T) {
	t.Parallel()
	day := func(focus string, sets int, names ...string) PlanDay {
		d := PlanDay{Focus: focus}
		for _, n := range names {
			d.Exercises = append(d.Exercises, Exercise{Name: n, Sets: sets, Reps: "8"})
		}
		return d
	}
	cases := []struct {
		name string
		days []PlanDay
		want []string
	}{
		{
			"twins drop the letter",
			[]PlanDay{day("Upper A", 3, "Row", "Press"), day("Lower A", 3, "Squat"), day("Upper B", 3, "Row", "Press"), day("Lower B", 3, "Squat")},
			[]string{"Upper", "Lower", "Upper", "Lower"},
		},
		{"different exercises keep it", []PlanDay{day("Upper A", 3, "Row"), day("Upper B", 3, "Press")}, []string{"Upper A", "Upper B"}},
		{"different sets keep it", []PlanDay{day("Upper A", 3, "Row"), day("Upper B", 4, "Row")}, []string{"Upper A", "Upper B"}},
		{
			"one odd one out keeps all three",
			[]PlanDay{day("Full Body A", 3, "Row"), day("Full Body B", 3, "Row"), day("Full Body C", 3, "Squat")},
			[]string{"Full Body A", "Full Body B", "Full Body C"},
		},
		{"a letter with no partner means something", []PlanDay{day("Lower A", 3, "Squat"), day("Push", 3, "Press")}, []string{"Lower A", "Push"}},
		{"a day called just A is its name", []PlanDay{day("A", 3, "Squat"), day("B", 3, "Squat")}, []string{"A", "B"}},
		{"a plain namesake is not a twin's letter", []PlanDay{day("Upper", 3, "Row"), day("Upper B", 3, "Press")}, []string{"Upper", "Upper B"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Labels(Plan{Days: c.days}); !slices.Equal(got, c.want) {
				t.Errorf("got %v, want %v", got, c.want)
			}
		})
	}
}

func TestSetsReps(t *testing.T) {
	t.Parallel()
	p := upperLower()
	for i := range p.Days {
		p.Days[i].Exercises = []Exercise{{Name: "Row", Sets: 4, Reps: " 8 "}}
	}
	if got := SetsReps(p); got != "4 × 8" {
		t.Errorf("uniform plan = %q, want 4 × 8", got)
	}
	p.Days[2].Exercises[0].Reps = "10"
	if got := SetsReps(p); got != "" {
		t.Errorf("mixed plan = %q, want nothing", got)
	}
	unsaid := Plan{Days: []PlanDay{{Exercises: []Exercise{{Name: "Row", Reps: "10"}}}}}
	if got := SetsReps(unsaid); got != "" {
		t.Errorf("sets not stated = %q, want nothing", got)
	}
	if got := SetsReps(Plan{}); got != "" {
		t.Errorf("empty plan = %q, want nothing", got)
	}
}
