// Package estimate is a plate of food as read off a photo: what is on it, how
// much of it, and what that adds up to.
//
// A leaf. The coach draws a proposed meal from these shapes and the meals
// slice logs one, and meals already imports the coach, so neither can own them.
package estimate

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"

	"github.com/NorthAIProject/north-client/internal/ai"
	"github.com/NorthAIProject/north-client/internal/meals/meal"
	apperr "github.com/NorthAIProject/north-client/internal/shared/errors"
	"github.com/NorthAIProject/north-client/internal/shared/i18n"
)

// ToolName is the capability that logs a photographed plate. Declared here, on
// the side both the coach and internal/agent can reach.
const ToolName = "log_meal_estimate"

const (
	// MaxItems and MaxGrams match what log_food accepts.
	MaxItems = 15
	MaxGrams = 2000

	// MaxNameRunes keeps a dish name to one line of a food log.
	MaxNameRunes = 80

	maxNotesRunes = 200

	kcalPerGramAlcohol = 7

	// weightTolerance lets nutrients weigh slightly more than the food:
	// rounding each to a tenth can do that to a spoon of oil.
	weightTolerance = 1.05
)

// How well the photo shows the plate.
const (
	ConfidenceLow    = "low"
	ConfidenceMedium = "medium"
	ConfidenceHigh   = "high"
)

// Confidences is the set offered to the model.
var Confidences = []string{ConfidenceLow, ConfidenceMedium, ConfidenceHigh}

// Item is one food on the plate and what this portion of it holds.
type Item struct {
	Name     string  `json:"name"`
	Grams    float64 `json:"grams"`
	ProteinG float64 `json:"protein_g"`
	CarbG    float64 `json:"carb_g"`
	FatG     float64 `json:"fat_g"`

	// AlcoholG is only here for its calories: a log keeps no alcohol, but a
	// glass of wine without it would read as almost nothing.
	AlcoholG float64 `json:"alcohol_g"`
}

// Macros is the portion's nutrients. Calories are worked out here and never
// taken from the model, which does the arithmetic less reliably than the food.
func (i Item) Macros() meal.Macros {
	m := meal.MacrosFromGrams(i.ProteinG, i.FatG, i.CarbG)
	m.Calories += i.AlcoholG * kcalPerGramAlcohol
	return m
}

func (i Item) nutrientGrams() float64 { return i.ProteinG + i.CarbG + i.FatG + i.AlcoholG }

func (i Item) scaled(by float64) Item {
	i.ProteinG *= by
	i.CarbG *= by
	i.FatG *= by
	i.AlcoholG *= by
	return i
}

// Estimate is a whole plate.
type Estimate struct {
	Name       string `json:"name"`
	Items      []Item `json:"items"`
	Confidence string `json:"confidence"`
	Notes      string `json:"notes"`
}

// Total is every item added up.
func (e Estimate) Total() meal.Macros {
	var total meal.Macros
	for _, item := range e.Items {
		total = total.Add(item.Macros())
	}
	return total
}

// Clean makes a model's reading usable: it drops what is not a portion of
// something and brings impossible amounts back within reach. For what a person
// typed, use Validate, which refuses instead.
func (e Estimate) Clean() Estimate {
	out := Estimate{
		Name:       clip(e.Name, MaxNameRunes),
		Notes:      clip(e.Notes, maxNotesRunes),
		Confidence: strings.ToLower(strings.TrimSpace(e.Confidence)),
		Items:      make([]Item, 0, len(e.Items)),
	}
	switch out.Confidence {
	case ConfidenceLow, ConfidenceMedium, ConfidenceHigh:
	default:
		out.Confidence = ConfidenceLow
	}

	for _, item := range e.Items {
		item.Name = clip(item.Name, MaxNameRunes)
		if item.Name == "" || !finite(item.Grams) || item.Grams <= 0 {
			continue
		}
		for _, g := range []*float64{&item.ProteinG, &item.CarbG, &item.FatG, &item.AlcoholG} {
			if !finite(*g) || *g < 0 {
				*g = 0
			}
		}
		if item.Grams > MaxGrams {
			item = item.scaled(MaxGrams / item.Grams)
			item.Grams = MaxGrams
		}
		if n := item.nutrientGrams(); n > item.Grams {
			item = item.scaled(item.Grams / n)
		}
		out.Items = append(out.Items, item)
		if len(out.Items) == MaxItems {
			break
		}
	}
	return out
}

// Loggable reports whether there is a named plate with something on it.
func (e Estimate) Loggable() bool { return e.Name != "" && len(e.Items) > 0 }

// Validate refuses a plate that cannot be logged as it stands.
func (e Estimate) Validate() error {
	name := strings.TrimSpace(e.Name)
	if name == "" || len([]rune(name)) > MaxNameRunes {
		return apperr.Wrap(apperr.ErrValidation, "the meal needs a name of at most %d characters", MaxNameRunes)
	}
	if len(e.Items) == 0 || len(e.Items) > MaxItems {
		return apperr.Wrap(apperr.ErrValidation, "a meal holds between 1 and %d foods", MaxItems)
	}
	for _, item := range e.Items {
		if itemName := strings.TrimSpace(item.Name); itemName == "" || len([]rune(itemName)) > MaxNameRunes {
			return apperr.Wrap(apperr.ErrValidation, "every food needs a name of at most %d characters", MaxNameRunes)
		}
		if !finite(item.Grams) || item.Grams <= 0 || item.Grams > MaxGrams {
			return apperr.Wrap(apperr.ErrValidation, "%q needs a weight between 1 and %d g", item.Name, MaxGrams)
		}
		for _, g := range []float64{item.ProteinG, item.CarbG, item.FatG, item.AlcoholG} {
			if !finite(g) || g < 0 {
				return apperr.Wrap(apperr.ErrValidation, "%q has an amount that is not a number of grams", item.Name)
			}
		}
		if item.nutrientGrams() > item.Grams*weightTolerance {
			return apperr.Wrap(apperr.ErrValidation, "%q holds more nutrients than it weighs", item.Name)
		}
	}
	return nil
}

// ParseCall reads a log_meal_estimate call's arguments.
//
// Used twice with the same answer: by the approval card, to show the plate
// before anything is stored, and by the capability once the person agreed.
func ParseCall(raw json.RawMessage) (Estimate, error) {
	var e Estimate
	if err := json.Unmarshal(raw, &e); err != nil {
		return Estimate{}, apperr.Wrap(apperr.ErrValidation, "those arguments were not the shape %s expects", ToolName)
	}
	e = e.Clean()
	if !e.Loggable() {
		return Estimate{}, apperr.Wrap(apperr.ErrValidation, "name the meal and give at least one food with its weight in grams")
	}
	return e, nil
}

// Properties is the schema of an estimate's fields, shared by the coach's tool
// and the photo scan so the two cannot describe a plate differently.
func Properties() map[string]*ai.Schema {
	return map[string]*ai.Schema{
		"name": ai.String("the dish as a person would call it, in their language, such as 'Grilled salmon bowl'"),
		"items": ai.Array("every food on the plate, cooking oil, butter, dressing and sauce included as items of their own",
			ai.Object("one food as served", map[string]*ai.Schema{
				"name":      ai.String("the food, in the person's language, saying whether it is cooked where that matters"),
				"grams":     ai.Number("weight of this portion as served, in grams"),
				"protein_g": ai.Number("protein in this portion, in grams"),
				"carb_g":    ai.Number("carbohydrate in this portion, in grams"),
				"fat_g":     ai.Number("fat in this portion, in grams"),
				"alcohol_g": ai.Number("pure alcohol in this portion, in grams; 0 for food"),
			}, "name", "grams", "protein_g", "carb_g", "fat_g", "alcohol_g")),
		"confidence": ai.Enum("how well the portions can be judged", Confidences...),
		"notes":      ai.String("one short neutral line on what was hard to judge, in the person's language; empty when nothing was"),
	}
}

// Required is every field of Properties: OpenAI's strict mode refuses a schema
// with optional ones.
var Required = []string{"name", "items", "confidence", "notes"}

// Proposed is the plate in words, for a client that has no card for one: what
// would be added, then each food with its weight.
func (e Estimate) Proposed(ctx context.Context) string {
	lines := make([]string, 0, len(e.Items)+1)
	lines = append(lines, e.line(ctx, "meal.estimate.proposed"))
	for _, item := range e.Items {
		lines = append(lines, fmt.Sprintf("%s: %d g", item.Name, whole(item.Grams)))
	}
	return strings.Join(lines, "\n")
}

// Added is what the coach says once the plate is in the log.
func (e Estimate) Added(ctx context.Context) string { return e.line(ctx, "meal.estimate.added") }

// Declined is what the coach says when the person left it out. It repeats the
// numbers, because they were the answer to the photo and the card is gone.
func (e Estimate) Declined(ctx context.Context) string { return e.line(ctx, "meal.estimate.declined") }

func (e Estimate) line(ctx context.Context, key string) string {
	total := e.Total()
	return i18n.Tf(ctx, key, e.Name, whole(total.Calories), whole(total.ProteinG), whole(total.CarbG), whole(total.FatG))
}

func whole(v float64) int { return int(math.Round(v)) }

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

func clip(s string, limit int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > limit {
		return strings.TrimSpace(string(r[:limit]))
	}
	return s
}
