package settings

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/NorthAIProject/north-client/internal/meals/meal"
	"github.com/NorthAIProject/north-client/internal/notifications"
	"github.com/NorthAIProject/north-client/internal/shared/apitest"
	"github.com/NorthAIProject/north-client/internal/shared/theme"
	"github.com/NorthAIProject/north-client/internal/users"
)

var contractAt = time.Date(2026, 9, 24, 7, 15, 0, 0, time.UTC)

// The cadence is a closed list in the API, and the iOS app refuses a whole
// response over a value outside it: an account that never saved its settings
// got "" here and could not open the page.
func TestUnsavedNotificationsSendACadenceClientsKnow(t *testing.T) {
	t.Parallel()

	for name, prefs := range map[string]notifications.Prefs{
		"never saved":           notifications.Defaults(),
		"row without a cadence": {},
	} {
		if got := projectNotifications(prefs, notifications.Schedule{}).StatsDigestCadence; got != notifications.CadenceOff {
			t.Errorf("%s: cadence = %q, want %q", name, got, notifications.CadenceOff)
		}
	}
}

func TestSettingsShapes(t *testing.T) {
	t.Parallel()

	yes := true
	id := uuid.MustParse("12121212-1212-1212-1212-121212121212")

	// Never chosen: the field is absent, not "dark", so the app applies its own
	// default (follow the system) rather than the web's.
	apitest.AssertGolden(t, "profile.golden.json", projectProfile(users.User{
		Email: "ana@example.com", DisplayName: "Ana", Timezone: "Europe/Lisbon", Locale: users.LocaleEN,
		CoachingStyle: "Be direct. Skip pep talks. Challenge me.", CoachingTone: users.ToneDirect,
	}))
	apitest.AssertGolden(t, "profile-appearance.golden.json", projectProfile(users.User{
		Email: "ana@example.com", DisplayName: "Ana", Timezone: "Europe/Lisbon", Locale: users.LocaleEN,
		CoachingStyle: "Be direct. Skip pep talks. Challenge me.", CoachingTone: users.ToneDirect,
		Appearance: theme.Light,
	}))
	apitest.AssertGolden(t, "diets.golden.json", projectDiets(
		[]meal.Diet{
			{ID: id, Code: "vegetarian", Name: "Vegetarian", Description: "No meat or fish."},
			{ID: uuid.MustParse("34343434-3434-3434-3434-343434343434"), Code: "low_fodmap", Name: "Low FODMAP", Description: "Limits fermentable carbohydrates."},
		},
		[]meal.Diet{{ID: id}},
	))
	apitest.AssertGolden(t, "notifications.golden.json", Notifications{
		NudgeMissedCheckIn: true, TrainingReminders: true, StatsDigestCadence: "weekly",
		QuietHoursEnabled: true, QuietStart: "22:00", QuietEnd: "07:00",
		PhotoAskEnabled: true, PhotoEveryDays: 14, PhotoReminderDays: 2,
		BriefingHour: 7, EveningReflection: true, EveningHour: 21,
	})
	// The key is write-only: the response carries a hint and nothing else.
	apitest.AssertGolden(t, "ai-settings.golden.json", AISettings{
		Enabled:   true,
		Providers: []AIProvider{{Name: "openrouter", Label: "OpenRouter", BaseURL: "https://openrouter.ai/api/v1", DefaultModel: "openai/gpt-4o-mini", KeyHint: "sk-or-…", Note: "Hundreds of models behind one key."}, {Name: "hermes", Label: "Hermes", RequiresBaseURL: true}},
		Current:   &AICurrent{Provider: "openrouter", KeyHint: "…9f2c", Model: "openai/gpt-4o-mini", SupportsTools: &yes, UpdatedAt: contractAt},
	})
	apitest.AssertGolden(t, "connections.golden.json", ConnectionList{
		Connections:  []Connection{{ID: id, Name: "Laptop", Kind: "claude_code", KindLabel: "Claude Code", TokenPrefix: "nk_live_ab12", CreatedAt: contractAt, LastUsedAt: &contractAt, ExpiresAt: &contractAt}},
		ConnectorURL: "https://kheprios.com/mcp",
		Previews: []ConnectionSetup{{
			URL: "https://kheprios.com/mcp", Kind: "claude_code", KindLabel: "Claude Code", ConfigLabel: "Terminal", ConfigLang: "sh", Config: "claude mcp add rumosol …",
			SafeLabel: ".mcp.json", SafeLang: "json", Safe: "{…}", SafeNote: "Keeps the key out of the file.", Export: "export RUMOSOL_MCP_TOKEN=…", Prompt: "Connect to Rumosol…",
		}},
		MuseMessage: "Create a custom connector named Rumosol. It is a remote MCP server using streamable HTTP at https://kheprios.com/mcp. …",
	})
	apitest.AssertGolden(t, "connection-created.golden.json", CreatedConnection{
		Connection: Connection{ID: id, Name: "Laptop", Kind: "claude_code", KindLabel: "Claude Code", TokenPrefix: "nk_live_ab12", CreatedAt: contractAt},
		Token:      "nk_live_ab12-example-token",
		Setup:      ConnectionSetup{URL: "https://kheprios.com/mcp", ConfigLabel: "Terminal", ConfigLang: "sh", Config: "claude mcp add rumosol …"},
	})
	apitest.AssertGolden(t, "activity.golden.json", ActivityList{Executions: []Execution{{
		ID: id, Tool: "log_check_in", Arguments: json.RawMessage(`{"mood":4,"energy":3}`),
		Surface: "coach", Outcome: "executed", CreatedAt: contractAt,
	}}})
	apitest.AssertGolden(t, "telegram.golden.json", TelegramSettings{Enabled: true, BotUsername: "khepri_bot", Linked: true, LinkedAt: &contractAt})
	apitest.AssertGolden(t, "calendar.golden.json", CalendarSettings{Enabled: true, Connected: &CalendarConnection{
		Provider: "mcp", Endpoint: "https://calendar.example.com/mcp", Status: "ok", LastCheckedAt: &contractAt,
	}})
}
