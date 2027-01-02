package care

import (
	"testing"
	"time"

	"github.com/NorthAIProject/north-client/internal/hydration"
	"github.com/NorthAIProject/north-client/internal/sleep"
	"github.com/NorthAIProject/north-client/internal/users"
)

// Water and sleep are charted on their stored date, also west of UTC.
func TestStoredDatesLandOnTheirOwnDay(t *testing.T) {
	user := users.User{Timezone: "America/Los_Angeles"}
	now := time.Now().In(user.Location())
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	water := buildHydrationSeries(user, []hydration.Day{{Date: today, TotalML: 1500}})
	if got := water[len(water)-1].Value; got != 1500 {
		t.Errorf("water = %+v, want today's on the last day", water)
	}
	nights := buildSleepSeries(user, []sleep.Log{{LocalDate: today, DurationMinutes: 480}})
	if got := nights[len(nights)-1].Value; got != 8 {
		t.Errorf("sleep = %+v, want last night's on the last day", nights)
	}
}
