package meals

import (
	"context"
	"strings"
	"time"

	"github.com/FACorreiaa/go-utils/pkg/util"
	"github.com/google/uuid"

	"github.com/NorthAIProject/north-client/internal/awards/award"
	"github.com/NorthAIProject/north-client/internal/mealscan/estimate"
	apperr "github.com/NorthAIProject/north-client/internal/shared/errors"
)

// SyncHook is told when food is logged, so meal reminders already sent to a
// chat or the bell can be marked done.
type SyncHook interface {
	OnMealLogged(ctx context.Context, userID uuid.UUID) error
}

type FoodLogService struct {
	repo   Repository
	sync   SyncHook
	awards Awards
}

// Awards checks a person's badges after a write. awards.Service satisfies it.
type Awards interface {
	Check(ctx context.Context, userID uuid.UUID, at time.Time, areas ...award.Area)
}

func NewFoodLogService(repo Repository) *FoodLogService {
	return &FoodLogService{repo: repo}
}

func (s *FoodLogService) WithSync(hook SyncHook) *FoodLogService {
	s.sync = hook
	return s
}

func (s *FoodLogService) WithAwards(a Awards) *FoodLogService {
	s.awards = a
	return s
}

type LogMealInput struct {
	// ID names the entry when the client chose one, so a tap sent twice logs
	// once. Zero makes a new one.
	ID      uuid.UUID
	MealID  uuid.UUID
	LogDate time.Time
}

type LogIngredientInput struct {
	// ID is LogMealInput's.
	ID            uuid.UUID
	IngredientID  uuid.UUID
	QuantityGrams float64
	LogDate       time.Time
}

// LogMeal records that the user ate a meal from one of their plans today (or
// on LogDate), snapshotting the meal's current total macros. An alternative
// option logs as itself, under its label and with its own totals.
func (s *FoodLogService) LogMeal(ctx context.Context, userID uuid.UUID, in LogMealInput) (FoodLogEntry, error) {
	if in.LogDate.IsZero() {
		in.LogDate = time.Now()
	}

	if entry, found, err := s.loggedBefore(ctx, userID, in.ID); found || err != nil {
		return entry, err
	}
	meal, err := s.repo.GetMeal(ctx, in.MealID, userID)
	if err != nil {
		return FoodLogEntry{}, err
	}

	return s.logOnce(ctx, FoodLogEntry{
		ID: in.ID, UserID: userID, LogDate: in.LogDate,
		MealID: &meal.ID, Label: meal.DisplayName(), Macros: meal.TotalMacros,
	})
}

// LogIngredient records an ad-hoc ingredient + quantity not tied to any meal
// plan, snapshotting the macros for that quantity.
func (s *FoodLogService) LogIngredient(ctx context.Context, userID uuid.UUID, in LogIngredientInput) (FoodLogEntry, error) {
	if in.LogDate.IsZero() {
		in.LogDate = time.Now()
	}
	if in.QuantityGrams <= 0 {
		return FoodLogEntry{}, apperr.Wrap(apperr.ErrValidation, "enter a quantity greater than zero")
	}

	if entry, found, err := s.loggedBefore(ctx, userID, in.ID); found || err != nil {
		return entry, err
	}
	ingredient, err := s.repo.GetIngredient(ctx, in.IngredientID, userID)
	if err != nil {
		return FoodLogEntry{}, err
	}

	return s.logOnce(ctx, FoodLogEntry{
		ID: in.ID, UserID: userID, LogDate: in.LogDate,
		IngredientID: &ingredient.ID, QuantityGrams: util.Ptr(in.QuantityGrams),
		Label: ingredient.Name, Macros: ingredient.MacrosFor(in.QuantityGrams),
	})
}

// loggedBefore is the entry an earlier send of the same tap wrote. It is asked
// before the meal is read, which may have been deleted since.
func (s *FoodLogService) loggedBefore(ctx context.Context, userID, id uuid.UUID) (FoodLogEntry, bool, error) {
	if id == uuid.Nil {
		return FoodLogEntry{}, false, nil
	}
	entry, err := s.repo.FoodLog(ctx, id, userID)
	if apperr.Is(err, apperr.ErrNotFound) {
		return FoodLogEntry{}, false, nil
	}
	return entry, err == nil, err
}

// logOnce writes an entry and tells the hooks, once per entry id.
func (s *FoodLogService) logOnce(ctx context.Context, e FoodLogEntry) (FoodLogEntry, error) {
	if e.ID == uuid.Nil {
		e.ID = uuid.New()
	}
	entry, inserted, err := s.repo.InsertFoodLogOnce(ctx, e)
	if err != nil {
		return FoodLogEntry{}, err
	}
	if inserted {
		s.logged(ctx, e.UserID)
	}
	return entry, nil
}

// LogEstimateInput is a plate read off a photo that the person chose to add.
type LogEstimateInput struct {
	// ID names the entry, so adding the same plate twice logs it once.
	ID       uuid.UUID
	Estimate estimate.Estimate
	LogDate  time.Time
}

// LogEstimate records a photographed plate as one entry with its estimated
// totals. It has no meal or ingredient behind it: a cooked dish is rarely in
// the catalog, and one entry per plate is one thing to undo.
func (s *FoodLogService) LogEstimate(ctx context.Context, userID uuid.UUID, in LogEstimateInput) error {
	if in.LogDate.IsZero() {
		in.LogDate = time.Now()
	}
	if in.ID == uuid.Nil {
		return apperr.Wrap(apperr.ErrValidation, "the entry needs an id")
	}
	if err := in.Estimate.Validate(); err != nil {
		return err
	}

	_, err := s.logOnce(ctx, FoodLogEntry{
		ID: in.ID, UserID: userID, LogDate: in.LogDate,
		Label: strings.TrimSpace(in.Estimate.Name), Macros: in.Estimate.Total(),
	})
	return err
}

// logged tells the sync hook. The meal is saved either way; the hook logs its
// own failures, so there is nothing for the caller to do with one.
func (s *FoodLogService) logged(ctx context.Context, userID uuid.UUID) {
	if s.sync != nil {
		_ = s.sync.OnMealLogged(ctx, userID)
	}
	if s.awards != nil {
		s.awards.Check(ctx, userID, time.Now(), award.Nutrition)
	}
}

func (s *FoodLogService) Delete(ctx context.Context, id, userID uuid.UUID) error {
	return s.repo.DeleteFoodLog(ctx, id, userID)
}

func (s *FoodLogService) Day(ctx context.Context, userID uuid.UUID, date time.Time) ([]FoodLogEntry, error) {
	return s.repo.FoodLogsByDate(ctx, userID, date)
}

func (s *FoodLogService) Range(ctx context.Context, userID uuid.UUID, from, to time.Time) ([]FoodLogEntry, error) {
	return s.repo.FoodLogsByRange(ctx, userID, from, to)
}

func (s *FoodLogService) DailyTotals(ctx context.Context, userID uuid.UUID, date time.Time) (Macros, error) {
	return s.repo.DailyTotals(ctx, userID, date)
}
