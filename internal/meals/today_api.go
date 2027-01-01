package meals

import (
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/labstack/echo/v5"

	"github.com/NorthAIProject/north-client/internal/auth"
	"github.com/NorthAIProject/north-client/internal/shared/httpx"
	"github.com/NorthAIProject/north-client/internal/shared/i18n"
)

// NutritionToday is the Meals page: the followed plan's meals for today, each
// with its entry once eaten, and the totals My Day shows.
type NutritionToday struct {
	// Date is today in the person's zone.
	Date   string      `json:"date"`
	Target *MacrosView `json:"target,omitempty"`
	Totals MacrosView  `json:"totals"`
	// Synced is the part of Totals that came from another app.
	Synced *MacrosView  `json:"synced,omitempty"`
	Plan   *PlanSummary `json:"plan,omitempty"`
	Slots  []MealSlot   `json:"slots"`
	// Others are today's entries that belong to no slot.
	Others []FoodLogEntryView `json:"others"`
}

// MealSlot is one planned meal. Logging sends the id of the option eaten.
type MealSlot struct {
	MealNumber int              `json:"mealNumber"`
	Name       string           `json:"name"`
	Optional   bool             `json:"optional"`
	Options    []MealSlotOption `json:"options"`
	// Entry is set once one of the options was logged.
	Entry *FoodLogEntryView `json:"entry,omitempty"`
}

type MealSlotOption struct {
	ID     uuid.UUID  `json:"id"`
	Label  string     `json:"label,omitempty"`
	Macros MacrosView `json:"macros"`
}

// FollowPlanRequest names the meal plan to follow.
type FollowPlanRequest struct {
	PlanID uuid.UUID `json:"planId"`
}

func (a *API) showToday(c *echo.Context) error {
	ctx := c.Request().Context()
	today, err := a.today.Today(ctx, auth.MustUser(ctx), time.Now())
	if err != nil {
		return httpx.Fail(localize(ctx, err), i18n.T(ctx, "nutrition.api.log.load"))
	}
	return c.JSON(http.StatusOK, projectToday(today))
}

func (a *API) followPlan(c *echo.Context) error {
	ctx := c.Request().Context()
	var req FollowPlanRequest
	if err := readJSON(c, &req); err != nil {
		return err
	}
	if err := a.plans.FollowPlan(ctx, req.PlanID, auth.MustUser(ctx).ID); err != nil {
		return httpx.Fail(localize(ctx, err), i18n.T(ctx, "nutrition.api.plan.save"))
	}
	return a.showToday(c)
}

func projectToday(t Today) NutritionToday {
	out := NutritionToday{
		Date: t.Date.Format("2006-01-02"), Target: macrosViewPtr(t.Goal), Totals: MacrosView(t.Eaten),
		Slots: make([]MealSlot, 0, len(t.Slots)), Others: make([]FoodLogEntryView, 0, len(t.Others)),
	}
	if t.Synced != (Macros{}) {
		out.Synced = macrosViewPtr(&t.Synced)
	}
	if t.Plan != nil {
		plan := summarizePlan(*t.Plan)
		out.Plan = &plan
	}
	for _, s := range t.Slots {
		slot := MealSlot{MealNumber: s.Meal.MealNumber, Name: s.Meal.Name, Optional: s.Meal.Optional}
		for _, o := range s.Meal.Options() {
			slot.Options = append(slot.Options, MealSlotOption{ID: o.ID, Label: o.OptionLabel, Macros: MacrosView(o.TotalMacros)})
		}
		if s.Entry != nil {
			entry := projectLogEntry(*s.Entry)
			slot.Entry = &entry
		}
		out.Slots = append(out.Slots, slot)
	}
	for _, e := range t.Others {
		out.Others = append(out.Others, projectLogEntry(e))
	}
	return out
}
