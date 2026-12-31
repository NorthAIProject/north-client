package insights

import (
	"context"
	"testing"
	"time"

	"github.com/NorthAIProject/north-client/internal/insights/score"
	"github.com/NorthAIProject/north-client/internal/shared/timerange"
	"github.com/NorthAIProject/north-client/internal/users"
)

// changedPhone is an iPhone's HRV around 60 ms until the day before the change
// and an Android phone's around 30 from then on, days days ago to last.
func changedPhone(last time.Time, days int) datedHealth {
	h := datedHealth{}
	h.add("hrv_sdnn", last.AddDate(0, 0, -days), 60, func(back int) float64 { return 60 + float64(back%5) })
	h.add("hrv_rmssd", last, days, func(back int) float64 { return 30 + float64(back%5) })
	return h
}

func hrvOver(t *testing.T, h datedHealth, since, until time.Time) MetricData {
	t.Helper()
	data, err := (&Service{health: h}).Metric(context.Background(), users.User{Timezone: "UTC"}, timerange.Between(since, until), "hrv")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestHRVIsNeverComparedAcrossAChangeOfPhone(t *testing.T) {
	t.Parallel()
	last := time.Date(2026, 10, 8, 0, 0, 0, 0, time.UTC)
	tomorrow := last.AddDate(0, 0, 1)

	// A week after the change: the week before and the usual were the iPhone's.
	data := hrvOver(t, changedPhone(last, 7), last.AddDate(0, 0, -6), tomorrow)
	if len(data.Points) != 7 || data.Points[6].Value != 30 {
		t.Errorf("points = %+v, want the new phone's seven", data.Points)
	}
	if len(data.Prior) != 0 {
		t.Errorf("prior = %+v, want none: it was measured differently", data.Prior)
	}
	if data.Usual != nil {
		t.Errorf("usual = %+v, want none after a week", *data.Usual)
	}

	// A month later the new phone has weeks of its own.
	data = hrvOver(t, changedPhone(last, 40), last.AddDate(0, 0, -6), tomorrow)
	if len(data.Prior) != 7 || data.Usual == nil || data.Usual.Baseline.Mean > 40 {
		t.Errorf("prior = %+v, usual = %+v, want both from the new phone", data.Prior, data.Usual)
	}

	// Weeks from before the change still read as they did.
	data = hrvOver(t, changedPhone(last, 7), last.AddDate(0, 0, -20), last.AddDate(0, 0, -13))
	if len(data.Points) != 7 || len(data.Prior) != 7 || data.Points[0].Value < 60 {
		t.Errorf("before the change: points = %+v, prior = %+v, want the iPhone's", data.Points, data.Prior)
	}
}

func TestHRVFromAnAndroidPhoneIsListedAndCountsForRecovery(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 10, 9, 8, 0, 0, 0, time.UTC)
	h, nights := roughMorning(timerange.StartOfDay(now))
	h["hrv_rmssd"] = h["hrv_sdnn"]
	delete(h, "hrv_sdnn")
	// An iPhone used until ten days ago changes nothing.
	h.add("hrv_sdnn", now.AddDate(0, 0, -10), 15, func(int) float64 { return 140 })
	svc := &Service{health: h, stats: nights}
	user := users.User{Timezone: "UTC"}

	r, err := svc.Recovery(context.Background(), user, now)
	if err != nil {
		t.Fatal(err)
	}
	sig, ok := r.Signal(score.RecoveryHRV)
	if !ok || sig.Usual.Latest.Value != 38 || sig.Usual.Baseline.Mean > 60 {
		t.Errorf("recovery HRV = %+v (%v), want 38 against the phone's own usual", sig.Usual, ok)
	}
	if r.Score.Verdict() != score.VerdictLow {
		t.Errorf("verdict = %s, want low as from an iPhone", r.Score.Verdict())
	}

	rows, err := svc.Health(context.Background(), user, now)
	if err != nil {
		t.Fatal(err)
	}
	listed := 0
	for _, row := range rows {
		if row.Metric.Key == "hrv" {
			listed++
			if last := row.Recent[len(row.Recent)-1]; last.Value != 38 {
				t.Errorf("listed HRV = %v, want 38", last.Value)
			}
		}
	}
	if listed != 1 {
		t.Errorf("HRV listed %d times, want once", listed)
	}
}
