package bodycomp_test

import (
	"math"
	"testing"

	"github.com/NorthAIProject/north-client/internal/progresschecks/bodycomp"
)

func ptr(v float64) *float64 { return &v }

func near(t *testing.T, name string, got *float64, want, tolerance float64) {
	t.Helper()
	if got == nil {
		t.Errorf("%s is missing, want %v", name, want)
		return
	}
	if math.Abs(*got-want) > tolerance {
		t.Errorf("%s = %v, want %v", name, *got, want)
	}
}

// The lookup tables printed at the back of the two Navy reports (84-11 men,
// 84-29 women), which are in inches and whole percent. One point of slack
// covers their rounding.
func TestNavyMatchesTheReportsTables(t *testing.T) {
	t.Parallel()
	const in = 2.54
	const neck = 35.0
	tests := []struct {
		profile       bodycomp.Profile
		girth, height float64
		want          float64
	}{
		{bodycomp.Male, 12, 60, 6},
		{bodycomp.Male, 20, 60, 24},
		{bodycomp.Male, 25, 60, 33},
		{bodycomp.Male, 30, 60, 40},
		{bodycomp.Female, 36, 58, 4},
		{bodycomp.Female, 45, 58, 19},
		{bodycomp.Female, 45, 62.5, 16},
		{bodycomp.Female, 50, 58, 27},
		{bodycomp.Female, 50, 62.5, 23},
	}
	for _, tt := range tests {
		tape := bodycomp.Tape{NeckCm: ptr(neck)}
		if tt.profile == bodycomp.Male {
			tape.WaistCm = ptr(tt.girth*in + neck)
		} else {
			tape.NarrowWaistCm, tape.HipsCm = ptr(tt.girth*in+neck-95), ptr(95)
		}
		got, ok := bodycomp.Navy(tt.profile, tape, tt.height*in)
		if !ok || math.Abs(got-tt.want) > 1 {
			t.Errorf("%s girth %v in, height %v in = %.1f (%v), the report prints %v", tt.profile, tt.girth, tt.height, got, ok, tt.want)
		}
	}
}

func TestNavyNeedsItsOwnWaist(t *testing.T) {
	t.Parallel()
	navelOnly := bodycomp.Tape{WaistCm: ptr(76), HipsCm: ptr(96), NeckCm: ptr(33)}
	if pct, ok := bodycomp.Navy(bodycomp.Female, navelOnly, 165); ok {
		t.Errorf("the women's equation took a waist at the navel and gave %.1f", pct)
	}
	narrowOnly := bodycomp.Tape{NarrowWaistCm: ptr(84), NeckCm: ptr(39.5)}
	if pct, ok := bodycomp.Navy(bodycomp.Male, narrowOnly, 182); ok {
		t.Errorf("the men's equation took the narrowest waist and gave %.1f", pct)
	}
	for _, p := range []bodycomp.Profile{"", bodycomp.Skip} {
		full := bodycomp.Tape{WaistCm: ptr(89), NarrowWaistCm: ptr(84), HipsCm: ptr(98), NeckCm: ptr(39.5)}
		if _, ok := bodycomp.Navy(p, full, 182); ok {
			t.Errorf("profile %q gave a tape estimate", p)
		}
	}
}

func TestNavyGivesNoAnswerRatherThanAnUnbelievableOne(t *testing.T) {
	t.Parallel()
	for name, tape := range map[string]bodycomp.Tape{
		"neck wider than waist": {WaistCm: ptr(40), NeckCm: ptr(60)},
		"equal":                 {WaistCm: ptr(60), NeckCm: ptr(60)},
		"far too lean":          {WaistCm: ptr(62), NeckCm: ptr(50)},
		"no neck":               {WaistCm: ptr(89)},
	} {
		if pct, ok := bodycomp.Navy(bodycomp.Male, tape, 182); ok {
			t.Errorf("%s gave %.1f", name, pct)
		}
	}
}

// design is the worked example the feature was designed around.
func design() bodycomp.Input {
	return bodycomp.Input{
		WeightKg: 97, HeightCm: 182, Profile: bodycomp.Male, Adult: true,
		Tape: bodycomp.Tape{WaistCm: ptr(89), NeckCm: ptr(39.5)},
	}
}

func TestComputeTheDesignsExample(t *testing.T) {
	t.Parallel()
	in := design()
	in.Photo = &bodycomp.Photo{Range: bodycomp.Range{Low: 18, High: 21}, Strong: true}
	got := bodycomp.Compute(in)

	near(t, "BMI", got.BMI, 29.28, 0.01)
	near(t, "waist to height", got.WaistToHeight, 0.489, 0.001)
	near(t, "tape", got.TapePct, 17.67, 0.01)
	if got.Fat == nil || got.Fat.Low != 18 || got.Fat.High != 21 {
		t.Fatalf("body fat = %+v, want 18 to 21", got.Fat)
	}
	if got.Fat.Source != bodycomp.SourceHybrid || got.Fat.Agreement != bodycomp.Agrees || got.Fat.Confidence != bodycomp.ModerateHigh {
		t.Errorf("evidence = %+v", got.Fat)
	}
	near(t, "lean low", &got.LeanKg.Low, 76.63, 0.01)
	near(t, "lean high", &got.LeanKg.High, 79.54, 0.01)
	near(t, "ffmi low", &got.FFMI.Low, 23.01, 0.01)
	near(t, "ffmi high", &got.FFMI.High, 23.89, 0.01)
	if got.Target == nil || *got.Target != (bodycomp.Range{Low: 8, High: 28}) {
		t.Errorf("target = %+v", got.Target)
	}
}

// waistFor is the waist that makes the design's example read pct on the tape.
func waistFor(t *testing.T, pct float64) *float64 {
	t.Helper()
	lo, hi := 60.0, 160.0
	for range 80 {
		mid := (lo + hi) / 2
		got, ok := bodycomp.Navy(bodycomp.Male, bodycomp.Tape{WaistCm: &mid, NeckCm: ptr(39.5)}, 182)
		if !ok || got < pct {
			lo = mid
		} else {
			hi = mid
		}
	}
	return &hi
}

func TestCombine(t *testing.T) {
	t.Parallel()
	strong := func(low, high float64) *bodycomp.Photo {
		return &bodycomp.Photo{Range: bodycomp.Range{Low: low, High: high}, Strong: true}
	}
	single := &bodycomp.Photo{Range: bodycomp.Range{Low: 18, High: 22}}
	limited := &bodycomp.Photo{Range: bodycomp.Range{Low: 17, High: 23}, Strong: true, Limited: true}

	tests := []struct {
		name  string
		tape  float64 // 0 is no tape
		photo *bodycomp.Photo
		want  bodycomp.Fat
	}{
		{"tape alone carries the equation's error", 18, nil, bodycomp.Fat{
			Range: bodycomp.Range{Low: 15, High: 22}, Source: bodycomp.SourceTape, Confidence: bodycomp.TapeOnly,
		}},
		{"photos alone are moderate at most", 0, strong(18, 21), bodycomp.Fat{
			Range: bodycomp.Range{Low: 18, High: 21}, Source: bodycomp.SourcePhoto, Confidence: bodycomp.Moderate,
		}},
		{"limited photos alone are low", 0, limited, bodycomp.Fat{
			Range: bodycomp.Range{Low: 17, High: 23}, Source: bodycomp.SourcePhoto, Confidence: bodycomp.Low,
		}},
		{"tape inside the photo range", 20, strong(18, 21), bodycomp.Fat{
			Range: bodycomp.Range{Low: 18, High: 21}, Source: bodycomp.SourceHybrid,
			Confidence: bodycomp.ModerateHigh, Agreement: bodycomp.Agrees,
		}},
		{"one photo and a tape are moderate", 20, single, bodycomp.Fat{
			Range: bodycomp.Range{Low: 18, High: 22}, Source: bodycomp.SourceHybrid,
			Confidence: bodycomp.Moderate, Agreement: bodycomp.Agrees,
		}},
		{"limited photos stay low even when the tape agrees", 20, limited, bodycomp.Fat{
			Range: bodycomp.Range{Low: 17, High: 23}, Source: bodycomp.SourceHybrid,
			Confidence: bodycomp.Low, Agreement: bodycomp.Agrees,
		}},
		{"a gap just inside three still agrees", 15.05, strong(18, 21), bodycomp.Fat{
			Range: bodycomp.Range{Low: 15, High: 21}, Source: bodycomp.SourceHybrid,
			Confidence: bodycomp.ModerateHigh, Agreement: bodycomp.Agrees,
		}},
		{"the design's conflict", 15.1, strong(19, 22), bodycomp.Fat{
			Range: bodycomp.Range{Low: 15, High: 22}, Source: bodycomp.SourceHybrid,
			Confidence: bodycomp.Low, Agreement: bodycomp.Differs,
		}},
		{"a conflict with the tape above", 27, strong(19, 22), bodycomp.Fat{
			Range: bodycomp.Range{Low: 19, High: 27}, Source: bodycomp.SourceHybrid,
			Confidence: bodycomp.Low, Agreement: bodycomp.Differs,
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			in := design()
			in.Tape = bodycomp.Tape{}
			if tt.tape > 0 {
				in.Tape = bodycomp.Tape{WaistCm: waistFor(t, tt.tape), NeckCm: ptr(39.5)}
			}
			in.Photo = tt.photo
			got := bodycomp.Compute(in)
			if got.Fat == nil || *got.Fat != tt.want {
				t.Errorf("got %+v, want %+v", got.Fat, tt.want)
			}
		})
	}
}

// Exactly three is the edge, so it is tested without the equation's rounding:
// the photo's edge is put three points from whatever the tape says.
func TestAGapOfExactlyThreeAgrees(t *testing.T) {
	t.Parallel()
	in := design()
	tape, _ := bodycomp.Navy(in.Profile, in.Tape, in.HeightCm)
	low := tape + 3
	if low-tape > 3 {
		low = math.Nextafter(low, 0)
	}
	in.Photo = &bodycomp.Photo{Range: bodycomp.Range{Low: low, High: low + 3}, Strong: true}
	if got := bodycomp.Compute(in).Fat.Agreement; got != bodycomp.Agrees {
		t.Errorf("a gap of three = %q, want agrees", got)
	}
	in.Photo = &bodycomp.Photo{Range: bodycomp.Range{Low: low + 0.01, High: low + 3}, Strong: true}
	if got := bodycomp.Compute(in).Fat.Agreement; got != bodycomp.Differs {
		t.Errorf("a gap just over three = %q, want differs", got)
	}
}

func TestComputeKeepsBodyFatFromAnyoneUnder18(t *testing.T) {
	t.Parallel()
	in := design()
	in.Adult = false
	in.Photo = &bodycomp.Photo{Range: bodycomp.Range{Low: 18, High: 21}, Strong: true}
	got := bodycomp.Compute(in)
	if got.TapePct != nil || got.Fat != nil || got.LeanKg != nil || got.FFMI != nil || got.Target != nil {
		t.Errorf("under 18 got %+v", got)
	}
	if got.BMI == nil || got.WaistToHeight == nil {
		t.Error("the plain ratios went too")
	}
}

func TestComputeHidesTheTargetWhenItCouldDoHarm(t *testing.T) {
	t.Parallel()
	in := design()
	in.WeightKg = 60 // BMI 18.1
	if got := bodycomp.Compute(in); got.Target != nil || got.Fat == nil {
		t.Errorf("underweight: target %+v, fat %+v", got.Target, got.Fat)
	}

	// Nobody chose an equation: the higher floor applies.
	in = design()
	in.Profile, in.Tape = bodycomp.Skip, bodycomp.Tape{}
	in.Photo = &bodycomp.Photo{Range: bodycomp.Range{Low: 18, High: 22}}
	if got := bodycomp.Compute(in); got.Target == nil || got.Target.Low != 16 {
		t.Errorf("skipped equation: target %+v, want a floor of 16", got.Target)
	}
}

func TestComputeWithoutHeightOrWeight(t *testing.T) {
	t.Parallel()
	if got := bodycomp.Compute(bodycomp.Input{WeightKg: 97, Adult: true}); got != (bodycomp.Result{}) {
		t.Errorf("no height gave %+v", got)
	}
	in := design()
	in.WeightKg = 0
	got := bodycomp.Compute(in)
	if got.BMI != nil || got.LeanKg != nil || got.Target != nil || got.Fat == nil {
		t.Errorf("no weight gave %+v", got)
	}
}

// Clients show the tape in whole points beside the range. Whatever the tape
// said, that number has to be inside what is shown.
func TestTheShownTapeIsInsideTheShownRange(t *testing.T) {
	t.Parallel()
	waist, neck := 70.0, 38.0
	for ; waist < 130; waist += 0.1 {
		w := waist
		got := bodycomp.Compute(bodycomp.Input{
			WeightKg: 90, HeightCm: 180, Profile: bodycomp.Male, Adult: true,
			Tape:  bodycomp.Tape{WaistCm: &w, NeckCm: &neck},
			Photo: &bodycomp.Photo{Range: bodycomp.Range{Low: 18, High: 21}, Strong: true},
		})
		if got.TapePct == nil {
			continue
		}
		sent := math.Round(*got.TapePct*10) / 10
		if shown := math.Round(sent); shown < got.Fat.Low || shown > got.Fat.High {
			t.Errorf("waist %.1f: tape %v%% beside %v to %v", waist, shown, got.Fat.Low, got.Fat.High)
		}
	}
}
