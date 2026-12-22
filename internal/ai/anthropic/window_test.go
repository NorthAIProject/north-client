package anthropic_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/NorthAIProject/north-client/internal/ai"
	"github.com/NorthAIProject/north-client/internal/conversations"
)

// The whole way from a stored window to the wire: a window cut in the middle of
// a tool turn must not reach the API as a tool_result with no tool_use before
// it, which is a 400.
func TestAWindowCutInsideAToolTurnIsSentWithoutAnOrphan(t *testing.T) {
	api, client := newFakeAPI(t, textMessage("Keep going."))

	window := []conversations.Message{
		{Role: ai.RoleUser, ToolResults: []ai.ToolResult{{ID: "toolu_gone", Name: "get_goals", Content: "2 goals"}}},
		{Role: ai.RoleModel, ToolCalls: []ai.ToolCall{{ID: "toolu_lost", Name: "get_goals", Arguments: json.RawMessage(`{}`)}}},
		{Role: ai.RoleUser, ToolResults: []ai.ToolResult{{ID: "toolu_lost", Name: "get_goals", Content: "2 goals"}}},
		{Role: ai.RoleModel, Content: "You have two goals."},
		{Role: ai.RoleUser, Content: "and my sleep?"},
		{Role: ai.RoleModel, ToolCalls: []ai.ToolCall{{ID: "toolu_kept", Name: "get_sleep", Arguments: json.RawMessage(`{}`)}}},
		{Role: ai.RoleUser, ToolResults: []ai.ToolResult{{ID: "toolu_kept", Name: "get_sleep", Content: "7 hours"}}},
	}

	if _, err := client.Generate(context.Background(), ai.Request{Messages: conversations.ToAIMessages(window)}); err != nil {
		t.Fatalf("generate: %v", err)
	}

	msgs := sent(t, api)
	shown := map[string]bool{}
	for i, m := range msgs {
		for _, b := range blocks(m) {
			switch b["type"] {
			case "tool_use":
				shown[b["id"].(string)] = true
			case "tool_result":
				if id := b["tool_use_id"].(string); !shown[id] {
					t.Errorf("message %d answers %s, which the API was never shown", i, id)
				}
			}
		}
	}
	if !shown["toolu_kept"] {
		t.Errorf("the turn being answered was dropped: %v", msgs)
	}
	if shown["toolu_lost"] {
		t.Errorf("a pair with no question before it was kept: %v", msgs)
	}
}

// A person can type instead of answering an approval card, and can still answer
// it later. Each shape that leaves behind used to put a tool_use in front of
// something other than its tool_result, which is a 400 on every later turn.
func TestAnApprovalCardTheConversationMovedPastIsStillAnswered(t *testing.T) {
	user := func(text string) conversations.Message {
		return conversations.Message{Role: ai.RoleUser, Content: text}
	}
	model := func(text string) conversations.Message {
		return conversations.Message{Role: ai.RoleModel, Content: text}
	}
	call := conversations.Message{Role: ai.RoleModel, ToolCalls: []ai.ToolCall{{ID: "toolu_card", Name: "create_check_in", Arguments: json.RawMessage(`{}`)}}}
	result := conversations.Message{Role: ai.RoleUser, ToolResults: []ai.ToolResult{{ID: "toolu_card", Name: "create_check_in", Content: "Logged."}}}

	cases := map[string][]conversations.Message{
		"never answered":                  {user("log it"), call, user("what about sleep?")},
		"never answered, with a lead-in":  {user("log it"), call, model("Shall I?"), user("what about sleep?")},
		"answered after more was said":    {user("log it"), call, user("wait"), model("Sure."), result},
		"answered after only the lead-in": {user("log it"), call, model("Shall I?"), result},
	}
	for name, history := range cases {
		t.Run(name, func(t *testing.T) {
			api, client := newFakeAPI(t, textMessage("Keep going."))
			if _, err := client.Generate(context.Background(), ai.Request{Messages: conversations.ToAIMessages(history)}); err != nil {
				t.Fatalf("generate: %v", err)
			}

			msgs := sent(t, api)
			calls := 0
			for i, m := range msgs {
				for _, b := range blocks(m) {
					if b["type"] != "tool_use" {
						continue
					}
					calls++
					answered := false
					if i+1 < len(msgs) {
						for _, next := range blocks(msgs[i+1]) {
							answered = answered || next["type"] == "tool_result" && next["tool_use_id"] == b["id"]
						}
					}
					if !answered {
						t.Errorf("message %d calls %v and the next one does not answer it: %v", i, b["id"], msgs)
					}
				}
			}
			if calls != 1 {
				t.Errorf("the call was sent %d times, want once: %v", calls, msgs)
			}
			if last := msgs[len(msgs)-1]; last["role"] != "user" {
				t.Errorf("the request ends on the model's own turn, which Haiku refuses: %v", msgs)
			}
		})
	}
}
