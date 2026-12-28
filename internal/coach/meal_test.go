package coach_test

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/NorthAIProject/north-client/internal/ai"
	"github.com/NorthAIProject/north-client/internal/ai/fake"
	"github.com/NorthAIProject/north-client/internal/mealscan/estimate"
	apperr "github.com/NorthAIProject/north-client/internal/shared/errors"
)

const lasagneArgs = `{"name":"Lasagne","confidence":"low","notes":"","items":[` +
	`{"name":"Lasagne","grams":300,"protein_g":20,"carb_g":40,"fat_g":20,"alcohol_g":0}]}`

const lasagneAdded = "Added to today: Lasagne, about 420 kcal"

// proposePlate leaves a conversation stopped at the card for a lasagne.
func proposePlate(t *testing.T, tools *stubTools, more ...fake.Response) (harness, *fake.Client, uuid.UUID) {
	t.Helper()
	tools.tools = []ai.Tool{{Name: estimate.ToolName, Description: "plate", Parameters: ai.Object("plate", estimate.Properties())}}
	client := &fake.Client{Responses: append([]fake.Response{fake.Calling(fake.ToolCall(estimate.ToolName, lasagneArgs))}, more...)}
	h := newToolHarness(t, client, tools)
	id := newConversation(t, h)
	say(t, h, id, "What is this?")
	return h, client, id
}

func say(t *testing.T, h harness, id uuid.UUID, text string) {
	t.Helper()
	stream, err := h.coach.SendMessage(context.Background(), h.user, id, text)
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if _, err = drain(stream); err != nil {
		t.Fatalf("drain: %v", err)
	}
}

// Whichever button is pressed, the numbers stay in the thread and no model is
// asked to write them again. iOS and Telegram resume afterwards and are handed
// the same sentence.
func TestAnsweringAPlateKeepsItsNumbersWithoutAnotherModelCall(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		approve bool
		runs    int
		want    string
	}{
		"add":     {true, 1, lasagneAdded},
		"not now": {false, 0, "Not added. Lasagne is about 420 kcal"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			tools := &stubTools{results: map[string]string{estimate.ToolName: lasagneAdded}}
			h, client, id := proposePlate(t, tools, fake.Response{Text: "this reply must never be generated"})
			ctx := context.Background()

			before := modelCalls(client)
			if err := h.coach.ResolvePending(ctx, h.user, id, uuid.Nil, tc.approve); err != nil {
				t.Fatalf("resolve: %v", err)
			}
			if len(tools.calls) != tc.runs {
				t.Errorf("the tool ran %d times, want %d", len(tools.calls), tc.runs)
			}
			stored := replies(t, h, id)
			if len(stored) != 1 || !strings.HasPrefix(stored[0].Content, tc.want) || stored[0].IsProactive() {
				t.Fatalf("stored replies = %+v, want one starting %q", stored, tc.want)
			}

			stream, err := h.coach.Resume(ctx, h.user, id)
			if err != nil {
				t.Fatalf("resume: %v", err)
			}
			if text, _ := drain(stream); !strings.HasPrefix(text, tc.want) {
				t.Errorf("resume said %q", text)
			}
			if n := modelCalls(client) - before; n != 0 {
				t.Errorf("the model was called %d more times", n)
			}
			if owed, _ := h.coach.AwaitingResume(ctx, id); owed {
				t.Error("a reply still reads as owed")
			}
			if err = h.coach.ResolvePending(ctx, h.user, id, uuid.Nil, true); !apperr.Is(err, apperr.ErrNotFound) {
				t.Errorf("a second tap: err = %v, want not found", err)
			}
		})
	}
}

// Yesterday's lunch must not be one tap away from today's log.
func TestAPlateSomebodyTypedPastIsWithdrawn(t *testing.T) {
	t.Parallel()

	tools := &stubTools{results: map[string]string{estimate.ToolName: lasagneAdded}}
	h, _, id := proposePlate(t, tools, fake.Response{Text: "Rest days matter."})
	say(t, h, id, "Anyway, should I rest tomorrow?")

	if _, waiting, err := h.coach.PendingApproval(context.Background(), h.user, id); err != nil || waiting {
		t.Errorf("waiting = %v, err = %v; the old plate is still on offer", waiting, err)
	}
	if err := h.coach.ResolvePending(context.Background(), h.user, id, uuid.Nil, true); !apperr.Is(err, apperr.ErrNotFound) {
		t.Errorf("approving it: err = %v, want not found", err)
	}
	if len(tools.calls) != 0 {
		t.Error("the old plate was logged")
	}
}

// A correction is a new card in place of the old one.
func TestACorrectedPlateReplacesTheCard(t *testing.T) {
	t.Parallel()

	corrected := strings.Replace(lasagneArgs, `"grams":300`, `"grams":200`, 1)
	h, _, id := proposePlate(t, &stubTools{}, fake.Calling(fake.ToolCall(estimate.ToolName, corrected)))
	say(t, h, id, "It was 200 g")

	pending, waiting, err := h.coach.PendingApproval(context.Background(), h.user, id)
	if err != nil || !waiting {
		t.Fatalf("waiting = %v, err = %v", waiting, err)
	}
	if plate, err := estimate.ParseCall(pending.Calls[0].Arguments); err != nil || plate.Items[0].Grams != 200 {
		t.Errorf("the card shows %+v (%v), want 200 g", plate, err)
	}
}
