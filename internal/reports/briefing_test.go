package reports_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/NorthAIProject/north-client/internal/activity"
	"github.com/NorthAIProject/north-client/internal/ai/fake"
	"github.com/NorthAIProject/north-client/internal/biometrics"
	"github.com/NorthAIProject/north-client/internal/calculator"
	"github.com/NorthAIProject/north-client/internal/checkins"
	"github.com/NorthAIProject/north-client/internal/goals"
	"github.com/NorthAIProject/north-client/internal/habits"
	"github.com/NorthAIProject/north-client/internal/hydration"
	"github.com/NorthAIProject/north-client/internal/insights"
	"github.com/NorthAIProject/north-client/internal/jobs"
	"github.com/NorthAIProject/north-client/internal/meals"
	"github.com/NorthAIProject/north-client/internal/memories"
	"github.com/NorthAIProject/north-client/internal/mind"
	"github.com/NorthAIProject/north-client/internal/reports"
	"github.com/NorthAIProject/north-client/internal/shared/database/testdb"
	apperr "github.com/NorthAIProject/north-client/internal/shared/errors"
	"github.com/NorthAIProject/north-client/internal/sleep"
	"github.com/NorthAIProject/north-client/internal/users"
)

// macroGoal is the person's macro plan; nil for somebody who never made one.
type macroGoal struct{ plan *calculator.MacroPlan }

func (g macroGoal) Current(context.Context, uuid.UUID) (calculator.MacroPlan, error) {
	if g.plan == nil {
		return calculator.MacroPlan{}, apperr.ErrNotFound
	}
	return *g.plan, nil
}

type morningFixture struct {
	t      *testing.T
	pool   *pgxpool.Pool
	user   users.User
	svc    *reports.Service
	client *fake.Client
	queue  *stubQueue
	notes  *stubNotify
	now    time.Time
}

// newBriefing wires the production loader over a real database. Now starts at
// 07:30 today in zone, since habits and streaks read the real clock.
func newBriefing(t *testing.T, zone string, locale users.Locale, goal macroGoal) *morningFixture {
	t.Helper()
	pool := testdb.New(t)
	userSvc := users.NewService(users.NewRepository(pool))
	user, err := userSvc.Register(context.Background(), users.Registration{
		Email:        "briefing@north.test",
		PasswordHash: "$2a$12$notarealhashbutthatisfineheretestonly",
		DisplayName:  "Ana",
		Timezone:     zone,
		Locale:       locale,
	})
	if err != nil {
		t.Fatal(err)
	}
	goalSvc := goals.NewService(goals.NewRepository(pool))
	checkinSvc := checkins.NewService(checkins.NewRepository(pool), goalSvc)
	f := &morningFixture{
		t: t, pool: pool, user: user, queue: &stubQueue{}, notes: &stubNotify{},
		client: &fake.Client{Responses: []fake.Response{{Text: "First text."}, {Text: "Second text."}}},
	}
	y, m, d := time.Now().In(user.Location()).Date()
	f.now = time.Date(y, m, d, 7, 30, 0, 0, user.Location())
	f.svc = reports.NewService(reports.Options{
		Repository: reports.NewRepository(pool),
		Users:      userSvc,
		Queue:      f.queue,
		Client:     f.client,
		Notify:     f.notes,
		Now:        func() time.Time { return f.now },
		Context: reports.NewInsightsContext(
			insights.NewService(insights.Options{
				CheckIns:  checkinSvc,
				Hydration: hydration.NewService(hydration.NewRepository(pool)),
				Sleep:     sleep.NewService(sleep.NewRepository(pool)),
				Habits:    habits.NewService(habits.NewRepository(pool)),
				Goals:     goalSvc,
				Mind:      mind.NewService(mind.NewRepository(pool), checkinSvc),
				Activity:  activity.NewService(activity.NewRepository(pool), biometrics.NewService(biometrics.NewRepository(pool))),
			}),
			meals.NewTrackMealProgressService(meals.NewFoodLogService(meals.NewRepository(pool)), goal),
			memories.NewService(memories.NewRepository(pool)),
		),
	})
	return f
}

func (f *morningFixture) exec(sql string, args ...any) {
	f.t.Helper()
	if _, err := f.pool.Exec(context.Background(), sql, append([]any{f.user.ID}, args...)...); err != nil {
		f.t.Fatalf("%s: %v", sql, err)
	}
}

// work runs the job the service just queued, as the worker would.
func (f *morningFixture) work() {
	f.t.Helper()
	raw, err := json.Marshal(f.queue.payload)
	if err != nil {
		f.t.Fatal(err)
	}
	if err = f.svc.HandleGenerateJob(context.Background(), raw); err != nil {
		f.t.Fatalf("generate: %v", err)
	}
}

// prompt is the last one the model was sent, from its CONTEXT heading on.
func (f *morningFixture) prompt() string {
	f.t.Helper()
	calls := f.client.Calls()
	if len(calls) == 0 {
		f.t.Fatal("the model was never asked")
	}
	return calls[len(calls)-1].Messages[0].Text()
}

// The briefing reads yesterday, whatever side of UTC the person is on, and
// nothing that today can still change.
func TestTheBriefingReadsYesterday(t *testing.T) {
	t.Parallel()
	for _, zone := range []string{"America/Los_Angeles", "Europe/Lisbon", "Pacific/Auckland"} {
		t.Run(zone, func(t *testing.T) {
			t.Parallel()
			f := newBriefing(t, zone, users.LocaleDefault, macroGoal{&calculator.MacroPlan{CalorieGoal: 2400}})
			for ago, mark := range []string{"TODAY", "YESTERDAY", "BEFORE"} {
				date := f.now.AddDate(0, 0, -ago).Format(time.DateOnly)
				f.exec(`INSERT INTO check_ins (user_id, local_date, mood, energy, wins) VALUES ($1, $2, 4, 3, $3)`, date, "win "+mark)
				f.exec(`INSERT INTO hydration_logs (user_id, log_date, amount_ml) VALUES ($1, $2, $3)`, date, 1100+ago*1000)
				f.exec(`INSERT INTO sleep_logs (user_id, local_date, duration_minutes, notes) VALUES ($1, $2, 400, $3)`, date, "slept "+mark)
				f.exec(`INSERT INTO food_logs (user_id, log_date, label, calories, protein_g, fat_g, carbs_g) VALUES ($1, $2, 'Meal', $3, 1, 1, 1)`, date, 501+ago*1000)
			}
			// A late session: begun yesterday, finished after midnight.
			late := time.Date(f.now.Year(), f.now.Month(), f.now.Day()-1, 23, 30, 0, 0, f.now.Location())
			for start, lasted := range map[time.Time]time.Duration{late: 47 * time.Minute, f.now.Add(-time.Hour): 20 * time.Minute} {
				f.exec(`INSERT INTO activity_sessions (user_id, activity_code, status, weight_kg_snapshot, started_at, ended_at)
					VALUES ($1, 'strength_training_vigorous', 'completed', 80, $2, $3)`, start, start.Add(lasted))
			}
			f.exec(`WITH g AS (INSERT INTO goals (user_id, title, motivation) VALUES ($1, 'Half marathon', 'for my health') RETURNING id),
				m AS (INSERT INTO goal_milestones (user_id, goal_id, title) SELECT $1, id, 'Run 10k' FROM g)
				INSERT INTO goal_updates (user_id, goal_id, note, progress, created_at)
				SELECT $1, g.id, n.note, 40, n.at FROM g, (VALUES ('note TODAY', $2::timestamptz), ('note YESTERDAY', $3::timestamptz)) AS n (note, at)`,
				f.now, f.now.AddDate(0, 0, -1))
			f.exec(`INSERT INTO habits (user_id, name) VALUES ($1, 'Stretch')`)
			f.exec(`INSERT INTO user_memories (user_id, category, content, status) VALUES ($1, 'injury', 'Left knee', 'approved')`)
			f.exec(`INSERT INTO user_memories (user_id, category, content, status, valid_to) VALUES ($1, 'equipment', 'Old gym', 'approved', now())`)

			if _, err := f.svc.RequestBriefing(context.Background(), f.user.ID); err != nil {
				t.Fatal(err)
			}
			f.work()

			got := f.prompt()
			for _, want := range []string{
				"win YESTERDAY", "slept TODAY", "2.1L of a", "1501/2400 kcal", "47 min", "Left knee",
				"Half marathon — because for my health", "note YESTERDAY",
			} {
				if !strings.Contains(got, want) {
					t.Errorf("the briefing is not told %q", want)
				}
			}
			for _, not := range []string{
				"win TODAY", "win BEFORE", "slept YESTERDAY", "slept BEFORE", "1.1L", "3.1L", " 501/", " 2501/",
				"note TODAY", "milestones", "40%", "Stretch", "Old gym", "streak: ", "this week", "(none recorded)", "Water today",
			} {
				if strings.Contains(got[strings.LastIndex(got, "Person: "):], not) {
					t.Errorf("the briefing is told %q", not)
				}
			}
			if n := strings.Count(got, "Yesterday: "); n != 1 {
				t.Errorf("%d sessions listed for yesterday, want 1", n)
			}
			if t.Failed() {
				t.Log(got[strings.LastIndex(got, "Person: "):])
			}
		})
	}
}

// Somebody who never made a macro plan, or logged anything, still gets both
// reports, and the briefing says nothing of what is missing.
func TestReportsNeedNoMacroPlan(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newBriefing(t, "America/Los_Angeles", users.LocalePTPT, macroGoal{})

	if _, err := f.svc.RequestBriefing(ctx, f.user.ID); err != nil {
		t.Fatal(err)
	}
	f.work()
	if got := f.prompt(); strings.Contains(got, "(none recorded)") || !strings.Contains(got, "Answer in European Portuguese") {
		t.Errorf("briefing prompt:\n%s", got)
	}
	if _, err := f.svc.RequestGenerate(ctx, f.user.ID, time.Time{}); err != nil {
		t.Fatal(err)
	}
	f.work()
	if got := f.prompt(); !strings.Contains(got, "Nutrition:\n(none recorded)") || !strings.Contains(got, "Answer in European Portuguese") {
		t.Errorf("weekly prompt:\n%s", got)
	}
}

// Refreshing rewrites this morning's row without sending it again, and the
// old text is readable until the new one is there.
func TestRefreshingABriefingIsQuiet(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for name, rewrite := range map[string]func(*morningFixture, uuid.UUID) (reports.Report, error){
		"refresh": func(f *morningFixture, _ uuid.UUID) (reports.Report, error) {
			return f.svc.RefreshBriefing(ctx, f.user.ID)
		},
		"regenerate": func(f *morningFixture, id uuid.UUID) (reports.Report, error) {
			return f.svc.Regenerate(ctx, id, f.user.ID)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newBriefing(t, "America/Los_Angeles", users.LocaleDefault, macroGoal{})
			first, err := f.svc.RequestBriefing(ctx, f.user.ID)
			if err != nil {
				t.Fatal(err)
			}
			f.work()
			if f.notes.calls != 1 {
				t.Fatalf("this morning's briefing was sent %d times", f.notes.calls)
			}
			if _, err = rewrite(f, first.ID); !apperr.Is(err, apperr.ErrConflict) {
				t.Errorf("a second one in the hour: %v, want a conflict", err)
			}

			// The row is stamped with the real clock, so stay clear of it.
			f.exec(`UPDATE reports SET generated_at = $2 WHERE user_id = $1`, f.now)
			f.now = f.now.Add(2 * time.Hour)
			again, err := rewrite(f, first.ID)
			if err != nil {
				t.Fatal(err)
			}
			if again.ID != first.ID || again.Kind != reports.KindDaily || f.queue.kind != jobs.KindDailyBriefing {
				t.Errorf("rewrote %s (%s) through %s, want the same daily briefing", again.ID, again.Kind, f.queue.kind)
			}
			if latest, lerr := f.svc.LatestBriefing(ctx, f.user.ID); lerr != nil || latest.Body != "First text." {
				t.Errorf("while rewriting: %q, %v; want the old text", latest.Body, lerr)
			}
			f.work()
			if latest, lerr := f.svc.LatestBriefing(ctx, f.user.ID); lerr != nil || latest.Body != "Second text." {
				t.Errorf("after: %q, %v; want the new text", latest.Body, lerr)
			}
			if f.notes.calls != 1 {
				t.Errorf("sent %d times, want only this morning's", f.notes.calls)
			}

			f.now = f.now.AddDate(0, 0, 1)
			if _, err = f.svc.Regenerate(ctx, first.ID, f.user.ID); !errors.Is(err, reports.ErrDayOver) {
				t.Errorf("rewriting yesterday's: %v, want a refusal", err)
			}
		})
	}
}

// A refresh before the morning sweep writes the day's first briefing, so it is
// the one delivered: the sweep finds it there and sends nothing.
func TestARefreshBeforeTheSweepIsStillDelivered(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newBriefing(t, "Europe/Lisbon", users.LocaleDefault, macroGoal{})
	first, err := f.svc.RefreshBriefing(ctx, f.user.ID)
	if err != nil {
		t.Fatal(err)
	}
	// The first try failed, so nothing was delivered yet.
	f.exec(`UPDATE reports SET status = 'failed' WHERE user_id = $1`)
	if _, err = f.svc.RefreshBriefing(ctx, f.user.ID); err != nil {
		t.Fatal(err)
	}
	f.work()
	swept, created, err := f.svc.EnsureBriefing(ctx, f.user.ID, reports.DayContaining(f.now, f.user.Location()))
	if err != nil || created || swept.ID != first.ID {
		t.Fatalf("the sweep: %s, created %v, %v; want the refreshed one", swept.ID, created, err)
	}
	if f.notes.calls != 1 {
		t.Errorf("sent %d times, want once", f.notes.calls)
	}
}

// Rewriting a weekly review rewrites that week, also west of UTC.
func TestRegeneratingAReviewKeepsItsWeek(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newBriefing(t, "America/Los_Angeles", users.LocaleDefault, macroGoal{})
	first, err := f.svc.RequestGenerate(ctx, f.user.ID, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	f.work()
	f.exec(`UPDATE reports SET generated_at = $2 WHERE user_id = $1`, f.now.Add(-2*time.Hour))
	again, err := f.svc.Regenerate(ctx, first.ID, f.user.ID)
	if err != nil {
		t.Fatal(err)
	}
	if again.ID != first.ID || again.Kind != reports.KindWeekly {
		t.Errorf("rewrote %q, want %q", again.Title, first.Title)
	}
}
