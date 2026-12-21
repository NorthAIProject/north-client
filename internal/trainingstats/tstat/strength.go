// Package tstat is the arithmetic behind the training statistics: a lift's
// estimated-max history with its records marked, the heaviest set at each rep
// count, the trend under a noisy body weight, and the one-line read each
// chart carries.
//
// It decides nothing Horizon already decides. A lift's state is
// forecast.Progress, its series is forecast.LiftHistories and a day's weight
// is forecast.DailyMeans, so a lift or a weight reads the same on the stats
// screen as on the forecast. What is added here is history: which days were
// records, how long since the last one, and where the weight trend sits.
//
// Pure: no SQL, no HTTP, no clock. The same input always gives the same
// output.
package tstat

import (
	"time"

	"github.com/NorthAIProject/north-client/internal/horizon/forecast"
	"github.com/NorthAIProject/north-client/internal/lifts/lift"
)

// Point is one training day of a lift: the best adjusted estimated max of
// the day (see lift.AdjustedE1RM).
type Point struct {
	At     time.Time
	E1RMKg float64
	// PR marks a day that set a record.
	PR bool
}

// Series is a lift's history on or after since, oldest first, with its
// records marked.
//
// A day is a record when lift.Records found a record among its sets: the one
// rule for a personal record, shared with the records list, awards and the
// forecast. records may hold every lift's records; only h's are read. A
// record set belongs to the training day whose point it falls under: after
// the previous day's last set, up to this day's last set (Point.At is the
// time of a day's last counted set, see forecast.LiftHistories).
//
// Records are judged over the whole of h, then cut to since, so a day is a
// record or not whatever range is being looked at. "The whole of h" is as far
// back as the caller read: the lifts slice hands over a year.
func Series(h forecast.LiftHistory, records []lift.Record, since time.Time) []Point {
	var at []time.Time
	for _, r := range records {
		if r.Set.Key() == h.Key {
			at = append(at, r.Set.PerformedAt)
		}
	}
	out := make([]Point, 0, len(h.Points))
	var prev time.Time
	for i, p := range h.Points {
		pr := false
		for _, t := range at {
			if (i == 0 || t.After(prev)) && !t.After(p.At) {
				pr = true
				break
			}
		}
		prev = p.At
		if !p.At.Before(since) {
			out = append(out, Point{At: p.At, E1RMKg: p.Value, PR: pr})
		}
	}
	return out
}

// ExposuresSincePR is how many training days have passed since the last
// record day, or since the first day when there has been no record. Zero
// when the latest day is itself a record (or the only day), and for an empty
// series.
//
// points must be the whole series, not one cut to a range: a record before
// the range still counts as the last one.
func ExposuresSincePR(points []Point) int {
	for i := len(points) - 1; i >= 0; i-- {
		if points[i].PR {
			return len(points) - 1 - i
		}
	}
	return max(len(points)-1, 0)
}

// MarkToBeat is the best estimated max so far: the value the next record has
// to beat (lift.Records). False for an empty series. points must be the whole
// series.
func MarkToBeat(points []Point) (float64, bool) {
	if len(points) == 0 {
		return 0, false
	}
	best := 0.0
	for _, p := range points {
		best = max(best, p.E1RMKg)
	}
	return best, true
}

// Slope is the lift's trend in percent of its estimated max per week, over
// the same eight weeks forecast.Progress reads. False when there are not two
// training days in them to fit a line through.
func Slope(h forecast.LiftHistory, now time.Time) (float64, bool) {
	_, trend, ok := forecast.ProgressEvidence(h.Points, now)
	if !ok {
		return 0, false
	}
	return trend.PercentPerWeek(), true
}
