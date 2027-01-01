package timerange

import (
	"testing"
	"time"
)

// A stored date is that day for everybody, whichever side of UTC they are on,
// and on a day with no midnight.
func TestDayOfKeepsTheDate(t *testing.T) {
	for _, zone := range []string{"Pacific/Pago_Pago", "America/Los_Angeles", "UTC", "Europe/Lisbon", "Atlantic/Azores", "Pacific/Kiritimati"} {
		loc := mustLoad(t, zone)
		got := DayOf(time.Date(2026, 3, 29, 0, 0, 0, 0, time.UTC), loc)
		if got.Format(time.DateOnly) != "2026-03-29" || got.Location() != loc || !got.Equal(StartOfDay(got)) {
			t.Errorf("%s: %v, want the start of 29 March there", zone, got)
		}
	}
}
