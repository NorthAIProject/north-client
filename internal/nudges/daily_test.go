package nudges_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/NorthAIProject/north-client/internal/notifications"
	"github.com/NorthAIProject/north-client/internal/nudges"
	"github.com/NorthAIProject/north-client/internal/shared/database/testdb"
	"github.com/NorthAIProject/north-client/internal/users"
)

func at(day time.Time, hour, minute int) time.Time {
	return time.Date(day.Year(), day.Month(), day.Day(), hour, minute, 0, 0, time.UTC)
}

var thursday = time.Date(2026, 9, 10, 0, 0, 0, 0, time.UTC)

// dailyUser has been here a while and last checked in the given number of
// days before thursday.
func dailyUser(t *testing.T, pool *pgxpool.Pool, email string, quiet int) users.User {
	t.Helper()
	user := mustOnboard(t, pool, seedUser(t, pool, email), thursday.AddDate(0, 0, -60))
	writeCheckIn(t, pool, user.ID, thursday.AddDate(0, 0, -quiet))
	return user
}

// One ask at six, not a minute before, and once.
func TestDailyCheckInAsksAtSix(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	user := streakUser(t, pool, "daily@north.test", thursday)

	if n, err := evalService(pool, at(thursday, 5, 59)).Evaluate(ctx, user); err != nil || n != 0 {
		t.Fatalf("05:59: created %d, err %v; want nothing before six", n, err)
	}
	svc := evalService(pool, at(thursday, 6, 0))
	if n, err := svc.Evaluate(ctx, user); err != nil || n != 1 {
		t.Fatalf("06:00: created %d, err %v; want 1 (open: %v)", n, err, openKinds(t, svc, user))
	}
	list, err := svc.ListOpen(ctx, user.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Kind != nudges.KindDailyCheckIn || list[0].Href != "/app/check-ins" {
		t.Fatalf("open = %#v", list)
	}
	if want := "Day 4 is waiting. Mood, then energy."; list[0].Body != want {
		t.Errorf("body = %q, want %q", list[0].Body, want)
	}
	if nudges.PushCategory(nudges.KindDailyCheckIn) != nudges.CategoryCheckIn {
		t.Error("the reminder should carry the check-in buttons")
	}
	if n, err := evalService(pool, at(thursday, 7, 0)).Evaluate(ctx, user); err != nil || n != 0 {
		t.Fatalf("second sweep created %d, err %v; want 0", n, err)
	}
}

func TestDailyCheckInStaysQuiet(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name  string
		now   time.Time
		quiet int
		off   bool
	}{
		{name: "already checked in today", now: at(thursday, 6, 0), quiet: 0},
		{name: "morning is over", now: at(thursday, 12, 0), quiet: 1},
		{name: "midnight", now: at(thursday, 0, 0), quiet: 3},
		{name: "switched off", now: at(thursday, 6, 0), quiet: 1, off: true},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pool := testdb.New(t)
			user := dailyUser(t, pool, fmt.Sprintf("daily-quiet-%d@north.test", i), tc.quiet)
			if tc.off {
				savePrefs(t, pool, user.ID, notifications.Input{NudgeMissedCheckIn: false, CoachActivity: true})
			}
			svc := prefsService(pool, tc.now)
			if n, err := svc.Evaluate(ctx, user); err != nil || n != 0 {
				t.Fatalf("created %d, err %v; want 0 (open: %v)", n, err, openKinds(t, svc, user))
			}
		})
	}
}

// Six o'clock is the person's own, through summer time and across the ocean.
func TestDailyCheckInFollowsTheUsersClock(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	cases := []struct {
		name, zone string
		day        time.Time
		utcHour    int
	}{
		{"lisbon-winter", "Europe/Lisbon", time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC), 6},
		{"lisbon-summer", "Europe/Lisbon", thursday, 5},
		{"sao-paulo", "America/Sao_Paulo", thursday, 9},
	}
	for _, tc := range cases {
		user := mustOnboard(t, pool, seedUserIn(t, pool, "daily-"+tc.name+"@north.test", tc.zone), tc.day.AddDate(0, 0, -30))
		writeCheckIn(t, pool, user.ID, tc.day.AddDate(0, 0, -1))

		if n, err := evalService(pool, at(tc.day, tc.utcHour-1, 0)).Evaluate(ctx, user); err != nil || n != 0 {
			t.Errorf("%s: an hour early created %d, err %v; want 0", tc.name, n, err)
		}
		if n, err := evalService(pool, at(tc.day, tc.utcHour, 0)).Evaluate(ctx, user); err != nil || n != 1 {
			t.Errorf("%s: at six local created %d, err %v; want 1", tc.name, n, err)
		}
	}
}

// Quiet hours end at seven by default, after the hour this goes out. It waits
// for them rather than losing the day.
func TestDailyCheckInWaitsForQuietHours(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	user := dailyUser(t, pool, "daily-window@north.test", 1)
	savePrefs(t, pool, user.ID, notifications.Input{
		NudgeMissedCheckIn: true, QuietHoursEnabled: true, QuietStart: "22:00", QuietEnd: "07:00",
	})

	if n, err := prefsService(pool, at(thursday, 6, 0)).Evaluate(ctx, user); err != nil || n != 0 {
		t.Fatalf("06:00 created %d, err %v; want 0 in quiet hours", n, err)
	}
	if n, err := prefsService(pool, at(thursday, 7, 0)).Evaluate(ctx, user); err != nil || n != 1 {
		t.Fatalf("07:00 created %d, err %v; want 1", n, err)
	}
}

// The count of silent days is said only once the note is a weekly one. Said
// daily it is a number going up by one every morning.
func TestDailyCheckInCountsTheSilenceOnlyWhenItIsLong(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	cases := map[int]string{
		5:  "How are you this morning? Mood, then energy.",
		14: "It has been 14 days since your last check-in.",
	}
	for quiet, want := range cases {
		user := dailyUser(t, pool, fmt.Sprintf("daily-body-%d@north.test", quiet), quiet)
		svc := evalService(pool, at(thursday, 6, 0))
		if _, err := svc.Evaluate(ctx, user); err != nil {
			t.Fatal(err)
		}
		list, err := svc.ListOpen(ctx, user.ID, 10)
		if err != nil {
			t.Fatal(err)
		}
		if len(list) != 1 || list[0].Body != want {
			t.Errorf("quiet %d: open = %#v, want body %q", quiet, list, want)
		}
	}
}

// The bell holds one ask, today's. Other notes and other people's are left
// alone.
func TestDailyCheckInReplacesYesterdays(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	user := dailyUser(t, pool, "daily-bell@north.test", 3)
	other := dailyUser(t, pool, "daily-bell-other@north.test", 3)
	yesterday := thursday.AddDate(0, 0, -1)

	repo := nudges.NewRepository(pool)
	for _, kind := range []string{nudges.KindMissedCheckIn, nudges.KindUsualTime, nudges.KindFormReady} {
		if _, _, err := repo.Insert(ctx, user.ID, nudges.Draft{
			Kind: kind, DedupeKey: yesterday.Format("2006-01-02"), Title: "t", Body: "b", Href: "/app",
		}); err != nil {
			t.Fatal(err)
		}
	}
	for _, u := range []users.User{user, other} {
		if _, err := evalService(pool, at(yesterday, 6, 0)).Evaluate(ctx, u); err != nil {
			t.Fatal(err)
		}
	}

	svc := evalService(pool, at(thursday, 6, 0))
	if n, err := svc.Evaluate(ctx, user); err != nil || n != 1 {
		t.Fatalf("created %d, err %v; want 1", n, err)
	}
	kinds := openKinds(t, svc, user)
	slices.Sort(kinds)
	if want := []string{nudges.KindDailyCheckIn, nudges.KindFormReady}; !slices.Equal(kinds, want) {
		t.Errorf("open = %v, want %v", kinds, want)
	}
	if kinds := openKinds(t, svc, other); len(kinds) != 1 {
		t.Errorf("other person's open = %v, want their own untouched", kinds)
	}
}

// Asked at six and still not checked in: one evening note may follow, and
// only one.
func TestOneEveningAskFollowsTheMorning(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	user := streakUser(t, pool, "daily-evening@north.test", thursday)
	on, hour := true, 20
	savePrefs(t, pool, user.ID, notifications.Input{
		NudgeMissedCheckIn: true, CoachActivity: true, EveningReflection: &on, EveningHour: &hour,
	})

	for h := range 24 {
		if _, err := prefsService(pool, at(thursday, h, 0)).Evaluate(ctx, user); err != nil {
			t.Fatal(err)
		}
	}
	kinds := openKinds(t, evalService(pool, at(thursday, 23, 0)), user)
	slices.Sort(kinds)
	if want := []string{nudges.KindDailyCheckIn, nudges.KindStreakAtRisk}; !slices.Equal(kinds, want) {
		t.Fatalf("asks over the day = %v, want %v", kinds, want)
	}
}

// A session is announced in the morning, not on the first sweep after
// midnight. One planned later in the day is still announced, but not at night.
func TestWorkoutTodayWaitsForTheMorning(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	for hour, want := range map[int]bool{0: false, 5: false, 6: true, 15: true, 20: true, 21: false} {
		user := dailyUser(t, pool, fmt.Sprintf("workout-hour-%d@north.test", hour), 0)
		svc := evalService(pool, at(thursday, hour, 0)).WithTraining(sessionToday{})
		if _, err := svc.Evaluate(ctx, user); err != nil {
			t.Fatal(err)
		}
		if got := slices.Contains(openKinds(t, svc, user), nudges.KindWorkoutToday); got != want {
			t.Errorf("%02d:00: announced = %v, want %v", hour, got, want)
		}
	}
}

type sessionToday struct{}

func (sessionToday) DueToday(context.Context, users.User, time.Time) (string, string, bool, error) {
	return "Leg day", "/app/training", true, nil
}

func (sessionToday) RestToday(context.Context, users.User, time.Time) (bool, error) {
	return false, nil
}

// restingToday is a plan that trains on other days; err is what asking about
// the day returns instead.
type restingToday struct{ err error }

func (restingToday) DueToday(context.Context, users.User, time.Time) (string, string, bool, error) {
	return "", "", false, nil
}

func (r restingToday) RestToday(context.Context, users.User, time.Time) (bool, error) {
	return r.err == nil, r.err
}

// noPlan has nothing to train and so nothing to rest from.
type noPlan struct{}

func (noPlan) DueToday(context.Context, users.User, time.Time) (string, string, bool, error) {
	return "", "", false, nil
}

func (noPlan) RestToday(context.Context, users.User, time.Time) (bool, error) {
	return false, nil
}

// With no session to bring them, a rest day is when people forget the app, so
// its ask is about the rest.
func TestDailyCheckInAsksAboutTheRestDay(t *testing.T) {
	const (
		plain = "How are you this morning? Mood, then energy."
		run   = "Day 4 is waiting. Mood, then energy."
		rest  = "Rest day. How did you recover? Mood, then energy."
	)
	pool := testdb.New(t)
	ctx := context.Background()
	cases := []struct {
		name     string
		training interface {
			DueToday(context.Context, users.User, time.Time) (string, string, bool, error)
			RestToday(context.Context, users.User, time.Time) (bool, error)
		}
		quiet int // 0 is a run of three days up to yesterday
		want  string
	}{
		{"rest-run", restingToday{}, 0, rest},
		{"rest-no-run", restingToday{}, 5, rest},
		{"rest-long-silence", restingToday{}, 14, "It has been 14 days since your last check-in."},
		{"training-run", sessionToday{}, 0, run},
		{"training-no-run", sessionToday{}, 5, plain},
		{"no-plan-run", noPlan{}, 0, run},
		{"no-plan-no-run", noPlan{}, 5, plain},
		{"lookup-fails-run", restingToday{err: errors.New("no answer")}, 0, run},
		{"lookup-fails-no-run", restingToday{err: errors.New("no answer")}, 5, plain},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			email := "daily-" + tc.name + "@north.test"
			var user users.User
			if tc.quiet == 0 {
				user = streakUser(t, pool, email, thursday)
			} else {
				user = dailyUser(t, pool, email, tc.quiet)
			}
			svc := evalService(pool, at(thursday, 6, 0)).WithTraining(tc.training)
			if _, err := svc.Evaluate(ctx, user); err != nil {
				t.Fatal(err)
			}
			list, err := svc.ListOpen(ctx, user.ID, 10)
			if err != nil {
				t.Fatal(err)
			}
			i := slices.IndexFunc(list, func(n nudges.Nudge) bool { return n.Kind == nudges.KindDailyCheckIn })
			if i < 0 {
				t.Fatalf("no ask went out; open = %#v", list)
			}
			if got := list[i]; got.Body != tc.want || got.Title != "Time for your check-in" || got.Href != "/app/check-ins" {
				t.Errorf("ask = %q %q %q, want body %q", got.Title, got.Body, got.Href, tc.want)
			}
		})
	}
}

// Loss-framed copy stops at 21:00.
func TestStreakWarningEndsAtNine(t *testing.T) {
	pool := testdb.New(t)
	late := time.Date(2026, 9, 2, 21, 15, 0, 0, time.UTC)
	user := streakUser(t, pool, "streak-late@north.test", late)
	svc := evalService(pool, late)
	if _, err := svc.Evaluate(context.Background(), user); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(openKinds(t, svc, user), nudges.KindStreakAtRisk) {
		t.Fatal("no streak warning after 21:00")
	}
}

// A person holding a rest day does not need to be scared into the app.
func TestStreakWarningStandsDownWhileARestIsHeld(t *testing.T) {
	pool := testdb.New(t)
	evening := time.Date(2026, 9, 2, 19, 0, 0, 0, time.UTC)
	user := mustOnboard(t, pool, seedUser(t, pool, "rest-held@north.test"), evening.AddDate(0, 0, -30))
	today := time.Date(2026, 9, 2, 0, 0, 0, 0, time.UTC)
	for back := 1; back <= 8; back++ {
		writeCheckIn(t, pool, user.ID, today.AddDate(0, 0, -back))
	}
	svc := evalService(pool, evening)
	if _, err := svc.Evaluate(context.Background(), user); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(openKinds(t, svc, user), nudges.KindStreakAtRisk) {
		t.Fatal("no streak warning while a rest day is held")
	}
}
