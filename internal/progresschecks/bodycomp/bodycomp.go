// Package bodycomp works out body composition from a progress check: BMI,
// waist to height, the tape-measure body fat estimate, and how that and a
// photo reading combine into one range.
//
// Arithmetic only. It calls no model, reads no database, and judges no
// number: every body fat figure it gives is a range with the evidence behind
// it, because neither a tape nor a photo is a measurement of fat.
package bodycomp

import "math"

// Profile is which of the two tape equations applies. It names an equation,
// not a person: someone may pick either, or none.
type Profile string

const (
	Male   Profile = "male"
	Female Profile = "female"
	// Skip leaves the tape estimate out.
	Skip Profile = "skip"
)

// ParseProfile accepts a profile as a client sends it. Empty is allowed and
// means nobody chose one.
func ParseProfile(s string) (Profile, bool) {
	switch p := Profile(s); p {
	case "", Male, Female, Skip:
		return p, true
	}
	return "", false
}

// Tape is the circumferences a person read off a tape, in centimetres. Nil is
// not measured. A number that came from a photo does not belong here: it would
// let a photo agree with itself.
type Tape struct {
	// WaistCm is at the navel, which is where the men's equation measures.
	WaistCm *float64
	// NarrowWaistCm is the narrowest point between ribs and navel, which is
	// where the women's equation measures.
	NarrowWaistCm *float64
	HipsCm        *float64
	NeckCm        *float64
}

// Range is a span of percentages, kilograms or index points.
type Range struct {
	Low  float64
	High float64
}

// Mid is the middle of the range.
func (r Range) Mid() float64 { return (r.Low + r.High) / 2 }

// Photo is a validated photo reading.
type Photo struct {
	Range
	// Strong is two or more photos including the front, of good quality.
	Strong bool
	// Limited is a reading the light, pose or angle made less certain.
	Limited bool
}

// Input is everything a check knows that composition is worked out from.
type Input struct {
	WeightKg float64
	HeightCm float64
	Profile  Profile
	Tape     Tape
	Photo    *Photo
	// Adult gates everything but plain BMI and waist to height: the bands and
	// equations were made for adults.
	Adult bool
}

// Source says what a body fat range rests on.
type Source string

const (
	SourceTape   Source = "tape"
	SourcePhoto  Source = "photo"
	SourceHybrid Source = "hybrid"
)

// Confidence is how far a range should be trusted. There is no "high": that
// would take a scan.
type Confidence string

const (
	TapeOnly     Confidence = "tape_only"
	Low          Confidence = "low"
	Moderate     Confidence = "moderate"
	ModerateHigh Confidence = "moderate_high"
)

// Agreement is how a tape estimate and a photo reading of the same check
// compare. Empty when only one of them exists.
type Agreement string

const (
	Agrees  Agreement = "agrees"
	Differs Agreement = "differs"
)

// Fat is the body fat range and what it rests on.
type Fat struct {
	// Range is in whole percentage points.
	Range
	Source     Source
	Confidence Confidence
	Agreement  Agreement
}

// Result is a check's composition. Nil means there was not enough to say.
type Result struct {
	BMI           *float64
	WaistToHeight *float64
	// TapePct is the tape equation's own answer, before its error is added.
	TapePct *float64
	Fat     *Fat
	// LeanKg and FFMI follow from the displayed body fat range, so the numbers
	// on one screen agree with each other.
	LeanKg *Range
	FFMI   *Range
	// Target bounds the "what would I weigh at" slider. Nil hides it.
	Target *Range
}

const (
	// MinPct and MaxPct bound a believable body fat percentage. Outside them
	// something was misread, so there is no answer rather than a clamped one.
	MinPct = 3
	MaxPct = 65

	// agreeGap is how far a tape estimate may sit from the nearest edge of a
	// photo range before the two are said to differ.
	agreeGap = 3

	// underweightBMI is where the target slider disappears.
	underweightBMI = 18.5
)

// The tape equations' errors against underwater weighing, in percentage
// points. Men: Hodgdon and Beckett, NHRC report 84-11, 3.52. Women: report
// 84-29, 3.72 where the equation was made and 4.04 when tested on other Navy
// women; the larger one is used.
const (
	maleError   = 3.5
	femaleError = 4.0
)

// Compute works out a check's composition.
func Compute(in Input) Result {
	var out Result
	if in.HeightCm <= 0 {
		return out
	}
	m := in.HeightCm / 100
	if in.WeightKg > 0 {
		bmi := in.WeightKg / (m * m)
		out.BMI = &bmi
	}
	if in.Tape.WaistCm != nil {
		ratio := *in.Tape.WaistCm / in.HeightCm
		out.WaistToHeight = &ratio
	}
	if !in.Adult {
		return out
	}

	if pct, ok := Navy(in.Profile, in.Tape, in.HeightCm); ok {
		out.TapePct = &pct
	}
	out.Fat = combine(out.TapePct, in.Profile, in.Photo)
	if out.Fat == nil || in.WeightKg <= 0 {
		return out
	}

	lean := Range{
		Low:  in.WeightKg * (1 - out.Fat.High/100),
		High: in.WeightKg * (1 - out.Fat.Low/100),
	}
	out.LeanKg = &lean
	out.FFMI = &Range{Low: ffmi(lean.Low, m), High: ffmi(lean.High, m)}
	if *out.BMI >= underweightBMI {
		t := targetBounds(in.Profile)
		out.Target = &t
	}
	return out
}

// Navy is the Hodgdon and Beckett tape estimate, in percent. False when a
// circumference it needs is missing or the answer is not believable.
//
// Both reports give body density from centimetres and turn it into fat with
// Siri's equation. The men's waist is at the navel (abdomen II) and the
// women's at the narrowest point (abdomen I); swapping them moves the answer
// by about three points.
func Navy(p Profile, t Tape, heightCm float64) (float64, bool) {
	if heightCm <= 0 || t.NeckCm == nil {
		return 0, false
	}
	var girth, density float64
	switch p {
	case Male:
		if t.WaistCm == nil {
			return 0, false
		}
		girth = *t.WaistCm - *t.NeckCm
		density = 1.0324 - 0.19077*math.Log10(girth) + 0.15456*math.Log10(heightCm)
	case Female:
		if t.NarrowWaistCm == nil || t.HipsCm == nil {
			return 0, false
		}
		girth = *t.NarrowWaistCm + *t.HipsCm - *t.NeckCm
		density = 1.29579 - 0.35004*math.Log10(girth) + 0.22100*math.Log10(heightCm)
	default:
		return 0, false
	}
	if girth <= 0 || density <= 0 {
		return 0, false
	}
	pct := 495/density - 450
	if math.IsNaN(pct) || pct < MinPct || pct > MaxPct {
		return 0, false
	}
	return pct, true
}

// combine puts the two kinds of evidence together. Where both exist the range
// is stretched to hold both, never averaged: an average would hide that they
// disagree.
func combine(tape *float64, p Profile, photo *Photo) *Fat {
	switch {
	case tape == nil && photo == nil:
		return nil
	case photo == nil:
		e := maleError
		if p == Female {
			e = femaleError
		}
		return &Fat{
			Range:  whole(Range{Low: *tape - e, High: *tape + e}),
			Source: SourceTape, Confidence: TapeOnly,
		}
	case tape == nil:
		return &Fat{Range: whole(photo.Range), Source: SourcePhoto, Confidence: photoConfidence(*photo)}
	}

	// The tenth a client is sent: rounding that to a whole point then always
	// lands inside the range, which is rounded from the same number.
	shown := math.Round(*tape*10) / 10
	out := &Fat{
		Range:  whole(Range{Low: math.Min(photo.Low, shown), High: math.Max(photo.High, shown)}),
		Source: SourceHybrid, Agreement: Agrees, Confidence: photoConfidence(*photo),
	}
	gap := math.Max(0, math.Max(photo.Low-*tape, *tape-photo.High))
	switch {
	case gap > agreeGap:
		out.Agreement, out.Confidence = Differs, Low
	case photo.Strong && !photo.Limited:
		out.Confidence = ModerateHigh
	}
	return out
}

func photoConfidence(p Photo) Confidence {
	if p.Limited {
		return Low
	}
	return Moderate
}

// ffmi is lean mass over height squared, adjusted to a height of 1.8 m.
func ffmi(leanKg, m float64) float64 { return leanKg/(m*m) + 6.1*(1.8-m) }

// targetBounds is how low and high the slider goes. The higher pair is used
// when nobody chose an equation, so it cannot offer someone a level that is
// too low for them.
func targetBounds(p Profile) Range {
	if p == Male {
		return Range{Low: 8, High: 28}
	}
	return Range{Low: 16, High: 35}
}

// whole rounds a range to whole points inside the believable bounds.
func whole(r Range) Range {
	return Range{
		Low:  math.Round(math.Max(MinPct, r.Low)),
		High: math.Round(math.Min(MaxPct, r.High)),
	}
}
