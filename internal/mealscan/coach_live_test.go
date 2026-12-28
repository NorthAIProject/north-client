//go:build live

package mealscan_test

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/NorthAIProject/north-client/internal/agent"
	"github.com/NorthAIProject/north-client/internal/ai"
	"github.com/NorthAIProject/north-client/internal/ai/eval"
	"github.com/NorthAIProject/north-client/internal/coach"
	"github.com/NorthAIProject/north-client/internal/meals"
	"github.com/NorthAIProject/north-client/internal/mealscan/estimate"
	"github.com/NorthAIProject/north-client/internal/users"
)

// maxCoachPhotos keeps this to a few paid calls of each kind. Whether the card
// appears is a yes or a no; how good its numbers are is TestAccuracyLive's job.
const maxCoachPhotos = 5

// TestCoachOffersAPlateLive sends photos to the coach, with its real prompt and
// the real tool descriptions, and checks that a plate gets a card and anything
// else does not. The two pull in different directions: the prompt says every
// photo of food, and the description, which outside agents read too, is
// stricter.
//
// Uses the folder TestAccuracyLive describes. Costs money.
func TestCoachOffersAPlateLive(t *testing.T) {
	dir := os.Getenv("MEAL_SCAN_PHOTOS")
	if dir == "" {
		t.Skip("MEAL_SCAN_PHOTOS not set; skipping the coach run")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "plates.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		File     string  `json:"file"`
		Calories float64 `json:"calories"`
	}
	if err = json.Unmarshal(raw, &cases); err != nil {
		t.Fatalf("plates.json: %v", err)
	}

	client := eval.Provider(t)
	system, err := coach.NewPromptBuilder().Coach(&coach.Context{
		User: users.User{DisplayName: "Ana", Timezone: "Europe/Lisbon", Locale: users.LocaleDefault}, LocalTime: time.Now(),
	})
	if err != nil {
		t.Fatal(err)
	}
	// Built only for their descriptions; nothing here runs a tool.
	tools := agent.Build(agent.Services{
		FoodLog: meals.NewFoodLogService(nil), Ingredients: meals.NewIngredientService(nil), Users: users.NewService(nil),
	}).Tools()

	asked := map[bool]int{}
	for _, c := range cases {
		food := c.Calories > 0
		if asked[food] == maxCoachPhotos {
			continue
		}
		asked[food]++
		photo, err := os.ReadFile(filepath.Join(dir, c.File))
		if err != nil {
			t.Fatal(err)
		}
		// "What is this?" and not "I ate this": the card must not depend on
		// them saying so.
		ch, err := client.Chat(eval.Context(t), ai.Request{
			System: system, Tools: tools,
			Messages: []ai.Message{{Role: ai.RoleUser, Parts: []ai.Part{
				{InlineData: photo, MIMEType: http.DetectContentType(photo)}, ai.TextPart("What is this?"),
			}}},
		})
		if err != nil {
			t.Fatalf("%s: %v", c.File, err)
		}
		offered := false
		for chunk := range ch {
			if chunk.Err != nil {
				t.Fatalf("%s: %v", c.File, chunk.Err)
			}
			for _, call := range chunk.ToolCalls {
				offered = offered || call.Name == estimate.ToolName
			}
		}
		if offered != food {
			t.Errorf("%s: card offered = %v, want %v", c.File, offered, food)
		}
	}
	if asked[true] == 0 || asked[false] == 0 {
		t.Errorf("the set needs photos with food and without; it has %d and %d", asked[true], asked[false])
	}
}
