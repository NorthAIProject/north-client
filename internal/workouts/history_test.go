package workouts_test

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/NorthAIProject/north-client/internal/shared/database/testdb"
	apperr "github.com/NorthAIProject/north-client/internal/shared/errors"
	"github.com/NorthAIProject/north-client/internal/shared/timerange"
	"github.com/NorthAIProject/north-client/internal/users"
	"github.com/NorthAIProject/north-client/internal/workouts"
)

// deloadIn is a weekly review that chose a deload for one week.
type deloadIn struct{ week time.Time }

func (d deloadIn) VolumeFor(_ context.Context, _ users.User, at time.Time) (workouts.Volume, error) {
	if !at.Before(d.week) && at.Before(d.week.AddDate(0, 0, 7)) {
		return workouts.VolumeDeload, nil
	}
	return workouts.VolumeHold, nil
}

// history is an account whose Upper/Lower plan was written on 1 October
// 2026 and edited on the 21st, when Monday's bench went from 3 sets to 5.
type history struct {
	pool   *pgxpool.Pool
	repo   *workouts.PostgresRepository
	svc    *workouts.Service
	user   users.User
	intake uuid.UUID
	first  workouts.StoredPlan
	edited workouts.StoredPlan
}

func newHistory(t *testing.T) history {
	t.Helper()
	ctx := context.Background()
	pool := testdb.New(t)
	user, err := users.NewService(users.NewRepository(pool)).Register(ctx, users.Registration{
		Email: "history@north.test", PasswordHash: "$2a$12$notarealhashbutthatisfineheretestonly",
		DisplayName: "Ana", Timezone: "Europe/Lisbon",
	})
	if err != nil {
		t.Fatal(err)
	}
	repo := workouts.NewRepository(pool)
	intake, err := repo.CreateIntake(ctx, user.ID, dumbbellIntake())
	if err != nil {
		t.Fatal(err)
	}
	written := func(p workouts.StoredPlan, at time.Time) workouts.StoredPlan {
		t.Helper()
		stored, err := repo.CreatePlan(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		// created_at defaults to now; a history needs it in the past.
		if _, err := pool.Exec(ctx, `UPDATE workout_plans SET created_at = $2 WHERE id = $1`, stored.ID, at); err != nil {
			t.Fatal(err)
		}
		stored.CreatedAt = at
		return stored
	}
	first := written(workouts.StoredPlan{UserID: user.ID, IntakeID: intake.ID, Plan: upperLower(), Model: "m", Provider: "p"},
		lisbon(t, 2026, 10, 1, 9))
	changed := upperLower()
	changed.Days = append([]workouts.PlanDay(nil), changed.Days...)
	changed.Days[0].Exercises = []workouts.Exercise{{Name: "Dumbbell Bench Press", Sets: 5, Reps: "8-12", RestSeconds: 90, Equipment: "dumbbell"}}
	edited := written(workouts.StoredPlan{
		UserID: user.ID, IntakeID: intake.ID, Plan: changed, Model: "m", Provider: "p",
		Source: workouts.SourceEdited, EditedFrom: &first.ID,
	}, lisbon(t, 2026, 10, 21, 12))
	if err := repo.SetActivePlan(ctx, user.ID, intake.ID, time.Now()); err != nil {
		t.Fatal(err)
	}
	svc := workouts.NewService(workouts.Options{Repository: repo}).WithVolume(deloadIn{week: lisbon(t, 2026, 10, 19, 0)})
	return history{pool: pool, repo: repo, svc: svc, user: user, intake: intake.ID, first: first, edited: edited}
}

func (h history) recordedWeeks(t *testing.T) int {
	t.Helper()
	var n int
	if err := h.pool.QueryRow(context.Background(), `SELECT count(*) FROM workout_weeks WHERE user_id = $1`, h.user.ID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestPlanForIntakeAsOfIsTheVersionInForceThen(t *testing.T) {
	h := newHistory(t)
	ctx := context.Background()

	cases := []struct {
		name string
		at   time.Time
		want uuid.UUID
	}{
		{"between the two versions", lisbon(t, 2026, 10, 15, 12), h.first.ID},
		{"the moment the first was written", h.first.CreatedAt, h.first.ID},
		{"just before the edit", h.edited.CreatedAt.Add(-time.Second), h.first.ID},
		{"the moment of the edit", h.edited.CreatedAt, h.edited.ID},
		{"long after", lisbon(t, 2027, 1, 1, 0), h.edited.ID},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := h.repo.PlanForIntakeAsOf(ctx, h.user.ID, h.intake, tc.at)
			if err != nil {
				t.Fatal(err)
			}
			if got.ID != tc.want {
				t.Errorf("got the version written %s", got.CreatedAt)
			}
		})
	}

	if _, err := h.repo.PlanForIntakeAsOf(ctx, h.user.ID, h.intake, h.first.CreatedAt.Add(-time.Second)); !apperr.Is(err, apperr.ErrNotFound) {
		t.Errorf("before the first version: %v, want not found", err)
	}
	if _, err := h.repo.PlanForIntakeAsOf(ctx, uuid.New(), h.intake, lisbon(t, 2027, 1, 1, 0)); !apperr.Is(err, apperr.ErrNotFound) {
		t.Errorf("somebody else's plan: %v, want not found", err)
	}

	versions, err := h.svc.PlanVersions(ctx, h.user.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(versions) != 2 || versions[0].ID != h.first.ID || versions[1].ID != h.edited.ID {
		t.Fatalf("versions = %+v, want the first then the edit", versions)
	}
	if versions[0].Source != workouts.SourceAI || versions[0].EditedFrom != nil ||
		versions[1].Source != workouts.SourceEdited || versions[1].EditedFrom == nil || *versions[1].EditedFrom != h.first.ID {
		t.Errorf("provenance = %+v", versions)
	}
	if !versions[0].CreatedAt.Equal(h.first.CreatedAt) || versions[1].Name != "Upper/Lower" {
		t.Errorf("versions = %+v", versions)
	}
}

func TestPastWeeksAreReadAsPlannedThenAndRecordNothing(t *testing.T) {
	h := newHistory(t)
	ctx := context.Background()
	// A week somebody cut to one day, recorded while it ran.
	if err := h.repo.UpsertWeek(ctx, h.user.ID, workouts.StoredWeek{
		Start:  lisbon(t, 2026, 10, 12, 0),
		Slots:  []workouts.Slot{{Weekday: "Wednesday", IntakeID: h.intake, DayIndex: 0}},
		Custom: true,
	}); err != nil {
		t.Fatal(err)
	}

	since, until := lisbon(t, 2026, 10, 5, 0), lisbon(t, 2026, 11, 2, 0)
	now := lisbon(t, 2026, 10, 30, 12) // Friday of the last week
	weeks, ok, err := h.svc.PlannedWeeks(ctx, h.user, since, until, now)
	if err != nil || !ok {
		t.Fatalf("planned weeks: %v %v", ok, err)
	}
	if len(weeks) != 4 {
		t.Fatalf("got %d weeks, want 4", len(weeks))
	}

	// sets is the week as weekday:sets-of-its-one-exercise.
	sets := func(w workouts.PlannedWeek) map[string]int {
		out := map[string]int{}
		for _, d := range w.Days {
			out[d.Weekday] = d.Day.Exercises[0].Sets
		}
		return out
	}
	want := []struct {
		start    time.Time
		recorded bool
		volume   workouts.Volume
		plan     uuid.UUID
		sets     map[string]int
	}{
		// Never opened: the plan's usual week, as first written.
		{since, false, workouts.VolumeHold, h.first.ID, map[string]int{"Monday": 3, "Tuesday": 3, "Thursday": 3, "Friday": 3}},
		// As somebody set it.
		{lisbon(t, 2026, 10, 12, 0), true, workouts.VolumeHold, h.first.ID, map[string]int{"Wednesday": 3}},
		// Edited on the Wednesday, so the week ended on the edited plan; and
		// a deload: 5 sets become 3, 3 become 2.
		{lisbon(t, 2026, 10, 19, 0), false, workouts.VolumeDeload, h.edited.ID, map[string]int{"Monday": 3, "Tuesday": 2, "Thursday": 2, "Friday": 2}},
		// Still running: read as of now.
		{lisbon(t, 2026, 10, 26, 0), false, workouts.VolumeHold, h.edited.ID, map[string]int{"Monday": 5, "Tuesday": 3, "Thursday": 3, "Friday": 3}},
	}
	for i, w := range want {
		got := weeks[i]
		if !got.Start.Equal(w.start) || got.Recorded != w.recorded || got.Volume != w.volume {
			t.Errorf("week %d = %s recorded %v volume %q", i, got.Start, got.Recorded, got.Volume)
		}
		if !reflect.DeepEqual(sets(got), w.sets) {
			t.Errorf("week %d sets = %v, want %v", i, sets(got), w.sets)
		}
		for _, d := range got.Days {
			if d.PlanID != w.plan {
				t.Errorf("week %d %s is read from the wrong version", i, d.Weekday)
			}
			if d.Date.Weekday().String() != d.Weekday || d.Date.Before(got.Start) || !d.Date.Before(got.Start.AddDate(0, 0, 7)) {
				t.Errorf("week %d %s is dated %s", i, d.Weekday, d.Date)
			}
		}
	}

	rg := timerange.Between(since, until)
	quiet, ok, err := h.svc.RecordedSchedule(ctx, h.user, rg)
	if err != nil || !ok {
		t.Fatalf("recorded schedule: %v %v", ok, err)
	}
	if len(quiet.Default) != 4 || len(quiet.Weeks) != 1 || len(quiet.Weeks["2026-10-12"]) != 1 {
		t.Fatalf("schedule = %+v", quiet)
	}
	recorded, err := h.svc.RecordedWeeks(ctx, h.user.ID, since, until)
	if err != nil || len(recorded) != 1 || len(recorded[0].Slots) != 1 {
		t.Fatalf("recorded weeks = %+v %v", recorded, err)
	}
	if n := h.recordedWeeks(t); n != 1 {
		t.Fatalf("reading history recorded %d weeks; it must write nothing", n-1)
	}

	// The schedule the insights page counts by is the same one; it differs
	// only in recording the week it is asked in.
	loud, ok, err := h.svc.PlanSchedule(ctx, h.user, rg)
	if err != nil || !ok {
		t.Fatalf("plan schedule: %v %v", ok, err)
	}
	if !reflect.DeepEqual(loud, quiet) {
		t.Errorf("PlanSchedule = %+v, RecordedSchedule = %+v", loud, quiet)
	}
	if n := h.recordedWeeks(t); n != 2 {
		t.Errorf("PlanSchedule recorded %d weeks, want this one added", n-1)
	}
}

func TestPastWeeksWithoutAPlan(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	user, err := users.NewService(users.NewRepository(pool)).Register(ctx, users.Registration{
		Email: "noplan@north.test", PasswordHash: "$2a$12$notarealhashbutthatisfineheretestonly", DisplayName: "Rui", Timezone: "UTC",
	})
	if err != nil {
		t.Fatal(err)
	}
	svc := workouts.NewService(workouts.Options{Repository: workouts.NewRepository(pool)})
	now := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	if weeks, ok, err := svc.PlannedWeeks(ctx, user, now.AddDate(0, 0, -28), now, now); err != nil || ok || weeks != nil {
		t.Errorf("planned weeks = %v %v %v, want none", weeks, ok, err)
	}
	if _, ok, err := svc.RecordedSchedule(ctx, user, timerange.Between(now.AddDate(0, 0, -28), now)); err != nil || ok {
		t.Errorf("schedule = %v %v, want none", ok, err)
	}
	if versions, err := svc.PlanVersions(ctx, user.ID); err != nil || len(versions) != 0 {
		t.Errorf("versions = %v %v", versions, err)
	}
}
