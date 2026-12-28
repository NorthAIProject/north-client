package agent

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"

	"github.com/NorthAIProject/north-client/internal/ai"
	"github.com/NorthAIProject/north-client/internal/meals"
	"github.com/NorthAIProject/north-client/internal/mealscan/estimate"
	"github.com/NorthAIProject/north-client/internal/shared/i18n"
	"github.com/NorthAIProject/north-client/internal/users"
)

// logMealEstimate adds a photographed plate to the day.
//
// The arguments are the estimate itself. The model has already seen the photo
// in the conversation, so no second call reads it, and the approval card shows
// the person exactly what would be logged.
//
// The coach's prompt tells it to call this for every photo of food. The
// description does not, because the MCP surface publishes it too, and an agent
// there may have no card to stop at.
func logMealEstimate(foodLog *meals.FoodLogService, userSvc *users.Service) Capability {
	return Capability{
		Tool: ai.Tool{
			Name: estimate.ToolName,
			Description: "Add a plate of food or drink from a photo to this person's food log for today, as one entry with its " +
				"calories and macros. Estimate each food's weight as served and its nutrients in that portion; calories are " +
				"worked out from them. Unless they are shown the entry to approve before it is saved, call it only once they " +
				"have said to log it. Not for food they only describe in words, which is log_food, and not for a menu, a " +
				"recipe or a photo with no food in it.",
			Parameters: ai.Object("the plate in the photo", estimate.Properties(), estimate.Required...),
		},
		// Every call is another entry: the same plate twice is two meals.
		Idempotent: false,
		Invoke: func(ctx context.Context, userID uuid.UUID, raw json.RawMessage) (string, error) {
			plate, err := estimate.ParseCall(raw)
			if err != nil {
				return "", err
			}
			// The whole record: the timezone decides what today is, and the
			// answer is shown to them as it stands.
			user, err := userSvc.ByID(ctx, userID)
			if err != nil {
				return "", err
			}
			if err := foodLog.LogEstimate(ctx, userID, meals.LogEstimateInput{
				ID: uuid.New(), Estimate: plate, LogDate: time.Now().In(user.Location()),
			}); err != nil {
				return "", err
			}
			return plate.Added(i18n.WithLocale(ctx, string(user.Locale))), nil
		},
	}
}

// localNow is the time where this person is, which decides the day a food is
// filed under. Without the user record it is the server's.
func localNow(ctx context.Context, userSvc *users.Service, userID uuid.UUID) (time.Time, error) {
	now := time.Now()
	if userSvc == nil {
		return now, nil
	}
	user, err := userSvc.ByID(ctx, userID)
	if err != nil {
		return time.Time{}, err
	}
	return now.In(user.Location()), nil
}
