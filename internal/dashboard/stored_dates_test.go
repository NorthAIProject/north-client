package dashboard

import (
	"testing"
	"time"

	"github.com/NorthAIProject/north-client/internal/checkins"
	"github.com/NorthAIProject/north-client/internal/hydration"
	"github.com/NorthAIProject/north-client/internal/shared/timerange"
)

// Yesterday's check-in and water show on yesterday, also west of UTC.
func TestStoredDatesLandOnTheirOwnDay(t *testing.T) {
	for _, zone := range []string{"America/Los_Angeles", "UTC", "Pacific/Auckland"} {
		loc, err := time.LoadLocation(zone)
		if err != nil {
			t.Fatal(err)
		}
		rg := timerange.ParseAt(timerange.KeyWeek, loc, time.Date(2026, 9, 24, 9, 0, 0, 0, loc))
		first := time.Date(2026, 9, 18, 0, 0, 0, 0, time.UTC)
		if got := buildCheckInSeries(rg, []checkins.CheckIn{{LocalDate: first, Mood: 4}}); got.Days[0].Mood != 4 {
			t.Errorf("%s: check-ins %+v, want the first day's", zone, got.Days)
		}
		got := buildHydrationSummary(rg, hydration.Day{}, []hydration.Day{{Date: first, TotalML: 1500}})
		if got.Days[0].TotalML != 1500 {
			t.Errorf("%s: water %+v, want the first day's", zone, got.Days)
		}
	}
}
