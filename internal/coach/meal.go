package coach

import (
	"context"

	"github.com/NorthAIProject/north-client/internal/ai"
	"github.com/NorthAIProject/north-client/internal/conversations"
	"github.com/NorthAIProject/north-client/internal/mealscan/estimate"
	"github.com/NorthAIProject/north-client/internal/workouts/plan"
)

// A photographed plate is proposed through the ordinary approval card, and
// differs from the other writes in two ways.
//
// The card is the answer to the photo, not only a request: it holds the
// calories the person asked about. So the reply that replaces it repeats them,
// whichever button was pressed, in a fixed sentence rather than another model
// call.
//
// And it is about now. The entry goes on the day the button is pressed, so a
// card somebody typed past is withdrawn instead of waiting to log yesterday's
// lunch as today's.

// Describe is DescribeCall with the calls that have words of their own, in
// ctx's language.
func Describe(ctx context.Context, call ai.ToolCall) string {
	if call.Name == estimate.ToolName {
		if plate, err := estimate.ParseCall(call.Arguments); err == nil {
			return plate.Proposed(ctx)
		}
	}
	if call.Name == plan.MoveToolName {
		if move, err := plan.ParseMoveCall(call.Arguments); err == nil {
			return move.Describe(ctx)
		}
	}
	return DescribeCall(call)
}

// ProposesMeal reports whether any call in a turn is a photographed plate.
func ProposesMeal(calls []ai.ToolCall) bool {
	for _, call := range calls {
		if call.Name == estimate.ToolName {
			return true
		}
	}
	return false
}

// declinedResult is what a refused call is answered with. A plate says what was
// on it, because the person asked; everything else gets the notice.
func declinedResult(ctx context.Context, call ai.ToolCall) string {
	if call.Name == estimate.ToolName {
		if plate, err := estimate.ParseCall(call.Arguments); err == nil {
			return plate.Declined(ctx)
		}
	}
	return declineNotice
}

// mealAnswers returns the sentences a turn is answered with when every result
// in it is a plate that was added or left out. A failed write, a plate that did
// not parse or a mixed turn answers false, and the model explains it.
func mealAnswers(results []ai.ToolResult) ([]string, bool) {
	if len(results) == 0 {
		return nil, false
	}
	out := make([]string, 0, len(results))
	for _, r := range results {
		if r.Name != estimate.ToolName || r.IsError || r.Content == "" || r.Content == declineNotice {
			return nil, false
		}
		out = append(out, r.Content)
	}
	return out, true
}

// answeredMeal returns the sentences a thread ends with when it ends on a plate
// that was added or left out, for a client that resumes after every approval.
func answeredMeal(history []conversations.Message) ([]string, bool) {
	i := len(history) - 1
	for i >= 0 && history[i].IsModel() && !history[i].IsToolTurn() {
		i--
	}
	if i < 0 || i == len(history)-1 {
		return nil, false
	}
	return mealAnswers(history[i].ToolResults)
}
