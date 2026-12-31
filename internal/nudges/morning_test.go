package nudges_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/NorthAIProject/north-client/internal/goals"
	"github.com/NorthAIProject/north-client/internal/nudges"
	"github.com/NorthAIProject/north-client/internal/progresschecks/progresscheck"
	"github.com/NorthAIProject/north-client/internal/shared/database/testdb"
)

// Notes that fall due on a day, not at a time, wait for the person's morning.
// The sweep runs every hour, so without that they went out at local midnight.
func TestNotesDueOnADayWaitForTheMorning(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	// Relative to today, because a goal cannot be created with a past date.
	y, m, d := time.Now().UTC().Date()
	day := time.Date(y, m, d+1, 0, 0, 0, 0, time.UTC)
	user := mustOnboard(t, pool, seedUser(t, pool, "no-midnight@north.test"), day.AddDate(0, 0, -16).Add(9*time.Hour))
	writeCheckIn(t, pool, user.ID, day.AddDate(0, 0, -1))
	if _, err := goals.NewService(goals.NewRepository(pool)).Create(ctx, user.ID, goals.Input{
		Title:      "Run a 10K",
		Category:   goals.CategoryFitness,
		TargetDate: day.AddDate(0, 0, 3),
	}); err != nil {
		t.Fatal(err)
	}

	kindsAt := func(hour, minute int) []string {
		t.Helper()
		now := time.Date(day.Year(), day.Month(), day.Day(), hour, minute, 0, 0, user.Location())
		svc := evalService(pool, now).
			WithWeek(&stubWeek{count: 4}).
			WithSchedules(stubSchedule{enabled: true, every: 14, reminder: 2}).
			WithProgressChecks(&fakeProgress{due: true, sched: progresscheck.Schedule{
				Cadence: progresscheck.Weekly, NextDueOn: day,
			}})
		if _, err := svc.Evaluate(ctx, user); err != nil {
			t.Fatal(err)
		}
		list, err := svc.ListOpen(ctx, user.ID, 20)
		if err != nil {
			t.Fatal(err)
		}
		var kinds []string
		for _, n := range list {
			kinds = append(kinds, n.Kind)
		}
		return kinds
	}

	for _, at := range [][2]int{{0, 0}, {5, 59}} {
		if got := kindsAt(at[0], at[1]); len(got) != 0 {
			t.Fatalf("at %02d:%02d raised %v, want nothing before six", at[0], at[1], got)
		}
	}

	got := kindsAt(6, 0)
	for _, want := range []string{
		nudges.KindPhotoAsk, nudges.KindPhotoReminder, nudges.KindGoalDeadline, nudges.KindProgressCheckDue,
	} {
		if !slices.Contains(got, want) {
			t.Errorf("at 06:00 %s is missing from %v", want, got)
		}
	}
}

// The first-week notes for accounts without a running programme are keyed on
// the day as well.
func TestFirstWeekNotesWaitForTheMorning(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	user := mustOnboard(t, pool, seedUser(t, pool, "first-week-morning@north.test"), time.Date(2026, 8, 15, 9, 0, 0, 0, time.UTC))

	for _, tc := range []struct{ hour, want int }{{0, 0}, {6, 1}} {
		now := time.Date(2026, 8, 16, tc.hour, 0, 0, 0, user.Location())
		n, err := evalService(pool, now).WithWeek(&stubWeek{count: 1}).Evaluate(ctx, user)
		if err != nil {
			t.Fatal(err)
		}
		if n != tc.want {
			t.Errorf("at %02d:00 created = %d, want %d", tc.hour, n, tc.want)
		}
	}
}
