package tstat

import (
	"time"

	"github.com/NorthAIProject/north-client/internal/horizon/forecast"
)

// Weight-trend constants.
const (
	// trendKeep is how much of yesterday's trend today's keeps. One reading
	// moves the trend a tenth of the way toward itself, so a kilo of water
	// after a salty dinner moves it a hundred grams.
	trendKeep = 0.9
	// trendReseed: after this long without a reading the old trend describes
	// a body nobody has measured lately, and the next reading starts a new
	// one instead of being averaged into it.
	trendReseed = 21 * forecast.Day
	// rateWindow is the stretch a weekly rate is read over.
	rateWindow = 14 * forecast.Day
	// RateMinReadings is how many days with a weigh-in the rate window must
	// hold.
	RateMinReadings = 5
	// RateMinSpanDays is the least time, in days, the rate may be read
	// across. Below a week, the difference between two trend values is
	// mostly one reading.
	RateMinSpanDays = 7
)

// Trend is the weight underneath the daily noise: an exponentially weighted
// average, t = 0.9·t₋₁ + 0.1·w, with one value per reading in daily.
//
// daily is forecast.DailyMeans output: one point per day weighed, oldest
// first. The first reading seeds the trend. A day without a reading does not
// advance it: the trend moves per weigh-in, not per calendar day, so a
// skipped week neither decays it nor counts as evidence. After a gap of more
// than trendReseed the next reading seeds it afresh.
func Trend(daily []forecast.Point) []forecast.Point {
	out := make([]forecast.Point, 0, len(daily))
	for i, p := range daily {
		value := p.Value
		if i > 0 && p.At.Sub(daily[i-1].At) <= trendReseed {
			value = trendKeep*out[i-1].Value + (1-trendKeep)*p.Value
		}
		out = append(out, forecast.Point{At: p.At, Value: value})
	}
	return out
}

// RecentReadings is how many of trend's points fall in the two weeks up to
// now: the days with a weigh-in the rate is read from.
func RecentReadings(trend []forecast.Point, now time.Time) int {
	n := 0
	for _, p := range trend {
		if !p.At.Before(now.Add(-rateWindow)) && !p.At.After(now) {
			n++
		}
	}
	return n
}

// RatePerWeek is how fast the trend is moving, in the series' unit per week:
// the trend now less the trend about two weeks before, over the time between
// them. trend is Trend's output.
//
// "Two weeks before" is the last trend value at or before the start of the
// window when the trend runs unbroken back to it, and the first value inside
// the window otherwise (the person started weighing, or started again after
// a reseed, less than two weeks ago).
//
// False without RateMinReadings days weighed in the last two weeks, or when
// the two values are less than RateMinSpanDays apart; RateSpanDays says how
// far apart they are.
func RatePerWeek(trend []forecast.Point, now time.Time) (float64, bool) {
	ref, last, ok := rateEnds(trend, now)
	if !ok || last-rateFirst(trend, now)+1 < RateMinReadings {
		return 0, false
	}
	span := trend[last].At.Sub(trend[ref].At)
	if span < RateMinSpanDays*forecast.Day {
		return 0, false
	}
	weeks := span.Hours() / (7 * 24)
	return (trend[last].Value - trend[ref].Value) / weeks, true
}

// RateSpanDays is how many whole days lie between the two trend values a
// rate would be read across; zero when there are none to read.
func RateSpanDays(trend []forecast.Point, now time.Time) int {
	ref, last, ok := rateEnds(trend, now)
	if !ok {
		return 0
	}
	return int(trend[last].At.Sub(trend[ref].At) / forecast.Day)
}

// rateFirst is the index of the first trend value inside the rate window, or
// -1 when there is none.
func rateFirst(trend []forecast.Point, now time.Time) int {
	start := now.Add(-rateWindow)
	for i, p := range trend {
		if p.At.After(now) {
			break
		}
		if !p.At.Before(start) {
			return i
		}
	}
	return -1
}

// rateEnds is the two trend values a rate is read across: the reference and
// the latest at or before now. False when the rate window holds none.
func rateEnds(trend []forecast.Point, now time.Time) (ref, last int, ok bool) {
	first := rateFirst(trend, now)
	if first < 0 {
		return 0, 0, false
	}
	last = first
	for last+1 < len(trend) && !trend[last+1].At.After(now) {
		last++
	}
	ref = first
	if first > 0 && trend[first].At.Sub(trend[first-1].At) <= trendReseed {
		ref = first - 1
	}
	return ref, last, true
}

// Since is the points at or after t. Points must be oldest first.
func Since(points []forecast.Point, t time.Time) []forecast.Point {
	for i, p := range points {
		if !p.At.Before(t) {
			return points[i:]
		}
	}
	return nil
}
