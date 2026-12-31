package health_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/NorthAIProject/north-client/internal/health"
)

type fakeReadings map[string][]health.Stored

func (f fakeReadings) Between(_ context.Context, _ uuid.UUID, metric string, since, until time.Time) ([]health.Stored, error) {
	var out []health.Stored
	for _, r := range f[metric] {
		if !r.StartedAt.Before(since) && r.StartedAt.Before(until) {
			out = append(out, r)
		}
	}
	return out, nil
}

type brokenReadings struct{ metric string }

func (b brokenReadings) Between(_ context.Context, _ uuid.UUID, metric string, _, _ time.Time) ([]health.Stored, error) {
	if metric == b.metric {
		return nil, errors.New("no database")
	}
	return nil, nil
}

func days(first string, values ...float64) []health.Stored {
	out := make([]health.Stored, 0, len(values))
	for i, v := range values {
		out = append(out, health.Stored{Value: v, StartedAt: at(first).AddDate(0, 0, i)})
	}
	return out
}

func TestHRVIsReadInTheMeasureThePhoneSendsNow(t *testing.T) {
	t.Parallel()
	since, until := at("2026-10-01T00:00:00Z"), at("2026-10-11T00:00:00Z")
	for name, c := range map[string]struct {
		sdnn, rmssd []health.Stored
		metric      string
		readings    int
	}{
		"nothing":             {nil, nil, health.MetricHRVSDNN, 0},
		"iPhone only":         {days("2026-10-01T00:00:00Z", 50, 52), nil, health.MetricHRVSDNN, 2},
		"Android only":        {nil, days("2026-10-01T00:00:00Z", 30, 32), health.MetricHRVRMSSD, 2},
		"moved to Android":    {days("2026-10-01T00:00:00Z", 50, 52, 51), days("2026-10-05T00:00:00Z", 30), health.MetricHRVRMSSD, 1},
		"moved to iPhone":     {days("2026-10-05T00:00:00Z", 50), days("2026-10-01T00:00:00Z", 30, 31, 32), health.MetricHRVSDNN, 1},
		"both today, more of": {days("2026-10-05T00:00:00Z", 50), days("2026-10-03T00:00:00Z", 30, 31, 32), health.MetricHRVRMSSD, 3},
		"both alike":          {days("2026-10-05T00:00:00Z", 50), days("2026-10-05T00:00:00Z", 30), health.MetricHRVSDNN, 1},
		"moved after it":      {days("2026-10-01T00:00:00Z", 50), days("2026-10-11T00:00:00Z", 30), health.MetricHRVSDNN, 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			metric, got, err := health.HRV(context.Background(), fakeReadings{health.MetricHRVSDNN: c.sdnn, health.MetricHRVRMSSD: c.rmssd}, uuid.New(), since, until)
			if err != nil {
				t.Fatal(err)
			}
			if metric != c.metric || len(got) != c.readings {
				t.Errorf("HRV = %s with %d readings, want %s with %d", metric, len(got), c.metric, c.readings)
			}
		})
	}
	for _, metric := range []string{health.MetricHRVSDNN, health.MetricHRVRMSSD} {
		if _, _, err := health.HRV(context.Background(), brokenReadings{metric}, uuid.New(), since, until); err == nil {
			t.Errorf("no error when %s cannot be read", metric)
		}
	}
}

// The coach is told one HRV, and never what an iPhone's usual was as the usual
// of the Android phone that replaced it.
func TestTheCoachIsToldHRVFromAnAndroidPhone(t *testing.T) {
	svc, user := newService(t)
	ctx := context.Background()
	now := at("2026-10-29T00:00:00Z")
	ingest := func(source, metric string, value float64, first string, count int) {
		t.Helper()
		readings := make([]health.Reading, count)
		for i := range readings {
			readings[i] = health.Reading{Metric: metric, Value: value, Unit: "ms", StartedAt: at(first).AddDate(0, 0, i)}
		}
		if _, err := svc.Ingest(ctx, user.ID, source, readings); err != nil {
			t.Fatalf("ingest: %v", err)
		}
	}
	line := func() string {
		t.Helper()
		lines, err := svc.Summary(ctx, user.ID, now, 7)
		if err != nil {
			t.Fatalf("summary: %v", err)
		}
		return strings.Join(lines, "\n")
	}

	ingest(health.SourceAppleHealth, health.MetricHRVSDNN, 60, "2026-10-01T00:00:00Z", 23)
	ingest(health.SourceHealthConnect, health.MetricHRVRMSSD, 30, "2026-10-24T00:00:00Z", 5)
	if got, want := line(), "HRV — 30 ms (5 readings over 7 days)"; got != want {
		t.Errorf("after the change of phone: %q, want %q", got, want)
	}

	// The new phone's own weeks before, from its first sync.
	ingest(health.SourceHealthConnect, health.MetricHRVRMSSD, 34, "2026-10-02T00:00:00Z", 20)
	if got, want := line(), "HRV — 30 ms (5 readings over 7 days; usually 34)"; got != want {
		t.Errorf("with a usual of its own: %q, want %q", got, want)
	}
}
