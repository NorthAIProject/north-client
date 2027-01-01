package insights

import (
	"testing"
	"time"

	"github.com/NorthAIProject/north-client/internal/checkins"
	"github.com/NorthAIProject/north-client/internal/hydration"
	"github.com/NorthAIProject/north-client/internal/meals"
	"github.com/NorthAIProject/north-client/internal/shared/timerange"
	"github.com/NorthAIProject/north-client/internal/sleep"
)

// Everything stored by date lands on its own day of the chart. West of UTC it
// used to land on the day before, and the week's first day fell off.
func TestStoredDatesLandOnTheirOwnDay(t *testing.T) {
	for _, zone := range []string{"America/Los_Angeles", "UTC", "Pacific/Auckland"} {
		loc, err := time.LoadLocation(zone)
		if err != nil {
			t.Fatal(err)
		}
		rg := timerange.ParseAt(timerange.KeyWeek, loc, time.Date(2026, 9, 24, 9, 0, 0, 0, loc))
		first := time.Date(2026, 9, 18, 0, 0, 0, 0, time.UTC)
		data := SummaryData{
			Range: rg,
			Body: BodyData{
				Range:     rg,
				Hydration: []hydration.Day{{Date: first, TotalML: 1500}},
				Nights:    []sleep.Log{{LocalDate: first, DurationMinutes: 480}},
			},
			Mind: MindData{Range: rg, CheckIns: []checkins.CheckIn{{LocalDate: first, Mood: 4, Energy: 3}}},
		}
		if got := bucketedMean(rg, sleepPoints(data, loc)); got[0] != 8 {
			t.Errorf("%s: sleep %v, want 8 h on the first day", zone, got)
		}
		if got := checkInPoints(data, loc); got[0] != 1 {
			t.Errorf("%s: check-ins %v, want one on the first day", zone, got)
		}
		if mood, energy := moodEnergyBuckets(data.Mind); mood[0] != 4 || energy[0] != 3 {
			t.Errorf("%s: mood %v, energy %v, want them on the first day", zone, mood, energy)
		}
		days := rollUpByDay([]meals.FoodLogEntry{{LogDate: first}}, loc)
		if len(days) != 1 || !days[0].Date.Equal(rg.Since) {
			t.Errorf("%s: food on %v, want %v", zone, days, rg.Since)
		}
	}
}
