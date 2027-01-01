package day_test

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/NorthAIProject/north-client/internal/checkins/checkin"
	"github.com/NorthAIProject/north-client/internal/day"
	dayd "github.com/NorthAIProject/north-client/internal/day/day"
	"github.com/NorthAIProject/north-client/internal/goals"
	"github.com/NorthAIProject/north-client/internal/insights"
	"github.com/NorthAIProject/north-client/internal/insights/score"
	"github.com/NorthAIProject/north-client/internal/reports/report"
	"github.com/NorthAIProject/north-client/internal/shared/apitest"
	"github.com/NorthAIProject/north-client/internal/shared/i18n"
	"github.com/NorthAIProject/north-client/internal/workouts"
)

var friday = time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)

// session is the live day's workout in state, called label.
func session(state, label string) day.Workout {
	w := day.Workout{State: state}
	if state == day.WorkoutRest || state == day.WorkoutNone {
		return w
	}
	d := workouts.BoardDay{State: state}
	d.Weekday, d.Date, d.Label = "Friday", friday, label
	d.PlanID, d.DayIndex = uuid.MustParse("11111111-1111-1111-1111-111111111111"), 2
	d.Day.Exercises = make([]workouts.Exercise, 7)
	if state == workouts.StateMoved {
		d.MovedTo = "Saturday"
	}
	w.Session = &d
	return w
}

func recovered(points int) insights.RecoveryData {
	return insights.RecoveryData{Score: score.Score{HasData: true, Points: points}}
}

func TestTheSummaryReadsAsWritten(t *testing.T) {
	t.Parallel()
	all := day.Live{
		IsToday: true, Sleep: &dayd.Sleep{TotalMinutes: 450}, Food: dayd.Food{Entries: 1},
		Water: dayd.Water{TotalML: 250}, CheckIn: &checkin.CheckIn{Mood: 4, Energy: 3},
	}
	with := func(l day.Live, w day.Workout) day.Live { l.Workout = w; return l }
	planned := with(all, session(workouts.StatePlanned, "Upper A"))
	planned.Workout.Minutes, planned.Recovery = 60, recovered(84)
	lighter := planned
	lighter.Workout.Lighter = true
	walked := with(all, session(day.WorkoutRest, ""))
	walked.Finished = dayd.Workouts{Count: 1, Minutes: 45}

	for name, c := range map[string]struct {
		live         day.Live
		en, es, ptPT string
	}{
		"done, nothing else": {
			with(day.Live{IsToday: true}, session(workouts.StateCompleted, "Upper A")),
			"Upper A done. Still to log: sleep, meals, water and check-in.",
			"Upper A: hecho. Falta registrar: sueño, comidas, agua y check-in.",
			"Upper A: feito. Falta registar: sono, refeições, água e check-in.",
		},
		"done, all logged": {
			with(all, session(workouts.StateCompleted, "Upper A")),
			"Upper A done. Sleep, meals, water and check-in are all logged.",
			"Upper A: hecho. Sueño, comidas, agua y check-in ya están registrados.",
			"Upper A: feito. Sono, refeições, água e check-in já estão registados.",
		},
		"ahead": {
			planned,
			"Upper A is up today, about 60 min. Recovery is 84, about your usual.",
			"Hoy toca Upper A, unos 60 min. Tu recuperación es de 84, " + word(t, "es", 84) + ".",
			"Hoje tens Upper A, cerca de 60 min. A tua recuperação está em 84, " + word(t, "pt-PT", 84) + ".",
		},
		"ahead, taken lighter": {
			lighter,
			"Upper A is up today, cut to about 60% of its sets. Recovery is 84, about your usual.",
			"Hoy toca Upper A, con cerca del 60% de las series. Tu recuperación es de 84, " + word(t, "es", 84) + ".",
			"Hoje tens Upper A, com cerca de 60% das séries. A tua recuperação está em 84, " + word(t, "pt-PT", 84) + ".",
		},
		"moved away": {
			with(all, session(workouts.StateMoved, "Upper A")),
			"Upper A moved to Saturday. Sleep, meals, water and check-in are all logged.",
			"Upper A pasa al sábado. Sueño, comidas, agua y check-in ya están registrados.",
			"Upper A passa para sábado. Sono, refeições, água e check-in já estão registados.",
		},
		"rest with a walk": {
			walked,
			"Rest day, with 45 min of activity logged. Sleep, meals, water and check-in are all logged.",
			"Día de descanso, con 45 min de actividad registrados. Sueño, comidas, agua y check-in ya están registrados.",
			"Dia de descanso, com 45 min de atividade registados. Sono, refeições, água e check-in já estão registados.",
		},
		"another day": {day.Live{Workout: session(workouts.StateCompleted, "Upper A")}, "", "", ""},
	} {
		for tag, want := range map[string]string{"en": c.en, "es": c.es, "pt-PT": c.ptPT} {
			if got := c.live.Summary(i18n.WithLocale(context.Background(), tag)); got != want {
				t.Errorf("%s, %s:\n got %q\nwant %q", name, tag, got, want)
			}
		}
	}
}

func word(t *testing.T, tag string, points int) string {
	t.Helper()
	return strings.ToLower(recovered(points).WordIn(i18n.WithLocale(context.Background(), tag)))
}

// Every combination of states, in every language: never more than two
// sentences or the two lines they get, and never a word the cards below would
// contradict.
func TestTheSummaryNeverContradictsTheDay(t *testing.T) {
	t.Parallel()
	states := []string{
		workouts.StatePlanned, workouts.StateActive, workouts.StateCompleted, workouts.StateSkipped,
		workouts.StateMoved, day.WorkoutRest, day.WorkoutNone,
	}
	sentence := regexp.MustCompile(`[.](\s|$)`)
	checked := 0
	for _, tag := range []string{"en", "es", "pt-PT", "pt-BR"} {
		ctx := i18n.WithLocale(context.Background(), tag)
		tr := func(key string) string { return i18n.T(ctx, key) }
		for _, state := range states {
			for bits := range 1 << 7 {
				on := func(i int) bool { return bits&(1<<i) != 0 }
				l := day.Live{IsToday: true, Workout: session(state, "Upper A")}
				if on(0) {
					l.Sleep = &dayd.Sleep{TotalMinutes: 400}
				}
				if on(1) {
					l.Food.Calories = 500 // from another app: no entry of ours
				}
				if on(2) {
					l.Water.TotalML = 250
				}
				if on(3) {
					l.CheckIn = &checkin.CheckIn{Mood: 4, Energy: 3}
				}
				if on(4) {
					l.Recovery = recovered(48)
				}
				if on(5) {
					l.Finished = dayd.Workouts{Count: 1, Minutes: 30}
				}
				if on(6) {
					l.Workout.Minutes = 60
				}
				got := l.Summary(ctx)
				where := fmt.Sprintf("%s %s %07b: %q", tag, state, bits, got)
				checked++

				if n := len(sentence.FindAllString(got, -1)); n > 2 {
					t.Errorf("%s has %d sentences", where, n)
				}
				if n := len(strings.Fields(got)); n > 25 {
					t.Errorf("%s has %d words", where, n)
				}
				if strings.Contains(got, "%!") || strings.Contains(got, "day.live") {
					t.Errorf("%s is not a finished sentence", where)
				}
				openLine := strings.Split(tr("day.live.open"), "%")[0]
				_, open, listed := strings.Cut(got, openLine)
				for i, item := range []string{"sleep", "meals", "water", "checkin"} {
					if has := strings.Contains(open, tr("day.live.item."+item)); listed && has == on(i) {
						t.Errorf("%s: %s logged is %v", where, item, on(i))
					}
				}
				if strings.Contains(got, tr("day.live.complete")) && bits&0b1111 != 0b1111 {
					t.Errorf("%s says all is logged", where)
				}
				if says := strings.Contains(got, "48"); says && !on(4) {
					t.Errorf("%s names a recovery nobody measured", where)
				}
				done := strings.HasPrefix(got, i18n.Tf(ctx, "day.live.done", "Upper A"))
				if done != (state == workouts.StateCompleted) {
					t.Errorf("%s: session is %s", where, state)
				}
			}
		}
	}
	if checked != 4*7*128 {
		t.Errorf("checked %d states", checked)
	}
}

func TestCoachPromptsComeFromTheSameDay(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	morning := day.Live{
		IsToday: true, Workout: session(workouts.StatePlanned, "Upper A"), Recovery: recovered(30), SessionsPlanned: 4,
		Missed: &day.MissedSession{Label: "Upper B", To: friday.AddDate(0, 0, 1)}, Sleep: &dayd.Sleep{TotalMinutes: 320},
	}
	evening := day.Live{
		IsToday: true, Workout: session(workouts.StateCompleted, "Upper A"), SessionsPlanned: 4,
		Food: dayd.Food{Entries: 2, ProteinG: 95, HasGoal: true, ProteinGoalG: 160},
		Goal: &goals.Goal{Title: "Back to 97 kg"},
	}
	for name, c := range map[string]struct {
		live day.Live
		want []string
	}{
		"morning, most pressing first and no more than four": {morning, []string{
			"Move missed Upper B to Saturday", "Should I take Upper A lighter today?",
			"What should I eat before Upper A?", "I slept 5h 20m. What should I change today?",
		}},
		"evening": {evening, []string{
			"How did Upper A compare with last time?", "How do I get the last 65 g of protein today?",
			"How am I doing on my goal: Back to 97 kg?", "How is my training week going?",
		}},
		"a new account": {
			day.Live{IsToday: true, Workout: session(day.WorkoutNone, "")},
			[]string{"Build me a training plan", "Plan my meals for today"},
		},
		"another day": {day.Live{Workout: session(workouts.StatePlanned, "Upper A")}, []string{}},
	} {
		if got := c.live.CoachPrompts(ctx); strings.Join(got, "|") != strings.Join(c.want, "|") || got == nil {
			t.Errorf("%s:\n got %q\nwant %q", name, got, c.want)
		}
	}
}

func TestALongOrMissingSessionNameStillMakesASentence(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	long := day.Live{IsToday: true, Workout: session(workouts.StateActive, "Émpujé  (pecho, hombros y tríceps) con mucho énfasis en el pecho")}
	if got, want := long.Summary(ctx), "Émpujé (pecho, hombros y tríceps) con m… is under way."; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	blank := day.Live{IsToday: true, Workout: session(workouts.StateActive, " ")}
	if got := blank.Summary(ctx); got != "Training is under way." {
		t.Errorf("got %q", got)
	}
}

func TestABriefingIsStaleOnceAWorkoutWasFinishedAfterIt(t *testing.T) {
	t.Parallel()
	written := friday.Add(7 * time.Hour)
	before, after := written.Add(-time.Minute), written.Add(time.Minute)
	brief := day.Live{Briefing: &report.Report{GeneratedAt: &written}}
	with := func(change func(*day.Live)) day.Live { l := brief; change(&l); return l }
	for name, c := range map[string]struct {
		live day.Live
		want bool
	}{
		"nothing logged":  {brief, false},
		"no briefing":     {day.Live{Finished: dayd.Workouts{LastAt: after}}, false},
		"earlier workout": {with(func(l *day.Live) { l.Finished.LastAt = before }), false},
		"later workout":   {with(func(l *day.Live) { l.Finished.LastAt = after }), true},
		"later meal":      {with(func(l *day.Live) { l.Food.Entries = 1 }), false},
		"later check-in":  {with(func(l *day.Live) { l.CheckIn = &checkin.CheckIn{UpdatedAt: after} }), false},
	} {
		if got := c.live.BriefingStale(); got != c.want {
			t.Errorf("%s: stale = %v, want %v", name, got, c.want)
		}
	}
}

func TestSnapshotResponseShape(t *testing.T) {
	t.Parallel()
	id := func(n int) uuid.UUID {
		return uuid.MustParse(strings.Repeat(fmt.Sprint(n), 8) + "-0000-0000-0000-000000000000")
	}
	written, quality, progress := friday.Add(7*time.Hour), 4, 40
	full := day.Live{
		Date: friday, Now: friday.Add(13 * time.Hour), IsToday: true,
		Workout:  session(workouts.StateCompleted, "Upper A"),
		Finished: dayd.Workouts{Count: 1, Minutes: 58, Calories: 410, Labels: []string{"Weight lifting"}, LastAt: friday.Add(11 * time.Hour)},
		Recovery: recovered(84), SessionsDone: 3, SessionsPlanned: 4, Streak: 3,
		Food: dayd.Food{
			Calories: 1200, ProteinG: 100, CarbG: 115, FatG: 38, Entries: 2,
			HasGoal: true, CalorieGoal: 2300, ProteinGoalG: 180, CarbGoalG: 220, FatGoalG: 70,
		},
		Water: dayd.Water{TotalML: 750, TargetML: 2000}, Sleep: &dayd.Sleep{TotalMinutes: 433, Quality: &quality, Source: "apple_health"},
		CheckIn:  &checkin.CheckIn{Mood: 4, Energy: 3, UpdatedAt: friday.Add(12*time.Hour + 49*time.Minute)},
		Habits:   []day.HabitDay{{ID: id(2), Name: "Stretch", Done: true}},
		Goal:     &goals.Goal{ID: id(3), Title: "Back to 97 kg", TargetDate: friday.AddDate(0, 3, 0), LatestUpdate: &goals.Update{Progress: &progress}},
		Briefing: &report.Report{ID: id(4), GeneratedAt: &written},
	}
	full.Workout.Minutes, full.Workout.MovedFrom = 60, "Tuesday"
	full.Workout.Session.Day.StartTime = "18:00"
	full.Workout.Session.Receipt = &workouts.Receipt{SessionID: id(5), Minutes: 58, SetsDone: 14, SetsPlanned: 16, VolumeKg: 5230}
	apitest.AssertGolden(t, "day_snapshot.golden.json", day.ProjectLive(context.Background(), full))
	apitest.AssertGolden(t, "day_snapshot_empty.golden.json", day.ProjectLive(context.Background(), day.Live{
		Date: friday, Now: friday.Add(13 * time.Hour), IsToday: true,
		Workout: session(day.WorkoutNone, ""), Water: dayd.Water{TargetML: 2000},
	}))
}
