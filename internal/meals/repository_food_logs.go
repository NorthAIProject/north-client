package meals

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	mealsdb "github.com/NorthAIProject/north-client/internal/meals/db"
	apperr "github.com/NorthAIProject/north-client/internal/shared/errors"
)

func (r *PostgresRepository) InsertFoodLog(ctx context.Context, userID uuid.UUID, logDate time.Time, mealID, ingredientID *uuid.UUID, quantityGrams *float64, label string, macros Macros) (FoodLogEntry, error) {
	row, err := r.q.InsertFoodLog(ctx, mealsdb.InsertFoodLogParams{
		UserID: userID, LogDate: toDate(logDate),
		MealID: mealID, IngredientID: ingredientID, QuantityGrams: quantityGrams,
		Label: label, Calories: macros.Calories, ProteinG: macros.ProteinG, FatG: macros.FatG, CarbsG: macros.CarbG,
	})
	if err != nil {
		return FoodLogEntry{}, apperr.Wrap(err, "insert food log")
	}
	return foodLogFromDB(row), nil
}

// FoodLog is one entry of userID's.
func (r *PostgresRepository) FoodLog(ctx context.Context, id, userID uuid.UUID) (FoodLogEntry, error) {
	row, err := r.q.GetFoodLog(ctx, mealsdb.GetFoodLogParams{ID: id, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) {
		return FoodLogEntry{}, apperr.ErrNotFound
	}
	if err != nil {
		return FoodLogEntry{}, apperr.Wrap(err, "get food log")
	}
	return foodLogFromDB(row), nil
}

// InsertFoodLogOnce writes e under the id it carries. When that id is already
// logged it reports false and returns the entry as it was first written;
// apperr.ErrNotFound if that one is somebody else's.
func (r *PostgresRepository) InsertFoodLogOnce(ctx context.Context, e FoodLogEntry) (FoodLogEntry, bool, error) {
	row, err := r.q.InsertFoodLogWithID(ctx, mealsdb.InsertFoodLogWithIDParams{
		ID: e.ID, UserID: e.UserID, LogDate: toDate(e.LogDate),
		MealID: e.MealID, IngredientID: e.IngredientID, QuantityGrams: e.QuantityGrams, Label: e.Label,
		Calories: e.Macros.Calories, ProteinG: e.Macros.ProteinG, FatG: e.Macros.FatG, CarbsG: e.Macros.CarbG,
	})
	if err == nil {
		return foodLogFromDB(row), true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return FoodLogEntry{}, false, apperr.Wrap(err, "insert food log")
	}
	first, err := r.FoodLog(ctx, e.ID, e.UserID)
	return first, false, err
}

func (r *PostgresRepository) DeleteFoodLog(ctx context.Context, id, userID uuid.UUID) error {
	return apperr.Wrap(r.q.DeleteFoodLog(ctx, mealsdb.DeleteFoodLogParams{ID: id, UserID: userID}), "delete food log")
}

func (r *PostgresRepository) FoodLogsByDate(ctx context.Context, userID uuid.UUID, date time.Time) ([]FoodLogEntry, error) {
	rows, err := r.q.ListFoodLogsByDate(ctx, mealsdb.ListFoodLogsByDateParams{UserID: userID, LogDate: toDate(date)})
	if err != nil {
		return nil, apperr.Wrap(err, "list food logs by date")
	}
	return foodLogsFromDB(rows), nil
}

func (r *PostgresRepository) FoodLogsByRange(ctx context.Context, userID uuid.UUID, from, to time.Time) ([]FoodLogEntry, error) {
	rows, err := r.q.ListFoodLogsByRange(ctx, mealsdb.ListFoodLogsByRangeParams{UserID: userID, LogDate: toDate(from), LogDate_2: toDate(to)})
	if err != nil {
		return nil, apperr.Wrap(err, "list food logs by range")
	}
	return foodLogsFromDB(rows), nil
}

func (r *PostgresRepository) DailyTotals(ctx context.Context, userID uuid.UUID, date time.Time) (Macros, error) {
	row, err := r.q.DailyFoodLogTotals(ctx, mealsdb.DailyFoodLogTotalsParams{UserID: userID, LogDate: toDate(date)})
	if err != nil {
		return Macros{}, apperr.Wrap(err, "daily food log totals")
	}
	return Macros{Calories: row.Calories, ProteinG: row.ProteinG, FatG: row.FatG, CarbG: row.CarbsG}, nil
}

func foodLogsFromDB(rows []mealsdb.FoodLog) []FoodLogEntry {
	out := make([]FoodLogEntry, 0, len(rows))
	for _, row := range rows {
		out = append(out, foodLogFromDB(row))
	}
	return out
}

func foodLogFromDB(row mealsdb.FoodLog) FoodLogEntry {
	return FoodLogEntry{
		ID: row.ID, UserID: row.UserID, LogDate: fromDate(row.LogDate),
		MealID: row.MealID, IngredientID: row.IngredientID, Label: row.Label,
		QuantityGrams: row.QuantityGrams,
		Macros:        Macros{Calories: row.Calories, ProteinG: row.ProteinG, FatG: row.FatG, CarbG: row.CarbsG},
		LoggedAt:      row.LoggedAt,
	}
}
