package meals_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/NorthAIProject/north-client/internal/meals"
	"github.com/NorthAIProject/north-client/internal/mealscan/estimate"
	"github.com/NorthAIProject/north-client/internal/shared/database/testdb"
	apperr "github.com/NorthAIProject/north-client/internal/shared/errors"
)

type countingHook struct{ calls int }

func (h *countingHook) OnMealLogged(context.Context, uuid.UUID) error {
	h.calls++
	return nil
}

// One plate is one entry with its own totals, however many times Add is sent,
// and taking it back takes all of it back.
func TestLogEstimateIsOneEntryPerPlate(t *testing.T) {
	t.Parallel()

	pool := testdb.New(t)
	ctx := context.Background()
	user := newUser(t, pool, "fernando@north.test")
	stranger := newUser(t, pool, "stranger@north.test")
	hook := &countingHook{}
	svc := meals.NewFoodLogService(meals.NewRepository(pool)).WithSync(hook)

	today := time.Now()
	in := meals.LogEstimateInput{
		ID: uuid.New(), LogDate: today,
		Estimate: estimate.Estimate{Name: " Lasagne ", Items: []estimate.Item{
			{Name: "Lasagne", Grams: 300, ProteinG: 20, CarbG: 40, FatG: 20},
			{Name: "Red wine", Grams: 150, CarbG: 4, AlcoholG: 15},
		}},
	}
	for range 2 {
		if err := svc.LogEstimate(ctx, user.ID, in); err != nil {
			t.Fatalf("log: %v", err)
		}
	}

	entries, err := svc.Day(ctx, user.ID, today)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Label != "Lasagne" || entries[0].MealID != nil || entries[0].IngredientID != nil {
		t.Fatalf("entries = %+v, want the one lasagne", entries)
	}
	want := 20*4.0 + 44*4 + 20*9 + 15*7
	if totals, _ := svc.DailyTotals(ctx, user.ID, today); !within(totals.Calories, want, 0.01) {
		t.Errorf("the day holds %.1f kcal, want %.1f", totals.Calories, want)
	}
	if hook.calls != 1 {
		t.Errorf("the reminder hook ran %d times, want 1", hook.calls)
	}

	// Somebody else sending the same id changes nobody's day, and is told so.
	if err = svc.LogEstimate(ctx, stranger.ID, in); !apperr.Is(err, apperr.ErrNotFound) {
		t.Errorf("a stranger's use of the id: %v, want not found", err)
	}
	if theirs, _ := svc.Day(ctx, stranger.ID, today); len(theirs) != 0 {
		t.Errorf("the stranger's day holds %+v", theirs)
	}

	if err = svc.Delete(ctx, in.ID, user.ID); err != nil {
		t.Fatal(err)
	}
	if left, _ := svc.Day(ctx, user.ID, today); len(left) != 0 {
		t.Errorf("deleting left %+v", left)
	}
}

func TestLogEstimateRefusesWhatIsNoMeal(t *testing.T) {
	t.Parallel()

	// No repository: a refusal must come before anything is written.
	svc := meals.NewFoodLogService(nil)
	rice := []estimate.Item{{Name: "Rice", Grams: 100, CarbG: 28}}
	for name, in := range map[string]meals.LogEstimateInput{
		"no id":    {Estimate: estimate.Estimate{Name: "Rice", Items: rice}},
		"no items": {ID: uuid.New(), Estimate: estimate.Estimate{Name: "Rice"}},
	} {
		if err := svc.LogEstimate(context.Background(), uuid.New(), in); !apperr.Is(err, apperr.ErrValidation) {
			t.Errorf("%s: err = %v, want a validation error", name, err)
		}
	}
}
