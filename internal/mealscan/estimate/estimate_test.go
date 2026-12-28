package estimate

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"testing"

	apperr "github.com/NorthAIProject/north-client/internal/shared/errors"
	"github.com/NorthAIProject/north-client/internal/shared/i18n"
)

const salmonArgs = `{"name":"Grilled salmon bowl","confidence":"medium","notes":"Oil is a guess.",
	"items":[
		{"name":"Salmon","grams":140,"protein_g":29,"carb_g":0,"fat_g":19,"alcohol_g":0},
		{"name":"Rice, cooked","grams":180,"protein_g":5,"carb_g":51,"fat_g":0.5,"alcohol_g":0},
		{"name":"Oil, added","grams":8,"protein_g":0,"carb_g":0,"fat_g":8,"alcohol_g":0}]}`

func near(got, want float64) bool { return math.Abs(got-want) < 0.01 }

func TestParseCallSumsTheItemsItself(t *testing.T) {
	t.Parallel()

	e, err := ParseCall(json.RawMessage(salmonArgs))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	total := e.Total()
	// 34 g protein, 51 g carbs, 27.5 g fat.
	if !near(total.ProteinG, 34) || !near(total.CarbG, 51) || !near(total.FatG, 27.5) || !near(total.Calories, 34*4+51*4+27.5*9) {
		t.Errorf("total = %+v", total)
	}
}

func TestAlcoholCountsTowardCalories(t *testing.T) {
	t.Parallel()

	wine := Item{Name: "Red wine", Grams: 150, CarbG: 4, AlcoholG: 15}
	if got := wine.Macros().Calories; !near(got, 4*4+15*7) {
		t.Errorf("calories = %.1f", got)
	}
}

func TestCleanDropsWhatCannotBeLogged(t *testing.T) {
	t.Parallel()

	e := Estimate{
		Name:       "  Plate  ",
		Confidence: "certain",
		Items: []Item{
			{Name: "", Grams: 100, ProteinG: 10},
			{Name: "Ghost", Grams: 0},
			{Name: "Broken", Grams: math.NaN()},
			{Name: "Whale", Grams: 90_000, ProteinG: 20_000},
			{Name: "Impossible", Grams: 100, ProteinG: 80, CarbG: 80, FatG: 40},
			{Name: "Negative", Grams: 50, ProteinG: -5, CarbG: 10},
		},
	}.Clean()

	if e.Name != "Plate" || e.Confidence != ConfidenceLow {
		t.Errorf("name %q confidence %q", e.Name, e.Confidence)
	}
	if len(e.Items) != 3 {
		t.Fatalf("kept %d items, want 3: %+v", len(e.Items), e.Items)
	}
	if whale := e.Items[0]; whale.Grams != MaxGrams || whale.ProteinG > MaxGrams {
		t.Errorf("an item over the limit was not scaled down: %+v", whale)
	}
	if imp := e.Items[1]; !near(imp.ProteinG+imp.CarbG+imp.FatG, 100) {
		t.Errorf("nutrients outweigh the food: %+v", imp)
	}
	if neg := e.Items[2]; neg.ProteinG != 0 || neg.CarbG != 10 {
		t.Errorf("negative grams survived: %+v", neg)
	}
}

func TestCleanCapsTheNumberOfItems(t *testing.T) {
	t.Parallel()

	var e Estimate
	for range MaxItems + 5 {
		e.Items = append(e.Items, Item{Name: "Pea", Grams: 1})
	}
	if got := len(e.Clean().Items); got != MaxItems {
		t.Errorf("kept %d items, want %d", got, MaxItems)
	}
}

func TestParseCallRefusesAnEmptyPlate(t *testing.T) {
	t.Parallel()

	for _, raw := range []string{``, `not json`, `{}`, `{"name":"Soup","items":[]}`, `{"name":"","items":[{"name":"Rice","grams":100}]}`} {
		if _, err := ParseCall(json.RawMessage(raw)); !apperr.Is(err, apperr.ErrValidation) {
			t.Errorf("ParseCall(%q) err = %v, want a validation error", raw, err)
		}
	}
}

// What a person edited is refused, not quietly changed to something they did
// not type.
func TestValidateRefusesRatherThanChanges(t *testing.T) {
	t.Parallel()

	good := Item{Name: "Rice", Grams: 100, CarbG: 28}
	for name, e := range map[string]Estimate{
		"no name":        {Items: []Item{good}},
		"long name":      {Name: strings.Repeat("a", MaxNameRunes+1), Items: []Item{good}},
		"no items":       {Name: "Rice"},
		"too heavy":      {Name: "Rice", Items: []Item{{Name: "Rice", Grams: MaxGrams + 1}}},
		"weightless":     {Name: "Rice", Items: []Item{{Name: "Rice", Grams: 0}}},
		"nameless item":  {Name: "Rice", Items: []Item{{Grams: 10}}},
		"negative":       {Name: "Rice", Items: []Item{{Name: "Rice", Grams: 10, FatG: -1}}},
		"more than food": {Name: "Rice", Items: []Item{{Name: "Rice", Grams: 10, FatG: 30}}},
		"infinite":       {Name: "Rice", Items: []Item{{Name: "Rice", Grams: 10, FatG: math.Inf(1)}}},
	} {
		if err := e.Validate(); !apperr.Is(err, apperr.ErrValidation) {
			t.Errorf("%s: err = %v, want a validation error", name, err)
		}
	}
	if err := (Estimate{Name: "Rice", Items: []Item{good}}).Validate(); err != nil {
		t.Errorf("a good plate was refused: %v", err)
	}
}

// Everything Clean lets through has to be something Validate accepts: the app
// sends back what the server estimated.
func TestCleanedEstimatesValidate(t *testing.T) {
	t.Parallel()

	e := Estimate{Name: strings.Repeat("ã", 400), Items: []Item{
		{Name: strings.Repeat("b", 400), Grams: 3, ProteinG: 1, CarbG: 1, FatG: 9},
		{Name: "Whale", Grams: 90_000, ProteinG: 20_000},
	}}.Clean()
	if err := e.Validate(); err != nil {
		t.Errorf("validate after clean: %v", err)
	}
}

func TestSentencesNameThePlateInEachLanguage(t *testing.T) {
	t.Parallel()

	e, err := ParseCall(json.RawMessage(salmonArgs))
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, locale := range []string{"en", "es", "pt-PT", "pt-BR"} {
		ctx := i18n.WithLocale(context.Background(), locale)
		for _, got := range []string{e.Added(ctx), e.Declined(ctx), e.Proposed(ctx)} {
			if !strings.Contains(got, "Grilled salmon bowl") || !strings.Contains(got, "588") {
				t.Errorf("%s: %q does not say what was on the plate", locale, got)
			}
		}
		seen[e.Added(ctx)] = true
	}
	if len(seen) < 3 {
		t.Errorf("only %d distinct translations", len(seen))
	}
}
