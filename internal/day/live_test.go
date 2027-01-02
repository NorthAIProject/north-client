package day_test

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/NorthAIProject/north-client/internal/activity"
	"github.com/NorthAIProject/north-client/internal/ai"
	"github.com/NorthAIProject/north-client/internal/ai/fake"
	"github.com/NorthAIProject/north-client/internal/biometrics"
	"github.com/NorthAIProject/north-client/internal/checkins"
	"github.com/NorthAIProject/north-client/internal/day"
	"github.com/NorthAIProject/north-client/internal/goals"
	"github.com/NorthAIProject/north-client/internal/habits"
	"github.com/NorthAIProject/north-client/internal/health"
	"github.com/NorthAIProject/north-client/internal/hydration"
	"github.com/NorthAIProject/north-client/internal/lifts"
	"github.com/NorthAIProject/north-client/internal/reports"
	"github.com/NorthAIProject/north-client/internal/shared/database/testdb"
	"github.com/NorthAIProject/north-client/internal/sleep"
	"github.com/NorthAIProject/north-client/internal/users"
	"github.com/NorthAIProject/north-client/internal/workouts"
)

type bodyweight struct{}

func (bodyweight) Current(context.Context, uuid.UUID) (biometrics.Biometric, error) {
	return biometrics.Biometric{WeightKg: 80, HeightCm: 180, Sex: biometrics.SexMale}, nil
}

// liveFixture is an account in one zone following a four-day split, wired as
// the running API is, on a clock the test moves.
type liveFixture struct {
	t        *testing.T
	user     users.User
	now      time.Time
	pool     *pgxpool.Pool
	svc      *day.Service
	training *workouts.Service
	sessions *activity.Service
	checkins *checkins.PostgresRepository
	habits   *habits.PostgresRepository
	water    *hydration.PostgresRepository
	nights   *sleep.PostgresRepository
	reports  *reports.PostgresRepository
	health   *health.Service
}

func newLive(t *testing.T, zone string) *liveFixture {
	t.Helper()
	pool := testdb.New(t)
	ctx := context.Background()
	user, err := users.NewService(users.NewRepository(pool)).Register(ctx, users.Registration{
		Email: "live@north.test", PasswordHash: "$2a$12$notarealhashbutthatisfineheretestonly", DisplayName: "Test", Timezone: zone,
	})
	if err != nil {
		t.Fatal(err)
	}
	split := workouts.Plan{Name: "Upper/Lower", Rationale: "Each muscle twice a week.", WeeksTotal: 8}
	for _, d := range [][3]string{
		{"Monday", "Upper A", "Dumbbell Bench Press"},
		{"Tuesday", "Lower A", "Dumbbell Goblet Squat"},
		{"Thursday", "Upper B", "Dumbbell Row"},
		{"Friday", "Lower B", "Dumbbell Romanian Deadlift"},
	} {
		split.Days = append(split.Days, workouts.PlanDay{Weekday: d[0], Focus: d[1], Exercises: []workouts.Exercise{
			{Name: d[2], Sets: 3, Reps: "8-12", RestSeconds: 90, Equipment: "dumbbell"},
		}})
	}
	client := &fake.Client{Handler: func(context.Context, ai.Request) (fake.Response, error) {
		body, marshalErr := json.Marshal(split)
		return fake.Response{Text: string(body)}, marshalErr
	}}
	registry := ai.NewRegistry()
	registry.Register(client)

	f := &liveFixture{
		t: t, user: user, pool: pool,
		sessions: activity.NewService(activity.NewRepository(pool), bodyweight{}),
		checkins: checkins.NewRepository(pool), habits: habits.NewRepository(pool), water: hydration.NewRepository(pool),
		nights: sleep.NewRepository(pool), reports: reports.NewRepository(pool), health: health.NewService(health.NewRepository(pool)),
	}
	f.training = workouts.NewService(workouts.Options{
		Repository: workouts.NewRepository(pool), Model: "test-model",
		Runner: ai.NewRunner(registry, ai.NewChainSet([]string{client.Name()}, nil)),
	}).WithActivity(f.sessions).WithReceipts(f.sessions, lifts.NewService(lifts.NewRepository(pool), nil).WithRecaps(f.sessions, nil))
	if _, err = f.training.CreatePlan(ctx, user, workouts.Intake{
		Goal: "general strength", Experience: "beginner", DaysPerWeek: 4, SessionMinutes: 45, Equipment: []string{"dumbbell"},
	}); err != nil {
		t.Fatal(err)
	}
	// The plan is followed from a date before the weeks under test.
	if _, err = pool.Exec(ctx, `UPDATE workout_active_plans SET started_on = '2026-09-01'`); err != nil {
		t.Fatal(err)
	}
	goalSvc := goals.NewService(goals.NewRepository(pool))
	if _, err = goalSvc.Create(ctx, user.ID, goals.Input{Title: "Back to 97 kg", Category: "fitness"}); err != nil {
		t.Fatal(err)
	}
	f.svc = day.NewService(day.Options{
		Rules: day.NewRepository(pool), Hydration: hydration.NewService(f.water), Sleep: sleep.NewService(f.nights),
		Health: f.health, Activity: f.sessions, Training: f.training, Goals: goalSvc,
		CheckInLog: checkins.NewService(f.checkins, nil), Habits: habits.NewService(f.habits),
		Now: func() time.Time { return f.now },
	}).WithBriefings(briefings{f.reports})
	return f
}

// briefings reads through the real repository, whose dates are the thing at
// stake.
type briefings struct{ repo *reports.PostgresRepository }

func (b briefings) LatestBriefing(ctx context.Context, userID uuid.UUID) (reports.Report, error) {
	return b.repo.LatestReady(ctx, userID, reports.KindDaily)
}

func (f *liveFixture) at(month time.Month, dayOfMonth, hour, minute int) time.Time {
	return time.Date(2026, month, dayOfMonth, hour, minute, 0, 0, f.user.Location())
}

func (f *liveFixture) on(date time.Time) day.Live {
	f.t.Helper()
	live, err := f.svc.LoadLive(context.Background(), f.user, date, f.now)
	if err != nil {
		f.t.Fatal(err)
	}
	return live
}

func (f *liveFixture) train(start time.Time) {
	f.t.Helper()
	if _, _, err := f.sessions.Import(context.Background(), activity.ImportInput{
		UserID: f.user.ID, ActivityCode: "strength_training_vigorous", Source: "hevy", ExternalID: start.String(),
		StartedAt: start, EndedAt: start.Add(50 * time.Minute), WeightKg: 80,
	}); err != nil {
		f.t.Fatal(err)
	}
}

// begin leaves a session for weekday running since start. The database stamps
// the start itself, so it is set back.
func (f *liveFixture) begin(start time.Time, weekday string) {
	f.t.Helper()
	ctx := context.Background()
	open, err := f.sessions.Start(ctx, f.user.ID, "strength_training_vigorous", weekday)
	if err != nil {
		f.t.Fatal(err)
	}
	if _, err = f.pool.Exec(ctx, `UPDATE activity_sessions SET started_at = $1 WHERE id = $2`, start, open.ID); err != nil {
		f.t.Fatal(err)
	}
}

// zones sit on both sides of UTC and of each other's date.
var zones = []string{"America/Los_Angeles", "Pacific/Pago_Pago", "Europe/Lisbon", "Pacific/Auckland"}

// Everything about a date is filed under the person's own date, a minute
// after their midnight and a minute before the next.
func TestTheLiveDayKeepsToThePersonsOwnDate(t *testing.T) {
	t.Parallel()
	for _, zone := range zones {
		t.Run(zone, func(t *testing.T) {
			t.Parallel()
			f := newLive(t, zone)
			ctx := context.Background()
			today := f.at(10, 16, 0, 0) // a Friday
			f.now = today.Add(time.Minute)

			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			_, err := f.checkins.Upsert(ctx, f.user.ID, checkins.Write{LocalDate: today, Mood: 4, Energy: 3, Source: "ios"})
			must(err)
			_, err = f.water.Create(ctx, f.user.ID, today, 250)
			must(err)
			_, err = f.nights.Upsert(ctx, f.user.ID, today, sleep.Log{DurationMinutes: 420})
			must(err)
			stretch, err := f.habits.Create(ctx, f.user.ID, "Stretch", "health", []time.Weekday{time.Friday})
			must(err)
			must(f.habits.Complete(ctx, stretch.ID, f.user.ID, today))
			rep, err := f.reports.Create(ctx, f.user.ID, reports.DayContaining(f.now, f.user.Location()), reports.KindDaily)
			must(err)
			_, err = f.reports.SaveGenerated(ctx, rep.ID, f.user.ID, "Good morning.")
			must(err)

			for _, now := range []time.Time{today.Add(time.Minute), today.AddDate(0, 0, 1).Add(-time.Minute)} {
				f.now = now
				live := f.on(now)
				if !live.IsToday || live.CheckIn == nil || live.CheckIn.Mood != 4 || live.Water.TotalML != 250 ||
					live.Sleep == nil || live.Sleep.TotalMinutes != 420 || live.Streak != 1 {
					t.Errorf("at %s: check-in %+v, water %+v, sleep %+v, streak %d", now, live.CheckIn, live.Water, live.Sleep, live.Streak)
				}
				if live.Briefing == nil || live.Briefing.ID != rep.ID {
					t.Errorf("at %s: this morning's briefing is missing", now)
				}
				if live.Workout.State != workouts.StatePlanned || live.Workout.Session.Label != "Lower B" || live.Workout.Minutes != 45 {
					t.Errorf("at %s: workout %+v", now, live.Workout)
				}
				if live.Goal == nil || live.Goal.Title != "Back to 97 kg" {
					t.Errorf("at %s: goal %+v", now, live.Goal)
				}
			}

			yesterday := f.on(today.AddDate(0, 0, -1))
			if yesterday.IsToday || yesterday.CheckIn != nil || yesterday.Water.TotalML != 0 || yesterday.Sleep != nil ||
				yesterday.Briefing != nil || len(yesterday.Habits) != 0 {
				t.Errorf("yesterday shows today's logs: %+v", yesterday)
			}
			if yesterday.Workout.State != workouts.StateMissed || yesterday.Workout.Session.Label != "Upper B" {
				t.Errorf("yesterday's workout = %+v, want Upper B missed", yesterday.Workout)
			}

			f.now = today.AddDate(0, 0, 1).Add(time.Minute)
			if live := f.on(f.now); live.Briefing != nil {
				t.Error("the day after still shows yesterday's briefing")
			}
			if live := f.on(today); live.CheckIn == nil || live.Water.TotalML != 250 || live.Summary(ctx) != "" {
				t.Errorf("looking back a day: %+v", live)
			}
		})
	}
}

func TestTheWorkoutOnAnyDate(t *testing.T) {
	t.Parallel()
	f := newLive(t, "Europe/Lisbon")
	ctx := context.Background()

	// Last week: Monday trained, Tuesday moved to Saturday and trained there,
	// Thursday skipped, Friday missed.
	f.now = f.at(10, 5, 8, 0)
	f.on(f.now)
	f.train(f.at(10, 5, 9, 0))
	f.now = f.at(10, 7, 8, 0)
	if _, err := f.training.MoveSession(ctx, f.user, f.now, "Tuesday", "Saturday"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.training.SkipSession(ctx, f.user, f.now, "Thursday"); err != nil {
		t.Fatal(err)
	}
	f.train(f.at(10, 10, 9, 0))

	f.now = f.at(10, 12, 12, 0) // the Monday after
	for _, c := range []struct {
		day          int
		state, label string
	}{
		{5, workouts.StateCompleted, "Upper A"},
		{6, workouts.StateMoved, "Lower A"},
		{7, day.WorkoutRest, ""},
		{8, workouts.StateSkipped, "Upper B"},
		{9, workouts.StateMissed, "Lower B"},
		{10, workouts.StateCompleted, "Lower A"},
		{11, day.WorkoutRest, ""},
		{12, workouts.StatePlanned, "Lower B"},
		{19, workouts.StatePlanned, ""}, // next week, whatever it holds
	} {
		live := f.on(f.at(10, c.day, 0, 0))
		label := ""
		if live.Workout.Session != nil {
			label = live.Workout.Session.Label
		}
		if live.Workout.State != c.state || (c.label != "" && label != c.label) {
			t.Errorf("October %d = %s %q, want %s %q", c.day, live.Workout.State, label, c.state, c.label)
		}
		if c.day < 12 && (live.SessionsDone != 2 || live.SessionsPlanned != 4) {
			t.Errorf("October %d: week is %d of %d, want 2 of 4", c.day, live.SessionsDone, live.SessionsPlanned)
		}
	}
	saturday := f.on(f.at(10, 10, 0, 0))
	if r := saturday.Workout.Session.Receipt; r == nil || r.Minutes != 50 || saturday.Workout.MovedFrom != "Tuesday" {
		t.Errorf("last Saturday = %+v from %q, want its 50 minutes, moved from Tuesday", r, saturday.Workout.MovedFrom)
	}
	// Weeks nobody recorded, and weeks not planned yet, have no answer.
	for _, date := range []time.Time{f.at(9, 21, 0, 0), f.at(10, 26, 0, 0)} {
		if live := f.on(date); live.Workout.State != day.WorkoutNone || live.Workout.Session != nil {
			t.Errorf("%s = %+v, want none", date.Format(time.DateOnly), live.Workout)
		}
	}
}

// What the coach is asked to do has to be something the week allows.
func TestTheSuggestedMoveIsAccepted(t *testing.T) {
	t.Parallel()
	f := newLive(t, "Europe/Lisbon")
	ctx := context.Background()
	f.now = f.at(10, 12, 8, 0)
	f.on(f.now)

	suggested := 0
	for range 4 {
		for d := 13; d <= 18; d++ {
			f.now = f.at(10, d, 9, 0)
			live := f.on(f.now)
			if live.Missed == nil {
				continue
			}
			suggested++
			want := "Move missed " + live.Missed.Label + " to " + live.Missed.To.Weekday().String()
			if prompts := live.CoachPrompts(ctx); prompts[0] != want {
				t.Errorf("prompts = %q, want %q first", prompts, want)
			}
			week, err := f.training.WeekProgress(ctx, f.user, f.now)
			if err != nil {
				t.Fatal(err)
			}
			from := slices.IndexFunc(week.Days, func(w workouts.WeekDay) bool { return w.Label == live.Missed.Label && !w.Completed })
			if _, err = f.training.MoveSession(ctx, f.user, f.now, week.Days[from].Weekday, live.Missed.To.Weekday().String()); err != nil {
				t.Errorf("October %d: %q was refused: %v", d, want, err)
			}
		}
	}
	if suggested < 3 {
		t.Errorf("only %d moves were suggested; the test proves little", suggested)
	}
}

// Both endpoints answer for the same date, so they have to agree.
func TestTheSnapshotAgreesWithMyDay(t *testing.T) {
	t.Parallel()
	f := newLive(t, "America/Los_Angeles")
	ctx := context.Background()
	today := f.at(10, 16, 0, 0)
	f.now = today.Add(20 * time.Hour)
	next := today.AddDate(0, 0, 1)
	if _, err := f.water.Create(ctx, f.user.ID, today, 500); err != nil {
		t.Fatal(err)
	}
	f.train(today.Add(9 * time.Hour))
	if _, err := f.health.Ingest(ctx, f.user.ID, "apple_health", []health.Reading{
		{Metric: "dietary_water", Value: 250, Unit: "ml", StartedAt: today, EndedAt: &next},
		{Metric: "dietary_energy", Value: 640, Unit: "kcal", StartedAt: today, EndedAt: &next},
	}); err != nil {
		t.Fatal(err)
	}

	myDay, err := f.svc.Load(ctx, f.user, today)
	if err != nil {
		t.Fatal(err)
	}
	live := f.on(today)
	if live.Food != myDay.Food || live.Water != myDay.Water || live.Finished.Minutes != myDay.Workouts.Minutes || live.Finished.Count != 1 {
		t.Errorf("snapshot %+v %+v %+v\nmy day   %+v %+v %+v", live.Food, live.Water, live.Finished, myDay.Food, myDay.Water, myDay.Workouts)
	}
	if live.Water.TotalML != 750 || live.Food.Calories != 640 || !live.Food.Logged() {
		t.Errorf("Apple Health is missing: %+v %+v", live.Water, live.Food)
	}
	// The Meals page adds the same synced food, asked at any time of the day.
	if synced, err := f.svc.SyncedFood(ctx, f.user.ID, f.now); err != nil || synced.Calories != 640 {
		t.Errorf("synced food = %+v, %v", synced, err)
	}
	if got := live.Summary(ctx); !strings.HasPrefix(got, "Lower B done.") || strings.Contains(got, "meals") || strings.Contains(got, "water") {
		t.Errorf("summary = %q", got)
	}
}

// In these zones the clocks skip midnight itself, so one Sunday starts at
// 01:00. Its session, its logs and its neighbours still keep to their dates.
func TestADayWithNoMidnightIsStillItsOwnDay(t *testing.T) {
	t.Parallel()
	for zone, sunday := range map[string]string{"Atlantic/Azores": "2026-03-29", "America/Santiago": "2026-09-06"} {
		t.Run(zone, func(t *testing.T) {
			t.Parallel()
			f := newLive(t, zone)
			ctx := context.Background()
			loc := f.user.Location()
			noon, err := time.ParseInLocation("2006-01-02 15:04", sunday+" 12:00", loc)
			if err != nil {
				t.Fatal(err)
			}
			f.now = noon.AddDate(0, 0, -3) // Thursday
			week, err := f.training.SetWeek(ctx, f.user, f.now, workouts.WeekChange{Weekdays: []string{"Thursday", "Sunday"}})
			if err != nil {
				t.Fatal(err)
			}
			if got := week.FreeDays("Thursday", f.now); !slices.Equal(got, []string{"Friday", "Saturday"}) {
				t.Errorf("free days = %q", got)
			}
			for i, ml := range map[int]int{-1: 100, 0: 200, 1: 300} {
				if _, err = f.water.Create(ctx, f.user.ID, noon.AddDate(0, 0, i), ml); err != nil {
					t.Fatal(err)
				}
			}
			f.now = noon
			for i, want := range map[int]int{-1: 100, 0: 200, 1: 300} {
				date := day.ParseDate(noon.AddDate(0, 0, i).Format(time.DateOnly), loc, f.now)
				live := f.on(date)
				if live.Date.Format(time.DateOnly) != noon.AddDate(0, 0, i).Format(time.DateOnly) || live.Water.TotalML != want || live.IsToday != (i == 0) {
					t.Errorf("%+d: date %s, water %d, today %v; want %d ml", i, live.Date, live.Water.TotalML, live.IsToday, want)
				}
				if i == 0 && (live.Workout.State != workouts.StatePlanned || live.Workout.Session.Date.Format(time.DateOnly) != sunday) {
					t.Errorf("Sunday's workout = %+v, want it planned", live.Workout)
				}
			}
			f.train(noon.Add(time.Hour))
			f.now = noon.Add(3 * time.Hour)
			if live := f.on(f.now); live.Workout.State != workouts.StateCompleted {
				t.Errorf("after training, Sunday = %s", live.Workout.State)
			}
		})
	}
}

// A workout that runs past midnight is the evening's, in the training week
// and in the day's own list alike.
func TestAWorkoutPastMidnightBelongsToTheDayItBegan(t *testing.T) {
	t.Parallel()
	f := newLive(t, "Europe/Lisbon")
	f.now = f.at(10, 13, 9, 0)
	f.train(f.at(10, 12, 23, 30))
	monday, tuesday := f.on(f.at(10, 12, 0, 0)), f.on(f.now)
	if monday.Workout.State != workouts.StateCompleted || monday.Finished.Count != 1 || monday.Finished.Minutes != 50 {
		t.Errorf("Monday = %s, finished %+v", monday.Workout.State, monday.Finished)
	}
	if tuesday.Workout.State != workouts.StatePlanned || tuesday.Finished.Count != 0 {
		t.Errorf("Tuesday = %s, finished %+v", tuesday.Workout.State, tuesday.Finished)
	}
}

// A session under way is never hidden, whichever day or week it is for.
func TestASessionUnderWayShows(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("started a day early", func(t *testing.T) {
		t.Parallel()
		f := newLive(t, "Europe/Lisbon")
		f.now = f.at(10, 14, 18, 0) // a Wednesday off
		f.begin(f.now, "Thursday")
		f.now = f.now.Add(10 * time.Minute)
		if got := f.on(f.now).Summary(ctx); got != "Upper B is under way." {
			t.Errorf("summary = %q", got)
		}
	})

	t.Run("from Sunday night into Monday", func(t *testing.T) {
		t.Parallel()
		f := newLive(t, "Europe/Lisbon")
		f.now = f.at(10, 15, 9, 0)
		if _, err := f.training.SetWeek(ctx, f.user, f.now, workouts.WeekChange{Weekdays: []string{"Sunday"}}); err != nil {
			t.Fatal(err)
		}
		f.now = f.at(10, 18, 23, 30)
		f.begin(f.now, "Sunday")
		f.now = f.at(10, 19, 0, 10)
		if live := f.on(f.at(10, 18, 0, 0)); live.Workout.State != workouts.StateActive {
			t.Errorf("Sunday = %s, want active", live.Workout.State)
		}
		if live := f.on(f.now); live.Workout.State == workouts.StateActive {
			t.Error("Sunday's session shows on Monday's own plan")
		}
	})
}
