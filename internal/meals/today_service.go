package meals

import (
	"context"
	"time"

	"github.com/google/uuid"

	apperr "github.com/NorthAIProject/north-client/internal/shared/errors"
	"github.com/NorthAIProject/north-client/internal/users"
)

// SyncedFood is food logged in another app and synced from the phone, which
// My Day counts on top of this app's log.
type SyncedFood interface {
	SyncedFood(ctx context.Context, userID uuid.UUID, date time.Time) (Macros, error)
}

// TodayService puts the followed plan beside what was eaten.
type TodayService struct {
	plans  *MealPlanService
	log    *FoodLogService
	goals  MacroGoalLookup
	synced SyncedFood
}

func NewTodayService(plans *MealPlanService, log *FoodLogService, goals MacroGoalLookup, synced SyncedFood) *TodayService {
	return &TodayService{plans: plans, log: log, goals: goals, synced: synced}
}

// Today is one day of eating: what the plan offers and what was eaten.
type Today struct {
	Date time.Time
	// Goal is nil until there is a macro goal.
	Goal *Macros
	// Eaten is every entry and Synced together, the same sum My Day shows.
	Eaten  Macros
	Synced Macros
	// Plan is the followed plan, nil without any.
	Plan *MealPlan
	// Slots are the plan's meals for this weekday, none when it has no such day.
	Slots []TodaySlot
	// Others are the entries no slot shows, so nothing counted is hidden.
	Others []FoodLogEntry
}

// TodaySlot is one planned meal and the entry that ate it, if one did.
type TodaySlot struct {
	Meal  Meal
	Entry *FoodLogEntry
}

// Today reads user's day at now.
func (s *TodayService) Today(ctx context.Context, user users.User, now time.Time) (Today, error) {
	now = now.In(user.Location())
	out := Today{Date: now}

	entries, err := s.log.Day(ctx, user.ID, now)
	if err != nil {
		return Today{}, err
	}
	for _, e := range entries {
		out.Eaten = out.Eaten.Add(e.Macros)
	}
	if s.synced != nil {
		if out.Synced, err = s.synced.SyncedFood(ctx, user.ID, now); err != nil {
			return Today{}, err
		}
		out.Eaten = out.Eaten.Add(out.Synced)
	}

	goal, err := s.goals.Current(ctx, user.ID)
	switch {
	case err == nil:
		out.Goal = &Macros{Calories: goal.CalorieGoal, ProteinG: goal.ProteinG, FatG: goal.FatG, CarbG: goal.CarbG}
	case !apperr.Is(err, apperr.ErrNotFound):
		return Today{}, err
	}

	plan, err := s.plans.FollowedPlan(ctx, user.ID)
	switch {
	case err == nil:
		out.Plan = &plan
		out.Slots, out.Others = matchSlots(plan, now.Weekday(), entries)
	case apperr.Is(err, apperr.ErrNotFound):
		out.Others = entries
	default:
		return Today{}, err
	}
	return out, nil
}

// matchSlots gives each of the weekday's meals the first entry that logged one
// of its options. A second helping stays in others, where it can be seen and
// taken back on its own.
func matchSlots(plan MealPlan, weekday time.Weekday, entries []FoodLogEntry) (slots []TodaySlot, others []FoodLogEntry) {
	slotOf := map[uuid.UUID]int{}
	for _, d := range plan.Days {
		if d.Weekday != weekday {
			continue
		}
		for _, m := range d.Meals {
			for _, option := range m.Options() {
				slotOf[option.ID] = len(slots)
			}
			slots = append(slots, TodaySlot{Meal: m})
		}
	}
	for _, e := range entries {
		if e.MealID != nil {
			if i, ok := slotOf[*e.MealID]; ok && slots[i].Entry == nil {
				slots[i].Entry = &e
				continue
			}
		}
		others = append(others, e)
	}
	return slots, others
}
