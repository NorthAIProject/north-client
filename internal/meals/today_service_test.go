package meals_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/NorthAIProject/north-client/internal/calculator"
	"github.com/NorthAIProject/north-client/internal/meals"
	"github.com/NorthAIProject/north-client/internal/meals/meal"
	"github.com/NorthAIProject/north-client/internal/shared/database/testdb"
	apperr "github.com/NorthAIProject/north-client/internal/shared/errors"
)

type goalOf2000 struct{}

func (goalOf2000) Current(context.Context, uuid.UUID) (calculator.MacroPlan, error) {
	return calculator.MacroPlan{CalorieGoal: 2000, ProteinG: 150, FatG: 60, CarbG: 215}, nil
}

type syncedFood meals.Macros

func (s syncedFood) SyncedFood(context.Context, uuid.UUID, time.Time) (meals.Macros, error) {
	return meals.Macros(s), nil
}

// The followed plan is the newest until one is chosen, a choice survives a
// newer plan, and deleting the chosen plan falls back to the newest.
func TestFollowedPlan(t *testing.T) {
	t.Parallel()

	pool := testdb.New(t)
	ctx := context.Background()
	user, stranger := newUser(t, pool, "a@north.test"), newUser(t, pool, "b@north.test")
	plans := meals.NewMealPlanService(meals.NewRepository(pool), goalOf2000{})
	create := func(name string) meals.MealPlan {
		t.Helper()
		p, err := plans.CreatePlan(ctx, user.ID, meals.MealPlanInput{
			Name: name, Settings: meal.PlanSettings{Type: meal.MidCarb, Mode: meal.Easy}, DayCount: 1,
		}, nil, false)
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		return p
	}
	follows := func(want string) {
		t.Helper()
		got, err := plans.FollowedPlan(ctx, user.ID)
		if err != nil || got.Name != want || !got.Following {
			t.Errorf("follows %q (following %v, %v), want %q", got.Name, got.Following, err, want)
		}
		list, err := plans.ListPlans(ctx, user.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range list {
			if p.Following != (p.Name == want) {
				t.Errorf("list marks %q following=%v, want only %q", p.Name, p.Following, want)
			}
		}
	}

	if _, err := plans.FollowedPlan(ctx, user.ID); !apperr.Is(err, apperr.ErrNotFound) {
		t.Fatalf("without plans: %v, want not found", err)
	}
	first := create("First")
	create("Second")
	follows("Second")
	if err := plans.FollowPlan(ctx, first.ID, stranger.ID); !apperr.Is(err, apperr.ErrNotFound) {
		t.Errorf("following a stranger's plan: %v, want not found", err)
	}
	if err := plans.FollowPlan(ctx, first.ID, user.ID); err != nil {
		t.Fatal(err)
	}
	create("Third")
	follows("First")
	if err := plans.DeletePlan(ctx, first.ID, user.ID); err != nil {
		t.Fatal(err)
	}
	follows("Third")
}

// Every entry of the day shows exactly once, in its slot or beside it, and the
// totals hold the synced food too.
func TestTodayPutsEntriesInTheirSlots(t *testing.T) {
	t.Parallel()

	pool := testdb.New(t)
	ctx := context.Background()
	user := newUser(t, pool, "a@north.test")
	repo := meals.NewRepository(pool)
	plans, log := meals.NewMealPlanService(repo, goalOf2000{}), meals.NewFoodLogService(repo)
	oats, err := meals.NewIngredientService(repo).Create(ctx, user.ID, meals.IngredientInput{
		Name: "Oats", ServingSizeGrams: 100, Per100g: meals.Macros{Calories: 380, ProteinG: 13, FatG: 7, CarbG: 67},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Half past midnight on a Thursday in Lisbon, when it is still Wednesday
	// in UTC.
	now := time.Date(2026, 9, 24, 0, 30, 0, 0, user.Location())
	plan, err := plans.CreatePlan(ctx, user.ID, meals.MealPlanInput{
		Name: "Cut", Settings: meal.PlanSettings{Type: meal.MidCarb, Mode: meal.Advanced}, Weekdays: []time.Weekday{time.Thursday},
	}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	breakfast, err := plans.AddMeal(ctx, plan.Days[0].ID, user.ID, "Breakfast")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = plans.AddMeal(ctx, plan.Days[0].ID, user.ID, "Lunch"); err != nil {
		t.Fatal(err)
	}
	eggs, err := plans.AddOption(ctx, user.ID, plan.ID, breakfast.ID, "Eggs")
	if err != nil {
		t.Fatal(err)
	}

	tap := meals.LogMealInput{ID: uuid.New(), MealID: eggs.ID, LogDate: now}
	first, err := log.LogMeal(ctx, user.ID, tap)
	if err != nil {
		t.Fatal(err)
	}
	again, err := log.LogMeal(ctx, user.ID, tap)
	if err != nil || again.ID != first.ID {
		t.Fatalf("the same tap again: %+v, %v, want the first entry", again, err)
	}
	second, err := log.LogMeal(ctx, user.ID, meals.LogMealInput{MealID: breakfast.ID, LogDate: now})
	if err != nil {
		t.Fatal(err)
	}
	snack, err := log.LogIngredient(ctx, user.ID, meals.LogIngredientInput{IngredientID: oats.ID, QuantityGrams: 100, LogDate: now})
	if err != nil {
		t.Fatal(err)
	}

	got, err := meals.NewTodayService(plans, log, goalOf2000{}, syncedFood{Calories: 200}).Today(ctx, user, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Slots) != 2 || got.Slots[0].Entry == nil || got.Slots[0].Entry.ID != first.ID || got.Slots[1].Entry != nil {
		t.Errorf("slots = %+v, want breakfast eaten as its eggs option and lunch open", got.Slots)
	}
	if len(got.Others) != 2 || got.Others[0].ID != second.ID || got.Others[1].ID != snack.ID {
		t.Errorf("others = %+v, want the second helping and the oats", got.Others)
	}
	if got.Eaten.Calories != 580 || got.Synced.Calories != 200 || got.Goal == nil || got.Goal.Calories != 2000 {
		t.Errorf("eaten %v, synced %v, goal %v", got.Eaten.Calories, got.Synced.Calories, got.Goal)
	}

	friday, err := meals.NewTodayService(plans, log, goalOf2000{}, nil).Today(ctx, user, now.AddDate(0, 0, 1))
	if err != nil || friday.Plan == nil || len(friday.Slots) != 0 || len(friday.Others) != 0 {
		t.Errorf("a day the plan does not have: %+v, %v", friday, err)
	}

	// The answer to the first send was lost, and the plan is gone by the second.
	if err = plans.DeletePlan(ctx, plan.ID, user.ID); err != nil {
		t.Fatal(err)
	}
	if again, err = log.LogMeal(ctx, user.ID, tap); err != nil || again.ID != first.ID {
		t.Errorf("the same tap after the plan was deleted: %+v, %v", again, err)
	}
}

// An id names one person's entry: nobody else learns what is behind it.
func TestALogIDIsOnePersons(t *testing.T) {
	t.Parallel()

	pool := testdb.New(t)
	ctx := context.Background()
	user, stranger := newUser(t, pool, "a@north.test"), newUser(t, pool, "b@north.test")
	repo := meals.NewRepository(pool)
	e := meals.FoodLogEntry{ID: uuid.New(), UserID: user.ID, LogDate: time.Now(), Label: "Soup"}
	if _, inserted, err := repo.InsertFoodLogOnce(ctx, e); err != nil || !inserted {
		t.Fatalf("inserted %v, %v", inserted, err)
	}
	e.UserID = stranger.ID
	if got, inserted, err := repo.InsertFoodLogOnce(ctx, e); !apperr.Is(err, apperr.ErrNotFound) || inserted || got.Label != "" {
		t.Errorf("a stranger's use of the id: %+v, %v, %v", got, inserted, err)
	}
}
