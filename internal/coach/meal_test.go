package coach_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/NorthAIProject/north-client/internal/agent"
	"github.com/NorthAIProject/north-client/internal/ai"
	"github.com/NorthAIProject/north-client/internal/ai/fake"
	"github.com/NorthAIProject/north-client/internal/coach"
	"github.com/NorthAIProject/north-client/internal/conversations"
	"github.com/NorthAIProject/north-client/internal/meals"
	"github.com/NorthAIProject/north-client/internal/mealscan/estimate"
	"github.com/NorthAIProject/north-client/internal/shared/database/testdb"
	apperr "github.com/NorthAIProject/north-client/internal/shared/errors"
	"github.com/NorthAIProject/north-client/internal/users"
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

// The whole way through with the real tool: Add on the card puts one row on the
// person's own day, and the thread ends on the sentence the tool gave.
func TestAddingAPlateLogsItForReal(t *testing.T) {
	t.Parallel()

	// A zone on another date than the server's, whenever this runs.
	now := time.Now()
	zone := "Pacific/Kiritimati"
	if loc, err := time.LoadLocation(zone); err != nil || now.In(loc).Format(time.DateOnly) == now.Format(time.DateOnly) {
		zone = "Pacific/Pago_Pago"
	}
	pool := testdb.New(t)
	ctx := context.Background()
	userSvc := users.NewService(users.NewRepository(pool))
	user, err := userSvc.Register(ctx, users.Registration{
		Email: "plate@north.test", PasswordHash: "$2a$12$notarealhashbutthatisfineheretestonly",
		DisplayName: "Plate", Timezone: zone,
	})
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	client := &fake.Client{Responses: []fake.Response{
		fake.Calling(fake.ToolCall(estimate.ToolName, lasagneArgs)),
		{Text: "this reply must never be generated"},
	}}
	registry := ai.NewRegistry()
	registry.Register(client)
	convos := conversations.NewService(conversations.NewRepository(pool))
	foodLog := meals.NewFoodLogService(meals.NewRepository(pool))
	h := harness{convos: convos, client: client, user: user, pool: pool, coach: coach.NewService(coach.Options{
		Registry: registry, Conversations: convos,
		ContextBuilder: coach.NewContextBuilder(convos), PromptBuilder: coach.NewPromptBuilder(),
		Tools:  agent.Build(agent.Services{FoodLog: foodLog, Users: userSvc}),
		Chains: ai.NewChainSet([]string{client.Name()}, nil), Model: "test-model",
	})}
	id := newConversation(t, h)
	say(t, h, id, "What is this?")

	today := time.Now().In(user.Location())
	if before, _ := foodLog.Day(ctx, user.ID, today); len(before) != 0 {
		t.Fatalf("logged before anybody said yes: %+v", before)
	}
	calls := modelCalls(client)
	if err = h.coach.ResolvePending(ctx, user, id, uuid.Nil, true); err != nil {
		t.Fatalf("approve: %v", err)
	}

	entries, err := foodLog.Day(ctx, user.ID, today)
	if err != nil || len(entries) != 1 || entries[0].Label != "Lasagne" || entries[0].Macros.Calories != 420 {
		t.Fatalf("their day = %+v (%v), want one lasagne at 420 kcal", entries, err)
	}
	stored := replies(t, h, id)
	if len(stored) != 1 || !strings.Contains(stored[0].Content, "Lasagne") || !strings.Contains(stored[0].Content, "420") {
		t.Errorf("replies = %+v, want the one sentence with its numbers", stored)
	}
	if modelCalls(client) != calls {
		t.Error("the model was asked to say it again")
	}
}
