package health

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// Heart rate variability comes as one of two measures. Apple Health records
// SDNN and Health Connect RMSSD: both in milliseconds, and not comparable. The
// phone says which one it sends, and the two are stored under their own names.
const (
	MetricHRVSDNN  = "hrv_sdnn"
	MetricHRVRMSSD = "hrv_rmssd"
)

// MetricReader reads one metric's readings in a half-open window, newest
// first. Service satisfies it, and so does what each page narrows it to.
type MetricReader interface {
	Between(ctx context.Context, userID uuid.UUID, metric string, since, until time.Time) ([]Stored, error)
}

// HRV returns a person's heart rate variability in one measure, and which one
// it is.
//
// Somebody who moved from an iPhone to an Android phone has both, on two
// scales. The measure with the newest reading in the window is the one their
// phone sends now; the other is left out, since a mean over both, or one held
// against the other, would report a change of phone as a change in the body.
// On a tie the one with more readings wins, then SDNN.
//
// Whoever compares two windows asks once, for a window that spans both, and
// reads each by the metric returned here.
func HRV(ctx context.Context, r MetricReader, userID uuid.UUID, since, until time.Time) (string, []Stored, error) {
	sdnn, err := r.Between(ctx, userID, MetricHRVSDNN, since, until)
	if err != nil {
		return "", nil, err
	}
	rmssd, err := r.Between(ctx, userID, MetricHRVRMSSD, since, until)
	if err != nil {
		return "", nil, err
	}
	a, b := newest(sdnn), newest(rmssd)
	if b.After(a) || (b.Equal(a) && len(rmssd) > len(sdnn)) {
		return MetricHRVRMSSD, rmssd, nil
	}
	return MetricHRVSDNN, sdnn, nil
}

// newest is the last start among readings, whatever their order; zero for none.
func newest(readings []Stored) time.Time {
	var last time.Time
	for _, r := range readings {
		if r.StartedAt.After(last) {
			last = r.StartedAt
		}
	}
	return last
}
