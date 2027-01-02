package coach

import (
	"context"
	"strings"

	"github.com/NorthAIProject/north-client/internal/ai"
	"github.com/NorthAIProject/north-client/internal/mealscan/estimate"
	"github.com/NorthAIProject/north-client/internal/shared/i18n"
	"github.com/NorthAIProject/north-client/internal/workouts/plan"
)

// The chat header says what Khepri is doing while a reply is in flight — "is
// thinking", "is writing", "is checking your goals" (see
// _reviews/muse-chat-contract.md, "Avatar states + status copy"). The first two
// the browser can tell for itself from the stream. The third it cannot: tool
// calls never reach the page as content, so the server names them in a
// `status` frame.

// toolStatusKeys maps a capability onto the phrase the header shows while it
// runs. Keyed by what the person would recognise rather than one entry per
// tool: search_exercises and get_exercise are both "looking up exercises" to
// somebody watching. A name missing here falls back to chat.tool.default,
// so a new capability shows a vaguer line rather than none.
var toolStatusKeys = map[string]string{
	"search_exercises": "chat.tool.exercises",
	"get_exercise":     "chat.tool.exercises",

	"calculate_macros": "chat.tool.macros",

	"list_goals":      "chat.tool.goals",
	"search_goals":    "chat.tool.goals",
	"create_goal":     "chat.tool.goals.write",
	"add_goal_update": "chat.tool.goals.write",
	"update_goal":     "chat.tool.goals.write",

	"create_check_in": "chat.tool.checkin",
	"list_check_ins":  "chat.tool.checkin.read",

	"search_documents": "chat.tool.documents",

	"get_workout_plan":         "chat.tool.workout",
	"swap_workout_exercise":    "chat.tool.workout.write",
	"add_workout_exercise":     "chat.tool.workout.write",
	"remove_workout_exercise":  "chat.tool.workout.write",
	"set_workout_prescription": "chat.tool.workout.write",
	"move_workout_exercise":    "chat.tool.workout.write",
	"set_workout_start_time":   "chat.tool.workout.write",
	"create_workout_plan":      "chat.tool.workout.create",
	"get_training_week":        "chat.tool.workout",
	"set_training_week":        "chat.tool.workout.week",
	plan.MoveToolName:          "chat.tool.workout.week",
	"set_active_workout_plan":  "chat.tool.workout.write",
	"get_lift_stats":           "chat.tool.lifts",
	"get_stats":                "chat.tool.stats",
	"create_meal_plan":         "chat.tool.mealplan.write",
	"generate_meal_plan":       "chat.tool.mealplan.write",
	"edit_meal_plan":           "chat.tool.mealplan.write",
	"delete_meal_plan":         "chat.tool.mealplan.delete",
	"get_meal_plan":            "chat.tool.nutrition",

	"import_plan_from_attachment": "chat.tool.planimport",

	"search_ingredients": "chat.tool.nutrition",
	"todays_nutrition":   "chat.tool.nutrition",

	"list_alerts": "chat.tool.alerts",
	"set_alert":   "chat.tool.alerts.write",

	"log_water":      "chat.tool.log",
	"log_sleep":      "chat.tool.log",
	"complete_habit": "chat.tool.log",
	"log_activity":   "chat.tool.log",
	"record_weight":  "chat.tool.log",
	"log_food":       "chat.tool.log",

	estimate.ToolName: "chat.tool.nutrition",

	"log_caffeine":          "chat.tool.log",
	"log_supplement":        "chat.tool.log",
	"start_fast":            "chat.tool.log",
	"stop_fast":             "chat.tool.log",
	"log_screen_time":       "chat.tool.log",
	"record_soreness":       "chat.tool.log",
	"record_blood_pressure": "chat.tool.log",
	"log_lift_set":          "chat.tool.log",

	// Corrections and the rest of what a person can change by talking.
	"undo_log":            "chat.tool.log",
	"log_planned_meal":    "chat.tool.log",
	"create_habit":        "chat.tool.log",
	"update_habit":        "chat.tool.log",
	"set_target_weight":   "chat.tool.log",
	"add_medication":      "chat.tool.log",
	"update_medication":   "chat.tool.log",
	"stop_medication":     "chat.tool.log",
	"log_medication_dose": "chat.tool.log",
}

const defaultToolStatusKey = "chat.tool.default"

// ToolStatusKeys lists every label key a tool can resolve to, for the test
// that holds each translation under the contract's length limit.
func ToolStatusKeys() []string {
	seen := map[string]bool{defaultToolStatusKey: true}
	out := []string{defaultToolStatusKey}
	for _, key := range toolStatusKeys {
		if !seen[key] {
			seen[key] = true
			out = append(out, key)
		}
	}
	return out
}

// toolStatus is the full status line for a round of tool calls, in the
// request's language: "is checking your goals".
//
// A round can carry several calls; the first names it. The header has room
// for one phrase, and the model lists the call it cares most about first
// often enough that picking any other would be no better.
func toolStatus(ctx context.Context, calls []ai.ToolCall) string {
	key := defaultToolStatusKey
	if len(calls) > 0 {
		if k, ok := toolStatusKeys[calls[0].Name]; ok {
			key = k
		}
	}
	return i18n.Tf(ctx, "chat.status.tool", i18n.T(ctx, key))
}

// sseLine flattens a value onto one SSE data line. A newline inside data:
// ends the field early, and a status label has no business carrying one.
func sseLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
