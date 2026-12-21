package tstat

import (
	"math"

	"github.com/NorthAIProject/north-client/internal/horizon/forecast"
	"github.com/NorthAIProject/north-client/internal/shared/i18n"
)

// A read is the one sentence under a chart: what the numbers say, in the
// words a sports scientist would use. It is chosen here, by fixed rules, and
// only worded by the catalogue (keys under trainingstats.*), so the same
// history always reads the same and no model is asked.

// Narration thresholds.
const (
	// StalledExposures is how many sessions without a record make a plateau
	// worth describing by its length rather than only as flat.
	StalledExposures = 3
	// slopeShown is the smallest weekly slope, in percent, that is stated as
	// a number. Below it the figure would print as "0.0 %".
	slopeShown = 0.05
	// SteadyKgPerWeek: a trend moving less than this is called steady. A
	// hundred grams a week is under what a bathroom scale resolves.
	SteadyKgPerWeek = 0.1
	// FastLossPctPerWeek is the weekly loss, in percent of body weight,
	// above which the read says so. It states the figure and nothing more.
	FastLossPctPerWeek = 1.0
)

// LiftRead is what a lift's read is chosen from.
type LiftRead struct {
	// Status is forecast.Progress's state.
	Status string
	// Sessions is how many the last six weeks hold.
	Sessions int
	// SlopePctPerWeek is the eight-week trend; HasSlope is false when none
	// could be fitted.
	SlopePctPerWeek float64
	HasSlope        bool
	// ExposuresSincePR and MarkKg are ExposuresSincePR and MarkToBeat of the
	// whole series.
	ExposuresSincePR int
	MarkKg           float64
}

// Variant names the sentence: the last part of its catalogue key. Empty for
// a status this package does not know, which then gets no read rather than
// a wrong one.
func (r LiftRead) Variant() string {
	shown := r.HasSlope && math.Abs(r.SlopePctPerWeek) >= slopeShown
	switch r.Status {
	case forecast.ProgressInsufficient:
		if r.Sessions >= forecast.ProgressMinSessions {
			// Enough sessions, none of them in the last four weeks.
			return "insufficient_recent"
		}
		return "insufficient"
	case forecast.ProgressProgressing:
		switch {
		case !shown:
			return ""
		case r.ExposuresSincePR == 0:
			return "progressing_record"
		default:
			return "progressing"
		}
	case forecast.ProgressHolding:
		return "holding"
	case forecast.ProgressPlateau:
		if r.ExposuresSincePR >= StalledExposures {
			return "plateau_stalled"
		}
		return "plateau"
	case forecast.ProgressSliding:
		if shown {
			return "sliding"
		}
		return "sliding_slight"
	}
	return ""
}

// In is the read in tag's language, with weights in the person's unit.
func (r LiftRead) In(tag string, imperial bool) string {
	variant := r.Variant()
	if variant == "" {
		return ""
	}
	key := "trainingstats.lift.read." + variant
	slope := i18n.FormatDecimal(tag, math.Abs(r.SlopePctPerWeek), 1)
	mark, unit := Mass(r.MarkKg, imperial)
	switch variant {
	case "insufficient":
		return i18n.TranslateF(tag, key, r.Sessions, forecast.ProgressMinSessions)
	case "progressing", "sliding":
		return i18n.TranslateF(tag, key, slope)
	case "progressing_record":
		return i18n.TranslateF(tag, key, slope, i18n.FormatDecimal(tag, mark, 1), unit)
	case "plateau_stalled":
		return i18n.TranslateF(tag, key, r.ExposuresSincePR, i18n.FormatDecimal(tag, mark, 1), unit)
	default:
		// Formatted even with nothing to put in: a sentence may carry a
		// literal percent sign, written "%%" in the catalogue.
		return i18n.TranslateF(tag, key)
	}
}

// WeightRead is what the body-weight read is chosen from.
type WeightRead struct {
	// Readings is the days weighed in the last two weeks, and SpanDays how
	// many days the rate would be read across (RateSpanDays).
	Readings int
	SpanDays int
	// RateKgPerWeek is RatePerWeek; HasRate is false when it had too little
	// to go on.
	RateKgPerWeek float64
	HasRate       bool
	// TrendKg is the latest trend value.
	TrendKg float64
}

// Variant names the sentence: the last part of its catalogue key.
func (r WeightRead) Variant() string {
	switch {
	case !r.HasRate && r.Readings >= RateMinReadings:
		// Enough days weighed, all of them in the last few.
		return "needs_span"
	case !r.HasRate:
		return "needs_data"
	case math.Abs(r.RateKgPerWeek) < SteadyKgPerWeek:
		return "steady"
	case r.RateKgPerWeek > 0:
		return "rising"
	case r.TrendKg > 0 && 100*-r.RateKgPerWeek/r.TrendKg > FastLossPctPerWeek:
		return "falling_fast"
	default:
		return "falling"
	}
}

// In is the read in tag's language, with weights in the person's unit. The
// rate is written to two places in kilograms and one in pounds: about the
// same resolution in either.
func (r WeightRead) In(tag string, imperial bool) string {
	variant := r.Variant()
	key := "trainingstats.weight.read." + variant
	switch variant {
	case "needs_data":
		return i18n.TranslateF(tag, key, r.Readings, RateMinReadings)
	case "needs_span":
		return i18n.TranslateF(tag, key, r.SpanDays, RateMinSpanDays)
	}
	places := 2
	if imperial {
		places = 1
	}
	trend, unit := Mass(r.TrendKg, imperial)
	rate, _ := Mass(math.Abs(r.RateKgPerWeek), imperial)
	return i18n.TranslateF(tag, key, i18n.FormatDecimal(tag, trend, 1), unit, i18n.FormatDecimal(tag, rate, places))
}
