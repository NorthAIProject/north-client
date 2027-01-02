package workouts_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	activitysvc "github.com/NorthAIProject/north-client/internal/activity"
	"github.com/NorthAIProject/north-client/internal/activity/activity"
	"github.com/NorthAIProject/north-client/internal/ai"
	"github.com/NorthAIProject/north-client/internal/ai/fake"
	"github.com/NorthAIProject/north-client/internal/biometrics"
	"github.com/NorthAIProject/north-client/internal/lifts"
	"github.com/NorthAIProject/north-client/internal/lifts/lift"
	"github.com/NorthAIProject/north-client/internal/shared/database/testdb"
	apperr "github.com/NorthAIProject/north-client/internal/shared/errors"
	"github.com/NorthAIProject/north-client/internal/shared/timerange"
	"github.com/NorthAIProject/north-client/internal/users"
	"github.com/NorthAIProject/north-client/internal/workouts"
	"github.com/NorthAIProject/north-client/internal/workouts/plan"
)

// board reads the whole week as "Tuesday Lower A moved Saturday".
func board(t *testing.T, f weekFixture, now time.Time) []string {
	t.Helper()
	ctx := context.Background()
	week, err := f.svc.WeekProgress(ctx, f.user, now)
	if err != nil {
		t.Fatal(err)
	}
	days, left, err := f.svc.Board(ctx, f.user, now, week)
	if err != nil {
		t.Fatal(err)
	}
	all := append(days, left...)
	slices.SortStableFunc(all, func(a, b workouts.BoardDay) int { return a.Date.Compare(b.Date) })
	out := make([]string, 0, len(all))
	for _, d := range all {
		line := d.Weekday + " " + d.Day.Focus + " " + d.State
		if d.MovedTo != "" {
			line += " " + d.MovedTo
		}
		out = append(out, line)
	}
	return out
}

func wantBoard(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("week = %q\nwant   %q", got, want)
	}
}

// The case the redesign is for: Tuesday is missed, and the week keeps saying
// so through an edit, a move, and the week after.
func TestAMissedSessionStaysOnTheWeekUntilItIsMoved(t *testing.T) {
	f := newWeekFixture(t)
	ctx := context.Background()
	monday := lisbon(t, 2026, 10, 12, 8)
	if _, err := f.svc.WeekProgress(ctx, f.user, monday); err != nil {
		t.Fatal(err)
	}
	f.tracker.finish(monday, "Monday")
	wednesday := monday.AddDate(0, 0, 2)
	wantBoard(t, board(t, f, wednesday),
		"Monday Upper A completed", "Tuesday Lower A missed", "Thursday Upper B planned", "Friday Lower B planned")

	// Dropping Friday used to erase Tuesday as well.
	if _, err := f.svc.SetWeek(ctx, f.user, wednesday, workouts.WeekChange{
		Weekdays: []string{"Thursday"},
		Assign:   map[string]workouts.SessionRef{"Thursday": {PlanID: f.upperLower.ID, DayIndex: 2}},
	}); err != nil {
		t.Fatal(err)
	}
	wantBoard(t, board(t, f, wednesday),
		"Monday Upper A completed", "Tuesday Lower A missed", "Thursday Upper B planned")

	if _, err := f.svc.MoveSession(ctx, f.user, wednesday, "Tuesday", "Saturday"); err != nil {
		t.Fatal(err)
	}
	wantBoard(t, board(t, f, wednesday),
		"Monday Upper A completed", "Tuesday Lower A moved Saturday", "Thursday Upper B planned", "Saturday Lower A planned")
	if got, err := f.svc.ActivePlan(ctx, f.user.ID); err != nil || got.ID != f.upperLower.ID {
		t.Errorf("moving a session changed the plan: %v %v", got.ID, err)
	}

	f.tracker.finish(monday, "Monday", "Thursday", "Saturday")
	next, err := f.svc.WeekProgress(ctx, f.user, monday.AddDate(0, 0, 7))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := sessions(next), []string{"Monday Lower B", "Tuesday Upper A", "Thursday Lower A", "Friday Upper B"}; !slices.Equal(got, want) {
		t.Errorf("next week = %v, want %v: Lower B is owed, Lower A is not repeated", got, want)
	}
}

func TestSkippingASessionLetsItGo(t *testing.T) {
	f := newWeekFixture(t)
	ctx := context.Background()
	monday := lisbon(t, 2026, 10, 12, 8)
	f.tracker.finish(monday, "Monday", "Tuesday", "Thursday")
	friday := monday.AddDate(0, 0, 4)

	if _, err := f.svc.SkipSession(ctx, f.user, friday, "Friday"); err != nil {
		t.Fatal(err)
	}
	wantBoard(t, board(t, f, friday),
		"Monday Upper A completed", "Tuesday Lower A completed", "Thursday Upper B completed", "Friday Lower B skipped")
	if _, _, due, _ := f.svc.DueToday(ctx, f.user, friday); due {
		t.Error("a skipped session is still due")
	}
	next, err := f.svc.WeekProgress(ctx, f.user, monday.AddDate(0, 0, 7))
	if err != nil || next.Days[0].Day.Focus != "Upper A" {
		t.Errorf("next week starts with %v (%v), want Upper A", sessions(next), err)
	}

	if _, err := f.svc.UndoSession(ctx, f.user, friday, "Friday"); err != nil {
		t.Fatal(err)
	}
	if _, _, due, _ := f.svc.DueToday(ctx, f.user, friday); !due {
		t.Error("undone, the session is due again")
	}
}

// A week whose every session was skipped is still where the rotation stands.
func TestAWeekSkippedWholeIsNotRepeated(t *testing.T) {
	f := newWeekFixture(t)
	ctx := context.Background()
	monday := lisbon(t, 2026, 10, 12, 8)
	if _, err := f.svc.SetWeek(ctx, f.user, monday, workouts.WeekChange{Weekdays: []string{"Monday", "Thursday"}}); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"Monday", "Thursday"} {
		if _, err := f.svc.SkipSession(ctx, f.user, monday, d); err != nil {
			t.Fatal(err)
		}
	}
	next, err := f.svc.WeekProgress(ctx, f.user, monday.AddDate(0, 0, 7))
	if err != nil || next.Days[0].Day.Focus != "Upper B" {
		t.Errorf("next week starts with %v (%v), want Upper B", sessions(next), err)
	}
}

func TestARefusedMoveSaysWhyAndChangesNothing(t *testing.T) {
	f := newWeekFixture(t)
	ctx := context.Background()
	monday := lisbon(t, 2026, 10, 12, 8)
	before := board(t, f, monday)

	_, err := f.svc.MoveSession(ctx, f.user, monday, "Tuesday", "Thursday")
	if !errors.Is(err, plan.ErrDayTaken) || !apperr.Is(err, apperr.ErrValidation) {
		t.Errorf("err = %v, want a validation error that says the day is taken", err)
	}
	wantBoard(t, board(t, f, monday), before...)
}

// Which day is today, and so what is missed, is the person's own.
func TestMissedFollowsThePersonsOwnDay(t *testing.T) {
	// Wednesday 14 October 2026, 05:00 UTC: still Tuesday evening in Los
	// Angeles, Wednesday in Lisbon and Auckland.
	instant := time.Date(2026, 10, 14, 5, 0, 0, 0, time.UTC)
	for zone, tuesday := range map[string]string{
		"America/Los_Angeles": workouts.StatePlanned,
		"Europe/Lisbon":       workouts.StateMissed,
		"Pacific/Auckland":    workouts.StateMissed,
	} {
		t.Run(zone, func(t *testing.T) {
			f := newWeekFixture(t)
			f.user.Timezone = zone
			wantBoard(t, board(t, f, instant),
				"Monday Upper A missed", "Tuesday Lower A "+tuesday, "Thursday Upper B planned", "Friday Lower B planned")
			if _, err := f.svc.MoveSession(context.Background(), f.user, instant, "Monday", "Tuesday"); err == nil {
				t.Error("Tuesday has its own session, and nothing should move there")
			}
		})
	}
}

// fakeSessions hands Board the sessions behind a week.
type fakeSessions struct {
	finished map[string]activity.Session
	running  string
}

func (s fakeSessions) WeekSessions(context.Context, uuid.UUID, *time.Location, time.Time) (map[string]activity.Session, string, error) {
	return s.finished, s.running, nil
}

type fakeCards map[uuid.UUID]lift.Card

func (c fakeCards) CardsFor(_ context.Context, _, ids []uuid.UUID) (map[uuid.UUID]lift.Card, error) {
	out := map[uuid.UUID]lift.Card{}
	for _, id := range ids {
		out[id] = c[id]
	}
	return out, nil
}

func TestTheBoardCarriesReceiptsAndWhatIsRunning(t *testing.T) {
	f := newWeekFixture(t)
	ctx := context.Background()
	monday := lisbon(t, 2026, 10, 12, 8)
	tuesday := monday.AddDate(0, 0, 1)
	f.tracker.finish(monday, "Monday")
	end := monday.Add(52 * time.Minute)
	done := activity.Session{ID: uuid.New(), Status: activity.StatusCompleted, StartedAt: monday, EndedAt: &end}
	f.svc.WithReceipts(
		fakeSessions{finished: map[string]activity.Session{"Monday": done}, running: "Tuesday"},
		fakeCards{done.ID: {Sets: 3, VolumeKg: 1240}},
	)

	week, err := f.svc.WeekProgress(ctx, f.user, tuesday)
	if err != nil {
		t.Fatal(err)
	}
	days, _, err := f.svc.Board(ctx, f.user, tuesday, week)
	if err != nil {
		t.Fatal(err)
	}
	want := workouts.Receipt{SessionID: done.ID, Minutes: 52, SetsDone: 3, SetsPlanned: 3, VolumeKg: 1240}
	if days[0].Receipt == nil || *days[0].Receipt != want {
		t.Errorf("Monday's receipt = %+v, want %+v", days[0].Receipt, want)
	}
	if days[1].State != workouts.StateActive || days[1].Receipt != nil {
		t.Errorf("Tuesday = %s %+v, want it under way", days[1].State, days[1].Receipt)
	}

	// This week's sessions say nothing about next week's days.
	following, err := f.svc.NextWeek(ctx, f.user, tuesday)
	if err != nil {
		t.Fatal(err)
	}
	days, _, err = f.svc.Board(ctx, f.user, tuesday, following)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range days {
		if d.State != workouts.StatePlanned {
			t.Errorf("next %s = %s, want planned", d.Weekday, d.State)
		}
	}
}

// A plan taken up on Thursday never asked for Monday, and its first week is
// week 1 whatever day it began.
func TestAPlanCountsFromTheDayItWasTakenUp(t *testing.T) {
	f := newWeekFixture(t)
	ctx := context.Background()
	now := time.Now().In(f.user.Location())
	start := activity.WeekStart(now, f.user.Location())

	week, minutes, err := f.svc.PlanFacts(ctx, f.user, f.upperLower, now)
	if err != nil || week != 1 || minutes != dumbbellIntake().SessionMinutes {
		t.Errorf("facts = week %d, %d min (%v), want week 1 and the minutes asked for", week, minutes, err)
	}
	if week, _, _ = f.svc.PlanFacts(ctx, f.user, f.upperLower, now.AddDate(0, 0, 28)); week != 5 {
		t.Errorf("four weeks on = week %d, want 5", week)
	}
	if week, _, _ = f.svc.PlanFacts(ctx, f.user, f.fullBody, now); week != 0 {
		t.Errorf("a plan not followed = week %d, want none", week)
	}

	progress, err := f.svc.WeekProgress(ctx, f.user, now)
	if err != nil {
		t.Fatal(err)
	}
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	for _, d := range progress.Days {
		if d.BeforeStart != d.Date.Before(today) {
			t.Errorf("%s (week of %s): before start = %v", d.Date.Format(time.DateOnly), start.Format(time.DateOnly), d.BeforeStart)
		}
		if d.State(now, "") == workouts.StateMissed {
			t.Errorf("%s is missed, and the plan began today", d.Weekday)
		}
	}

	// Editing the plan, or following it again, does not start it over.
	if _, err := f.svc.SetActivePlan(ctx, f.user, f.upperLower.ID); err != nil {
		t.Fatal(err)
	}
	if week, _, _ = f.svc.PlanFacts(ctx, f.user, f.upperLower, now.AddDate(0, 0, 28)); week != 5 {
		t.Errorf("after following it again = week %d, want 5", week)
	}
}

func TestDescribingAPlanChangesItsWordsOnly(t *testing.T) {
	f := newWeekFixture(t)
	ctx := context.Background()
	name, notes := "  Strength block ", ""
	got, err := f.svc.DescribePlan(ctx, f.user, f.upperLower.ID, plan.Description{
		Name: &name, Rationale: &notes, Focus: map[int]string{0: "Push"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Plan.Name != "Strength block" || got.Plan.Rationale != "" || got.Plan.Days[0].Focus != "Push" || got.Plan.Days[1].Focus != "Lower A" {
		t.Errorf("plan = %+v", got.Plan)
	}
	if got.Plan.Days[0].Exercises[0].Name != f.upperLower.Plan.Days[0].Exercises[0].Name {
		t.Error("renaming a day changed what it trains")
	}
	if _, problems, err := f.svc.PlanForDisplay(ctx, got.ID, f.user.ID); err != nil || len(problems) != 0 {
		t.Errorf("clearing the notes is not a problem with the plan: %v %v", problems, err)
	}

	empty := " "
	if _, err := f.svc.DescribePlan(ctx, f.user, got.ID, plan.Description{Name: &empty}); !apperr.Is(err, apperr.ErrValidation) {
		t.Errorf("err = %v, want a nameless plan refused", err)
	}
	if _, err := f.svc.DescribePlan(ctx, f.user, got.ID, plan.Description{Focus: map[int]string{9: "Legs"}}); !apperr.Is(err, apperr.ErrValidation) {
		t.Errorf("err = %v, want an unknown day refused", err)
	}
	if _, err := f.svc.DescribePlan(ctx, users.User{ID: uuid.New()}, got.ID, plan.Description{Name: &name}); err == nil {
		t.Error("someone else renamed this plan")
	}
}

type bodyweight struct{}

func (bodyweight) Current(context.Context, uuid.UUID) (biometrics.Biometric, error) {
	return biometrics.Biometric{WeightKg: 80, HeightCm: 180, Sex: biometrics.SexMale}, nil
}

// fourDays is an account on the four-day split, in zone, with its pool.
func fourDays(t *testing.T, zone string) (*workouts.Service, *lifts.Service, *activitysvc.Service, *workouts.PostgresRepository, users.User, workouts.StoredPlan) {
	t.Helper()
	pool := testdb.New(t)
	svc, user := newServiceOn(t, pool, &fake.Client{Handler: func(context.Context, ai.Request) (fake.Response, error) {
		return fake.Response{Text: planJSON(t, upperLower())}, nil
	}}, zone)
	sessions := activitysvc.NewService(activitysvc.NewRepository(pool), bodyweight{})
	liftSvc := lifts.NewService(lifts.NewRepository(pool), nil).WithRecaps(sessions, nil)
	svc.WithActivity(sessions).WithReceipts(sessions, liftSvc)
	intake := dumbbellIntake()
	intake.DaysPerWeek = 4
	p, err := svc.CreatePlan(context.Background(), user, intake)
	if err != nil {
		t.Fatal(err)
	}
	return svc, liftSvc, sessions, workouts.NewRepository(pool), user, p
}

// The same as the running app is wired: a session missed on Tuesday, trained
// on Saturday after moving it, with its sets logged.
func TestAMovedSessionsReceiptLandsOnItsNewDay(t *testing.T) {
	svc, liftSvc, sessions, _, user, _ := fourDays(t, "Europe/Lisbon")
	ctx := context.Background()
	saturday := lisbon(t, 2026, 10, 17, 10)

	if _, err := svc.MoveSession(ctx, user, saturday, "Tuesday", "Saturday"); err != nil {
		t.Fatal(err)
	}
	done, _, err := sessions.Import(ctx, activitysvc.ImportInput{
		UserID: user.ID, ActivityCode: "strength_training_vigorous", Source: "hevy", ExternalID: "w1",
		StartedAt: saturday, EndedAt: saturday.Add(52 * time.Minute), WeightKg: 80,
	})
	if err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		at := saturday.Add(time.Duration(i+1) * 5 * time.Minute)
		if _, err = liftSvc.Log(ctx, user, lifts.LogInput{
			ExerciseName: "Dumbbell Goblet Squat", SetNumber: i + 1, WeightKg: 20, Reps: 10, PerformedAt: &at, ActivitySessionID: &done.ID,
		}); err != nil {
			t.Fatal(err)
		}
	}

	now := saturday.Add(2 * time.Hour)
	week, err := svc.WeekProgress(ctx, user, now)
	if err != nil {
		t.Fatal(err)
	}
	days, left, err := svc.Board(ctx, user, now, week)
	if err != nil {
		t.Fatal(err)
	}
	last := days[len(days)-1]
	want := workouts.Receipt{SessionID: done.ID, Minutes: 52, SetsDone: 3, SetsPlanned: 3, VolumeKg: 600}
	if last.Weekday != "Saturday" || last.State != workouts.StateCompleted || last.Receipt == nil || *last.Receipt != want {
		t.Errorf("Saturday = %s %s %+v, want %+v", last.Weekday, last.State, last.Receipt, want)
	}
	if len(left) != 1 || left[0].State != workouts.StateMoved || left[0].Receipt != nil {
		t.Errorf("Tuesday = %+v, want it moved, without a receipt", left)
	}
}

func TestASessionUnderWayIsActive(t *testing.T) {
	svc, _, sessions, _, user, _ := fourDays(t, "Europe/Lisbon")
	ctx := context.Background()
	now := time.Now().In(user.Location())
	today := now.Weekday().String()
	week, err := svc.SetWeek(ctx, user, now, workouts.WeekChange{Weekdays: []string{today}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = sessions.Start(ctx, user.ID, "strength_training_vigorous", today); err != nil {
		t.Fatal(err)
	}
	days, _, err := svc.Board(ctx, user, now, week)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range days {
		if d.Weekday == today && d.State != workouts.StateActive {
			t.Errorf("today = %s, want active", d.State)
		}
	}
}

// The plan begins on the person's own date. Between these two zones, 25 hours
// apart, at least one is on another date than the server at any moment.
func TestAPlanBeginsOnThePersonsOwnDate(t *testing.T) {
	for _, zone := range []string{"Pacific/Kiritimati", "Pacific/Pago_Pago"} {
		t.Run(zone, func(t *testing.T) {
			_, _, _, repo, user, p := fourDays(t, zone)
			began, ok, err := repo.PlanStart(context.Background(), user.ID, p.IntakeID)
			if err != nil || !ok {
				t.Fatalf("start = %v %v", ok, err)
			}
			if got, want := began.Format(time.DateOnly), time.Now().In(user.Location()).Format(time.DateOnly); got != want {
				t.Errorf("began %s, want %s", got, want)
			}
		})
	}
}

// Skipping what was missed must not make the week look better, and moving it
// must not make it count twice.
func TestAdherenceCountsSkippedOnceAndMovedOnce(t *testing.T) {
	f := newWeekFixture(t)
	ctx := context.Background()
	monday := lisbon(t, 2026, 10, 12, 8)
	wednesday := monday.AddDate(0, 0, 2)
	planned := func() []string {
		t.Helper()
		schedule, _, err := f.svc.PlanSchedule(ctx, f.user, timerange.Between(monday, monday.AddDate(0, 0, 7)))
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, s := range schedule.For(activity.WeekStart(monday, f.user.Location())) {
			out = append(out, s.Weekday)
		}
		slices.SortFunc(out, func(a, b string) int { return plan.WeekPosition(a) - plan.WeekPosition(b) })
		return out
	}
	if _, err := f.svc.SkipSession(ctx, f.user, wednesday, "Tuesday"); err != nil {
		t.Fatal(err)
	}
	if got, want := planned(), []string{"Monday", "Tuesday", "Thursday", "Friday"}; !slices.Equal(got, want) {
		t.Errorf("after a skip, planned = %v, want %v", got, want)
	}
	if _, err := f.svc.MoveSession(ctx, f.user, wednesday, "Monday", "Saturday"); err != nil {
		t.Fatal(err)
	}
	if got, want := planned(), []string{"Tuesday", "Thursday", "Friday", "Saturday"}; !slices.Equal(got, want) {
		t.Errorf("after a move, planned = %v, want %v", got, want)
	}
}

// A skipped session whose day went to another one still counts, and is not
// done because the other one is.
func TestASkippedSessionIsNotDoneByTheOneOnItsDay(t *testing.T) {
	svc, _, sessions, _, user, _ := fourDays(t, "Europe/Lisbon")
	ctx := context.Background()
	monday := lisbon(t, 2026, 10, 12, 8)
	if _, err := svc.SkipSession(ctx, user, monday, "Thursday"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.MoveSession(ctx, user, monday, "Friday", "Thursday"); err != nil {
		t.Fatal(err)
	}
	thursday := monday.AddDate(0, 0, 3)
	if _, _, err := sessions.Import(ctx, activitysvc.ImportInput{
		UserID: user.ID, ActivityCode: "strength_training_vigorous", Source: "hevy", ExternalID: "w1",
		StartedAt: thursday, EndedAt: thursday.Add(time.Hour), WeightKg: 80,
	}); err != nil {
		t.Fatal(err)
	}

	now := thursday.Add(3 * time.Hour)
	week, err := svc.WeekProgress(ctx, user, now)
	if err != nil {
		t.Fatal(err)
	}
	days, left, err := svc.Board(ctx, user, now, week)
	if err != nil {
		t.Fatal(err)
	}
	if last := days[len(days)-1]; last.Weekday != "Thursday" || last.State != workouts.StateCompleted {
		t.Errorf("trained = %s %s, want Thursday completed", last.Weekday, last.State)
	}
	if len(left) != 2 || left[0].Weekday != "Thursday" || left[0].State != workouts.StateSkipped || left[0].Completed || left[0].Receipt != nil {
		t.Errorf("left = %+v, want Thursday's first session still skipped, without a receipt", left)
	}

	schedule, _, err := svc.PlanSchedule(ctx, user, timerange.Between(monday, monday.AddDate(0, 0, 7)))
	if err != nil {
		t.Fatal(err)
	}
	trained, err := sessions.ListBetween(ctx, user.ID, timerange.Between(monday, now))
	if err != nil {
		t.Fatal(err)
	}
	start := activity.WeekStart(monday, user.Location())
	if got := activity.PlanAdherence(schedule, trained, user.Location(), start, start.AddDate(0, 0, 7)); got.Planned != 4 || got.Done != 1 {
		t.Errorf("adherence = %d of %d, want 1 of 4", got.Done, got.Planned)
	}
}

// Looking back at a week reads what was recorded of it and records nothing.
func TestAPastWeekIsReadAsItWas(t *testing.T) {
	svc, _, sessions, repo, user, _ := fourDays(t, "Europe/Lisbon")
	ctx := context.Background()
	monday := lisbon(t, 2026, 10, 12, 8)
	if _, err := svc.WeekProgress(ctx, user, monday); err != nil {
		t.Fatal(err)
	}
	if _, _, err := sessions.Import(ctx, activitysvc.ImportInput{
		UserID: user.ID, ActivityCode: "strength_training_vigorous", Source: "hevy", ExternalID: "w1",
		StartedAt: monday, EndedAt: monday.Add(40 * time.Minute), WeightKg: 80,
	}); err != nil {
		t.Fatal(err)
	}
	// A session left running today is not one of last week's.
	if _, err := sessions.Start(ctx, user.ID, "strength_training_vigorous", "Tuesday"); err != nil {
		t.Fatal(err)
	}

	later := monday.AddDate(0, 0, 9)
	week, err := svc.WeekOf(ctx, user, later, monday.AddDate(0, 0, 2))
	if err != nil {
		t.Fatal(err)
	}
	days, _, err := svc.Board(ctx, user, later, week)
	if err != nil {
		t.Fatal(err)
	}
	states := make([]string, 0, len(days))
	for _, d := range days {
		states = append(states, d.Weekday+" "+d.State)
	}
	if want := []string{"Monday completed", "Tuesday missed", "Thursday missed", "Friday missed"}; !slices.Equal(states, want) {
		t.Errorf("last week = %q, want %q", states, want)
	}
	if len(days) > 0 && (days[0].Receipt == nil || days[0].Receipt.Minutes != 40) {
		t.Errorf("last Monday's receipt = %+v, want 40 minutes", days[0].Receipt)
	}

	for _, date := range []time.Time{monday.AddDate(0, 0, -14), monday.AddDate(0, 0, 28)} {
		week, err := svc.WeekOf(ctx, user, later, date)
		if err != nil || len(week.Days) != 0 {
			t.Errorf("%s: %d days, %v, want none", date.Format(time.DateOnly), len(week.Days), err)
		}
		if _, recorded, err := repo.GetWeek(ctx, user.ID, activity.WeekStart(date, user.Location())); err != nil || recorded {
			t.Errorf("%s: reading it recorded a week (%v)", date.Format(time.DateOnly), err)
		}
	}
}

// FreeDays offers a day exactly when MoveSession takes it.
func TestFreeDaysAreTheOnesAMoveAccepts(t *testing.T) {
	f := newWeekFixture(t)
	ctx := context.Background()
	monday := lisbon(t, 2026, 10, 12, 8)
	if _, err := f.svc.WeekProgress(ctx, f.user, monday); err != nil {
		t.Fatal(err)
	}
	f.tracker.finish(monday, "Monday")
	wednesday := monday.AddDate(0, 0, 2)
	week, err := f.svc.WeekProgress(ctx, f.user, wednesday)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := week.FreeDays("Tuesday", wednesday), []string{"Wednesday", "Saturday", "Sunday"}; !slices.Equal(got, want) {
		t.Errorf("free days = %q, want %q", got, want)
	}
	if got := week.FreeDays("Monday", wednesday); len(got) != 0 {
		t.Errorf("a trained session was offered %q", got)
	}
	for i := range 7 {
		to := monday.AddDate(0, 0, i).Weekday().String()
		_, err := f.svc.MoveSession(ctx, f.user, wednesday, "Tuesday", to)
		if offered := slices.Contains(week.FreeDays("Tuesday", wednesday), to); offered != (err == nil) {
			t.Errorf("%s: offered %v, move says %v", to, offered, err)
		}
		if err == nil {
			if _, err = f.svc.UndoSession(ctx, f.user, wednesday, "Tuesday"); err != nil {
				t.Fatal(err)
			}
		}
	}
}
