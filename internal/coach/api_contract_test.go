package coach

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/NorthAIProject/north-client/internal/ai"
	"github.com/NorthAIProject/north-client/internal/conversations"
	"github.com/NorthAIProject/north-client/internal/mealscan/estimate"
	"github.com/NorthAIProject/north-client/internal/shared/apitest"
	"github.com/NorthAIProject/north-client/internal/shared/i18n"
	"github.com/NorthAIProject/north-client/internal/workouts/plan"
)

var (
	contractConversation = uuid.MustParse("33333333-3333-3333-3333-333333333333")
	contractAt           = time.Date(2026, 9, 24, 7, 15, 0, 0, time.UTC)
)

func TestConversationDetailShape(t *testing.T) {
	t.Parallel()

	yes := true
	history := []conversations.Message{
		{ID: uuid.MustParse("77777777-7777-7777-7777-777777777771"), Role: ai.RoleUser, Content: "How do I do a push-up?", CreatedAt: contractAt},
		// A tool plumbing turn: the coach asking itself for the catalog entry.
		{ID: uuid.MustParse("77777777-7777-7777-7777-777777777772"), Role: ai.RoleModel, ToolCalls: []ai.ToolCall{{Name: "get_exercise"}}, CreatedAt: contractAt},
		{
			ID: uuid.MustParse("77777777-7777-7777-7777-777777777773"), Role: ai.RoleModel,
			Content:      "Hands under shoulders, body in one line, lower until your chest nearly touches.",
			EvidenceRefs: []string{"exercise:push-up", "memory:88888888-8888-8888-8888-888888888888", "chunk:66666666-6666-6666-6666-666666666666"},
			Helpful:      &yes, CreatedAt: contractAt.Add(time.Second),
		},
	}
	apitest.AssertGolden(t, "conversation.golden.json", ConversationDetail{
		Conversation: ConversationSummary{ID: contractConversation, Title: "Push-up form", Kind: conversations.KindChat, UpdatedAt: contractAt},
		Messages:     projectMessages(history),
		PendingApproval: projectApproval(t.Context(), PendingCall{
			MessageID: uuid.MustParse("99999999-9999-9999-9999-999999999999"),
			Calls:     []ai.ToolCall{{Name: "log_check_in"}},
		}),
	})
}

// A plate waiting for a yes: the card's numbers, and the words for a client that
// has no card.
func TestMealApprovalShape(t *testing.T) {
	t.Parallel()

	apitest.AssertGolden(t, "meal_approval.golden.json", projectApproval(t.Context(), PendingCall{
		MessageID: uuid.MustParse("99999999-9999-9999-9999-999999999999"),
		Calls:     []ai.ToolCall{{Name: estimate.ToolName, Arguments: json.RawMessage(plateArgs)}},
	}))
}

const plateArgs = `{"name":"Salmon bowl","confidence":"medium","notes":"Oil is a guess.","items":[` +
	`{"name":"Salmon","grams":140,"protein_g":29,"carb_g":0,"fat_g":19,"alcohol_g":0},` +
	`{"name":"Rice, cooked","grams":180,"protein_g":5,"carb_g":51,"fat_g":0.5,"alcohol_g":0}]}`

// Arguments that are no plate still have to be readable: the card falls back to
// the words every other call gets.
func TestABrokenMealCallHasNoCard(t *testing.T) {
	t.Parallel()

	got := projectApproval(t.Context(), PendingCall{Calls: []ai.ToolCall{{Name: estimate.ToolName, Arguments: json.RawMessage(`{"name":"Soup","items":[]}`)}}})
	if got.Calls[0].Meal != nil || got.Calls[0].Summary == "" {
		t.Errorf("call = %+v", got.Calls[0])
	}
}

// A session waiting to be moved: its two days, and a sentence for a client that
// has no card.
func TestMoveApprovalShape(t *testing.T) {
	t.Parallel()

	pending := PendingCall{
		MessageID: uuid.MustParse("99999999-9999-9999-9999-999999999999"),
		Calls:     []ai.ToolCall{{Name: plan.MoveToolName, Arguments: json.RawMessage(`{"session":"Upper B","from":"tuesday","to":"Saturday"}`)}},
	}
	apitest.AssertGolden(t, "move_approval.golden.json", projectApproval(t.Context(), pending))

	for tag, want := range map[string]string{
		"es":    "Pasar Upper B del martes al sábado",
		"pt-PT": "Passar Upper B de terça-feira para sábado",
		"pt-BR": "Mover Upper B de terça-feira para sábado",
	} {
		if got := projectApproval(i18n.WithLocale(t.Context(), tag), pending).Calls[0].Summary; got != want {
			t.Errorf("%s: %q, want %q", tag, got, want)
		}
	}
	pending.Calls[0].Arguments = json.RawMessage(`{"session":"Upper B","from":"Tuesday"}`)
	if got := projectApproval(t.Context(), pending).Calls[0]; got.Move != nil || got.Summary == "" {
		t.Errorf("half a move = %+v, want words and no card", got)
	}
}

func TestConversationListShape(t *testing.T) {
	t.Parallel()

	apitest.AssertGolden(t, "conversations.golden.json", ConversationList{Conversations: []ConversationSummary{
		{ID: contractConversation, Title: "Push-up form", Kind: conversations.KindChat, UpdatedAt: contractAt, Preview: "Hands under shoulders, body in one line."},
		{ID: uuid.MustParse("44444444-4444-4444-4444-444444444444"), Title: "Reflection", Kind: conversations.KindReflection, Ended: true, UpdatedAt: contractAt},
	}, NextBefore: conversations.Cursor{At: contractAt, ID: uuid.MustParse("44444444-4444-4444-4444-444444444444")}.String()})
}

// POST /conversations/{id}/attachments answers with this. Kind stays an open
// string: "file" joins "image", and a closed enum on the client would refuse
// the whole response the day another kind appears.
func TestChatAttachmentShape(t *testing.T) {
	t.Parallel()

	apitest.AssertGolden(t, "chat_attachment.golden.json", projectAttachment(conversations.Attachment{
		MediaID:  uuid.MustParse("55555555-5555-5555-5555-555555555555"),
		Kind:     "file",
		MIMEType: "application/pdf",
		Name:     "dieta.pdf",
	}))
}

// The tool call turn is the coach talking to itself; a client that showed it
// would render an empty bubble between the question and the answer.
func TestToolPlumbingTurnsAreNotMessages(t *testing.T) {
	t.Parallel()

	got := projectMessages([]conversations.Message{
		{Role: ai.RoleUser, Content: "Log my check-in"},
		{Role: ai.RoleModel, ToolCalls: []ai.ToolCall{{Name: "log_check_in"}}},
		{Role: ai.RoleUser, ToolResults: []ai.ToolResult{{Name: "log_check_in"}}},
		{Role: ai.RoleModel, Content: "Logged."},
	})
	if len(got) != 2 || got[0].Role != "user" || got[1].Role != "coach" || got[1].Text != "Logged." {
		t.Fatalf("messages = %+v, want the question and the answer only", got)
	}
}

// Every frame is one event line and one data line of JSON. A raw newline in
// data would end the frame early and cut the reply mid-sentence.
func TestEventFramesAreSingleLineJSON(t *testing.T) {
	t.Parallel()

	rec := httptest.NewRecorder()
	writeEvent(rec, http.NewResponseController(rec), EventToken, TokenEvent{Text: "one\ntwo"})

	want := "event: token\ndata: {\"text\":\"one\\ntwo\"}\n\n"
	if rec.Body.String() != want {
		t.Fatalf("frame = %q, want %q", rec.Body.String(), want)
	}
}
