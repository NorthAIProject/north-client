package stats_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/NorthAIProject/north-client/internal/activity"
	"github.com/NorthAIProject/north-client/internal/health"
	"github.com/NorthAIProject/north-client/internal/shared/timerange"
	"github.com/NorthAIProject/north-client/internal/stats"
	"github.com/NorthAIProject/north-client/internal/users"
)

// Nineteen days of an Android phone's HRV, 8 ms lower the day after a session,
// and two older days from an iPhone on its own, higher scale.
func TestCardioAndPatternsReadHRVFromAnAndroidPhone(t *testing.T) {
	t.Parallel()
	user := users.User{ID: uuid.New(), Timezone: "UTC"}
	today := timerange.StartOfDay(time.Now().UTC())

	hk := fakeHealth{}
	var sessions fakeActivity
	for i := 1; i <= 19; i++ {
		d := today.AddDate(0, 0, -i)
		value := 40.0
		if i%2 == 0 {
			value = 32
		} else {
			ended := d.Add(8 * time.Hour)
			sessions = append(sessions, activity.Session{ActivityCode: "running_9_8kmh", StartedAt: d.Add(7 * time.Hour), EndedAt: &ended})
		}
		hk["hrv_rmssd"] = append(hk["hrv_rmssd"], health.Stored{Metric: "hrv_rmssd", Value: value, StartedAt: d})
	}
	for i := 20; i <= 21; i++ {
		hk["hrv_sdnn"] = append(hk["hrv_sdnn"], health.Stored{Metric: "hrv_sdnn", Value: 90, StartedAt: today.AddDate(0, 0, -i)})
	}

	svc := stats.NewService(stats.Sources{Health: hk, Activity: sessions})
	month := timerange.Parse(timerange.KeyMonth, time.UTC)

	cardio, err := svc.Cardio(context.Background(), user, month)
	if err != nil {
		t.Fatal(err)
	}
	if len(cardio.HRV) != 19 {
		t.Errorf("cardio has %d days of HRV, want the Android phone's 19", len(cardio.HRV))
	}
	for _, d := range cardio.HRV {
		if d.Value > 40 {
			t.Errorf("%s = %v, from the other measure", d.Day.Format(time.DateOnly), d.Value)
		}
	}

	found, _, err := svc.Patterns(context.Background(), user, month)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range found {
		if f.Key == "hrv_training" {
			if f.Diff != -8 {
				t.Errorf("the day after training = %v ms, want -8", f.Diff)
			}
			return
		}
	}
	t.Error("no pattern for HRV after training")
}
