package day_test

import (
	"context"
	"testing"
	"time"

	"github.com/NorthAIProject/north-client/internal/day"
	"github.com/NorthAIProject/north-client/internal/health"
	"github.com/NorthAIProject/north-client/internal/shared/database/testdb"
)

// Today's energy reads an Android phone's HRV against that phone's own days.
// Those of the iPhone before it are on a higher scale, and would make a very
// good morning look like a poor one.
func TestEnergyReadsHRVFromAnAndroidPhone(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	user := seedUser(t, pool)
	today := time.Date(2026, 10, 8, 0, 0, 0, 0, time.UTC)
	healthSvc := health.NewService(health.NewRepository(pool))
	svc := day.NewService(day.Options{
		Rules: day.NewRepository(pool), Health: healthSvc, Now: func() time.Time { return today.Add(7 * time.Hour) },
	})

	hrv := func(source, metric string, value float64, from, to int) {
		t.Helper()
		var readings []health.Reading
		for back := from; back >= to; back-- {
			readings = append(readings, health.Reading{Metric: metric, Value: value, Unit: "ms", StartedAt: today.AddDate(0, 0, -back)})
		}
		if _, err := healthSvc.Ingest(ctx, user.ID, source, readings); err != nil {
			t.Fatal(err)
		}
	}
	hrv(health.SourceAppleHealth, health.MetricHRVSDNN, 90, 14, 6)
	hrv(health.SourceHealthConnect, health.MetricHRVRMSSD, 30, 5, 1)
	hrv(health.SourceHealthConnect, health.MetricHRVRMSSD, 45, 0, 0)

	snap, err := svc.Load(ctx, user, today)
	if err != nil {
		t.Fatal(err)
	}
	// 0.6 of an unknown night, taken as 0.7, and all of 0.4 for a recovery
	// half as high again as usual.
	if snap.EnergyPercent == nil {
		t.Fatal("no energy figure")
	}
	if *snap.EnergyPercent != 82 {
		t.Errorf("energy = %d, want 82", *snap.EnergyPercent)
	}
}
