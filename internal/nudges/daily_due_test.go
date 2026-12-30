package nudges

import "testing"

func TestDailyCheckInDue(t *testing.T) {
	t.Parallel()

	due := map[int]bool{
		-1: false, 0: false,
		1: true, 2: true, 3: true, 4: true, 5: true, 6: true, 7: true,
		8: false, 13: false,
		14: true, 15: false, 20: false, 21: true, 28: true, 29: false,
	}
	for quiet, want := range due {
		if got := dailyCheckInDue(quiet); got != want {
			t.Errorf("quiet for %d days: due = %v, want %v", quiet, got, want)
		}
	}
}
