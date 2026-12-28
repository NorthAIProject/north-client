package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/NorthAIProject/north-client/internal/ai"
	"github.com/NorthAIProject/north-client/internal/meals"
	"github.com/NorthAIProject/north-client/internal/mealscan/estimate"
	"github.com/NorthAIProject/north-client/internal/shared/database/testdb"
	"github.com/NorthAIProject/north-client/internal/users"
)

// farZone is a timezone whose date differs from the server's right now, so a
// tool that files food under the server's day fails whenever this runs.
func farZone(t *testing.T) string {
	t.Helper()
	now := time.Now()
	for _, name := range []string{"Pacific/Kiritimati", "Pacific/Pago_Pago"} {
		loc, err := time.LoadLocation(name)
		if err != nil {
			t.Fatal(err)
		}
		if now.In(loc).Format(time.DateOnly) != now.Format(time.DateOnly) {
			return name
		}
	}
	t.Skip("no timezone is on another day right now")
	return ""
}

func TestFoodIsFiledUnderThePersonsOwnDay(t *testing.T) {
	t.Parallel()

	zone := farZone(t)
	pool := testdb.New(t)
	ctx := context.Background()
	userSvc := users.NewService(users.NewRepository(pool))
	user, err := userSvc.Register(ctx, users.Registration{
		Email:        "plate@north.test",
		PasswordHash: "$2a$12$notarealhashbutthatisfineheretestonly",
		DisplayName:  "Plate",
		Timezone:     zone,
	})
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	repo := meals.NewRepository(pool)
	foodLog := meals.NewFoodLogService(repo)
	ingredients := meals.NewIngredientService(repo)
	if _, err = ingredients.Create(ctx, user.ID, meals.IngredientInput{
		Name: "Zebra oats", Category: meals.CategoryCarb, Per100g: meals.Macros{Calories: 400, CarbG: 100},
	}); err != nil {
		t.Fatalf("create ingredient: %v", err)
	}
	r := Build(Services{FoodLog: foodLog, Ingredients: ingredients, Users: userSvc})
	invoke := func(name, args string) string {
		t.Helper()
		res := r.Invoke(ctx, user.ID, ai.ToolCall{Name: name, Arguments: json.RawMessage(args)})
		if res.IsError {
			t.Fatalf("%s: %s", name, res.Content)
		}
		return res.Content
	}

	if r.IsReadOnly(estimate.ToolName) {
		t.Error("logging a plate is published as read-only")
	}
	said := invoke(estimate.ToolName, `{"name":"Lasagne","confidence":"low","notes":"","items":[
		{"name":"Lasagne","grams":300,"protein_g":20,"carb_g":40,"fat_g":20,"alcohol_g":0}]}`)
	if !strings.Contains(said, "Lasagne") || !strings.Contains(said, "420") {
		t.Errorf("said %q", said)
	}
	invoke("log_food", `{"food":"Zebra oats","grams":50}`)

	entries, err := foodLog.Day(ctx, user.ID, time.Now().In(user.Location()))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("their day holds %d entries, want both", len(entries))
	}
	if read := invoke("todays_nutrition", `{}`); !strings.Contains(read, "Total: 620 kcal") {
		t.Errorf("todays_nutrition said %q", read)
	}

	invoke("undo_log", `{"kind":"food","match":"lasagne"}`)
	if entries, _ = foodLog.Day(ctx, user.ID, time.Now().In(user.Location())); len(entries) != 1 {
		t.Errorf("undo left %d entries, want 1", len(entries))
	}
}
