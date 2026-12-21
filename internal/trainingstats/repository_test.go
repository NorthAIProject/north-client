package trainingstats

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/labstack/echo/v5"

	"github.com/NorthAIProject/north-client/internal/auth"
	"github.com/NorthAIProject/north-client/internal/lifts/lift"
	"github.com/NorthAIProject/north-client/internal/shared/database/testdb"
	"github.com/NorthAIProject/north-client/internal/shared/echox"
	apperr "github.com/NorthAIProject/north-client/internal/shared/errors"
	"github.com/NorthAIProject/north-client/internal/trainingstats/tstat"
	"github.com/NorthAIProject/north-client/internal/users"
)

func registered(t *testing.T, pool *pgxpool.Pool, email string) users.User {
	t.Helper()
	u, err := users.NewService(users.NewRepository(pool)).Register(context.Background(), users.Registration{
		Email: email, PasswordHash: "$2a$12$notarealhashbutthatisfineheretestonly", DisplayName: "Ana", Timezone: "UTC",
	})
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// logged writes sets as the lifts slice stores them.
func logged(t *testing.T, pool *pgxpool.Pool, userID uuid.UUID, sets []lift.Set) {
	t.Helper()
	for _, s := range sets {
		_, err := pool.Exec(context.Background(),
			`INSERT INTO set_logs (user_id, log_date, exercise_slug, exercise_name, set_number, weight_kg, reps, performed_at, kind)
			 VALUES ($1, $2, $3, $4, 1, $5, $6, $7, $8)`,
			userID, s.LogDate, s.ExerciseSlug, s.ExerciseName, s.WeightKg, s.Reps, s.PerformedAt, s.Kind)
		if err != nil {
			t.Fatal(err)
		}
	}
}

// The query is held to tstat.RepRecords, the rule written out in Go, on
// sets that exercise every clause of it; and a lift is found by the key the
// rest of the app knows it by.
func TestRepRecordsQueryFollowsTheRule(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	u := registered(t, pool, "stats@north.test")
	other := registered(t, pool, "other@north.test")
	repo := NewRepository(pool)

	day := func(d int) time.Time { return time.Date(2025, 3, d, 0, 0, 0, 0, time.UTC) }
	set := func(slug, name string, d int, kg float64, reps int, kind string) lift.Set {
		return lift.Set{ExerciseSlug: slug, ExerciseName: name, LogDate: day(d), PerformedAt: day(d).Add(18 * time.Hour), WeightKg: kg, Reps: reps, Kind: kind}
	}
	squat := []lift.Set{
		set("barbell-squat", "Barbell Squat", 1, 100, 5, lift.KindWork),
		set("barbell-squat", "Back squat", 8, 105, 5, lift.KindWork),     // a second spelling, the same slug
		set("barbell-squat", "Barbell Squat", 15, 105, 5, lift.KindWork), // a tie: the earlier day keeps it
		set("barbell-squat", "Barbell Squat", 3, 105, 5, lift.KindWarmup),
		set("barbell-squat", "Barbell Squat", 2, 140, 1, lift.KindWork),
		set("barbell-squat", "Barbell Squat", 4, 150, 1, lift.KindWarmup),
		set("barbell-squat", "Barbell Squat", 5, 60, 12, lift.KindDrop),
		set("barbell-squat", "Barbell Squat", 6, 50, 13, lift.KindWork),
		set("barbell-squat", "Barbell Squat", 7, 0, 8, lift.KindWork),
		set("barbell-squat", "Barbell Squat", 9, 80, 8, lift.KindWork),
		set("barbell-squat", "Barbell Squat", 10, 80, 8, lift.KindWork),
		set("barbell-squat", "Squat (new name)", 20, 70, 10, lift.KindWork),
	}
	typed := []lift.Set{
		set("", "Cable Curl", 1, 20, 10, lift.KindWork),
		set("", "  cable curl ", 2, 22.5, 10, lift.KindWork),
		set("", "CABLE CURL", 3, 25, 6, lift.KindWork),
	}
	logged(t, pool, u.ID, squat)
	logged(t, pool, u.ID, typed)
	// Somebody else's heavier squat is nobody's record but theirs.
	logged(t, pool, other.ID, []lift.Set{set("barbell-squat", "Barbell Squat", 1, 300, 5, lift.KindWork)})

	for key, sets := range map[string][]lift.Set{"barbell-squat": squat, "cable curl": typed} {
		if got := sets[0].Key(); got != key {
			t.Fatalf("lift.KeyFor gives %q, the test asks for %q", got, key)
		}
		got, err := repo.RepRecords(ctx, u.ID, key)
		if err != nil {
			t.Fatal(err)
		}
		want := tstat.RepRecords(sets)
		if len(got) != len(want) {
			t.Fatalf("%s: %+v, want %+v", key, got, want)
		}
		for i := range want {
			if got[i].Reps != want[i].Reps || got[i].WeightKg != want[i].WeightKg || !got[i].On.Equal(want[i].On) {
				t.Errorf("%s row %d = %+v, want %+v", key, i, got[i], want[i])
			}
		}
	}

	slug, name, err := repo.LiftIdentity(ctx, u.ID, "barbell-squat")
	if err != nil || slug != "barbell-squat" || name != "Squat (new name)" {
		t.Errorf("identity = %q %q %v, want the newest spelling", slug, name, err)
	}
	if _, _, err := repo.LiftIdentity(ctx, u.ID, "zercher squat"); !errors.Is(err, apperr.ErrNotFound) {
		t.Errorf("a lift never logged: %v", err)
	}
	if rows, err := repo.RepRecords(ctx, u.ID, "zercher squat"); err != nil || len(rows) != 0 {
		t.Errorf("a lift never logged: %+v %v", rows, err)
	}

	// The index the migration adds is built on the expression the queries
	// filter by.
	var indexed string
	if err := pool.QueryRow(ctx, `SELECT indexdef FROM pg_indexes WHERE indexname = 'set_logs_user_lift_key_idx'`).Scan(&indexed); err != nil {
		t.Fatalf("the lift-key index is missing: %v", err)
	}
	if !strings.Contains(indexed, "lower(btrim(exercise_name))") || !strings.Contains(indexed, "exercise_slug") || !strings.Contains(indexed, "performed_at") {
		t.Errorf("index = %s", indexed)
	}

	// Through the router, a typed-in lift's key arrives with its space
	// escaped.
	svc := NewService(Sources{Lifts: person{}, Records: repo})
	e := echo.NewWithConfig(echo.Config{HTTPErrorHandler: echox.ErrorHandler})
	NewAPI(svc).Register(e.Group(""))
	get := func(path string) (int, RepRecordsView) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req.WithContext(auth.ContextWithUser(req.Context(), u)))
		var view RepRecordsView
		if rec.Code == http.StatusOK {
			if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
				t.Fatal(err)
			}
		}
		return rec.Code, view
	}
	code, view := get("/training-stats/strength/cable%20curl/rep-records")
	if code != http.StatusOK || view.Key != "cable curl" || view.Name != "CABLE CURL" || len(view.Rows) != 2 || view.Rows[1].WeightKg != 22.5 || view.Rows[1].Date != "2025-03-02" {
		t.Errorf("GET cable curl = %d %+v", code, view)
	}
	if code, _ := get("/training-stats/strength/zercher%20squat/rep-records"); code != http.StatusNotFound {
		t.Errorf("GET a lift never logged = %d, want 404", code)
	}
}
