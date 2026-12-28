package messaging

import (
	"testing"

	"github.com/NorthAIProject/north-client/internal/ai"
	"github.com/NorthAIProject/north-client/internal/coach"
	"github.com/NorthAIProject/north-client/internal/mealscan/estimate"
)

// A chat has no edit button, so correcting a plate is a message. It must reach
// the coach instead of being asked for a yes or a no.
func TestCorrectsMeal(t *testing.T) {
	t.Parallel()

	plate := coach.PendingCall{Calls: []ai.ToolCall{{Name: estimate.ToolName}}}
	for text, want := range map[string]bool{
		"the rice was 200 g": true,
		"no, 200 g of rice":  true,
		"there was no oil":   true,
		"it had cheese too":  true,
		"":                   true, // another photo, sent without words
		"yes":                false,
		"yes please do":      false,
		// More words than most, and still a plain yes.
		"Yes, add it to today":   false,
		"yes, but 200 g of rice": true,
		"yes but with cheese":    true,
		"no thanks":              false,
		AnswerApprove:            false,
		AnswerDecline:            false,
	} {
		if got := correctsMeal(plate, text); got != want {
			t.Errorf("correctsMeal(%q) = %v, want %v", text, got, want)
		}
	}

	other := coach.PendingCall{Calls: []ai.ToolCall{{Name: "log_water"}}}
	if correctsMeal(other, "it was 200 ml") {
		t.Error("another write was treated as a plate")
	}
}
