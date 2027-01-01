package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/NorthAIProject/north-client/internal/ai"
	"github.com/NorthAIProject/north-client/internal/ai/fake"
	"github.com/NorthAIProject/north-client/internal/shared/database/testdb"
	"github.com/NorthAIProject/north-client/internal/users"
	"github.com/NorthAIProject/north-client/internal/workouts"
)

// Monday to Sunday is a move that is allowed on every day of the week: on a
// Monday the session is still to come, and from Tuesday it was missed.
func TestMovingASessionFromTheChat(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	pool := testdb.New(t)
	userSvc := users.NewService(users.NewRepository(pool))
	user, err := userSvc.Register(ctx, users.Registration{
		Email: "move@north.test", PasswordHash: "$2a$12$notarealhashbutthatisfineheretestonly", DisplayName: "Test", Timezone: "UTC",
	})
	if err != nil {
		t.Fatal(err)
	}
	split := workouts.Plan{Name: "Two days", Rationale: "Twice a week.", WeeksTotal: 8}
	for _, d := range [][3]string{{"Monday", "Upper", "Dumbbell Bench Press"}, {"Thursday", "Lower", "Dumbbell Goblet Squat"}} {
		split.Days = append(split.Days, workouts.PlanDay{Weekday: d[0], Focus: d[1], Exercises: []workouts.Exercise{
			{Name: d[2], Sets: 3, Reps: "8-12", RestSeconds: 90, Equipment: "dumbbell"},
		}})
	}
	body, err := json.Marshal(split)
	if err != nil {
		t.Fatal(err)
	}
	client := fake.Text(string(body))
	registry := ai.NewRegistry()
	registry.Register(client)
	svc := workouts.NewService(workouts.Options{
		Repository: workouts.NewRepository(pool), Model: "test-model",
		Runner: ai.NewRunner(registry, ai.NewChainSet([]string{client.Name()}, nil)),
	})
	if _, err = svc.CreatePlan(ctx, user, workouts.Intake{
		Goal: "general strength", Experience: "beginner", DaysPerWeek: 2, SessionMinutes: 45, Equipment: []string{"dumbbell"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `UPDATE workout_active_plans SET started_on = '2026-01-05'`); err != nil {
		t.Fatal(err)
	}

	tool := moveTrainingSession(svc, userSvc)
	if tool.ReadOnly {
		t.Fatal("a move must ask first")
	}
	for args, want := range map[string]string{
		`{"session":"Lower","from":"Monday","to":"Sunday"}`:    "Monday has Upper, not Lower",
		`{"session":"Upper","from":"Monday","to":"someday"}`:   "name the session",
		`{"session":"Upper","from":"Monday","to":"Thursday"}`:  "",
		`{"session":"Anything","from":"Sunday","to":"Sunday"}`: "",
	} {
		if _, err = tool.Invoke(ctx, user.ID, json.RawMessage(args)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want a refusal saying %q", args, err, want)
		}
	}

	out, err := tool.Invoke(ctx, user.ID, json.RawMessage(`{"session":"upper","from":"monday","to":"Sunday"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Sunday: Upper") || !strings.Contains(out, "Thursday: Lower") {
		t.Errorf("answer = %q", out)
	}
	week, err := svc.WeekProgress(ctx, user, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(week.Days) != 2 || week.Days[0].Weekday != "Thursday" || week.Days[1].Weekday != "Sunday" {
		t.Errorf("week = %+v", week.Days)
	}
}
