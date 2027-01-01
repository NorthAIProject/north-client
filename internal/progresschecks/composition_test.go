package progresschecks_test

import (
	"encoding/json"
	"math"
	"os"
	"testing"

	"github.com/NorthAIProject/north-client/internal/biometrics"
	"github.com/NorthAIProject/north-client/internal/progresschecks"
	"github.com/NorthAIProject/north-client/internal/progresschecks/bodycomp"
	"github.com/NorthAIProject/north-client/internal/progresschecks/progresscheck"
	"github.com/NorthAIProject/north-client/internal/shared/apitest"
	apperr "github.com/NorthAIProject/north-client/internal/shared/errors"
)

func tapeCheck(source string, estimated []string) progresschecks.Check {
	return progresschecks.Check{
		MeasuredOn: date(2026, 10, 15), Source: source,
		Measurements: progresscheck.Measurements{
			WeightKg: ptr(97), WaistCm: ptr(89), HipsCm: ptr(98), NeckCm: ptr(39.5), WaistNarrowCm: ptr(84),
		},
		Setup: progresscheck.Setup{HeightCm: ptr(182), Profile: bodycomp.Male, Estimated: estimated},
	}
}

// A waist read off a photo must never come back as a tape estimate: the photo
// would be agreeing with itself.
func TestOnlyTypedNumbersCountAsTape(t *testing.T) {
	t.Parallel()
	adult := progresschecks.Facts{BornOn: date(1990, 1, 1)}
	tests := []struct {
		name      string
		source    string
		estimated []string
		tape      bool
	}{
		{"typed by hand", progresscheck.SourceManual, nil, true},
		{"assisted by an older app that did not say which", progresscheck.SourceAssisted, nil, false},
		{"assisted, waist from the photo", progresscheck.SourceAssisted, []string{"waist"}, false},
		{"assisted, only the chest from the photo", progresscheck.SourceAssisted, []string{"chest"}, true},
		{"assisted, every number retyped", progresscheck.SourceAssisted, []string{}, true},
		{"called manual but names the waist", progresscheck.SourceManual, []string{"waist"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := progresschecks.Compose(tapeCheck(tt.source, tt.estimated), adult)
			if (got.TapePct != nil) != tt.tape || (got.WaistToHeight != nil) != tt.tape {
				t.Errorf("tape = %v, waist to height = %v, want present: %v", got.TapePct, got.WaistToHeight, tt.tape)
			}
		})
	}

	hips := tapeCheck(progresscheck.SourceAssisted, []string{"hips"})
	hips.Profile = bodycomp.Female
	if got := progresschecks.Compose(hips, adult); got.TapePct != nil {
		t.Errorf("hips from a photo fed the women's equation: %v", *got.TapePct)
	}
}

func TestComposeAge(t *testing.T) {
	t.Parallel()
	c := tapeCheck(progresscheck.SourceManual, nil) // measured 15 October 2026
	for name, tt := range map[string]struct {
		facts progresschecks.Facts
		want  string
	}{
		"turns 18 that day":  {progresschecks.Facts{BornOn: date(2008, 10, 15)}, ""},
		"turns 18 tomorrow":  {progresschecks.Facts{BornOn: date(2008, 10, 16)}, progresschecks.Under18},
		"no birth date":      {progresschecks.Facts{}, progresschecks.NoBirthDate},
		"well over eighteen": {progresschecks.Facts{BornOn: date(1970, 1, 1)}, ""},
	} {
		got := progresschecks.Compose(c, tt.facts)
		if got.Unavailable != tt.want || (got.Fat != nil) != (tt.want == "") {
			t.Errorf("%s: unavailable %q, fat %+v", name, got.Unavailable, got.Fat)
		}
		view := progresschecks.ProjectComposition(got)
		if (view.BMIBand != "") != (tt.want == "") || view.BMI == nil {
			t.Errorf("%s: band %q, BMI %v", name, view.BMIBand, view.BMI)
		}
	}
}

func TestSaveKeepsTheHeightOfTheDay(t *testing.T) {
	f := newFixture(t)
	f.recordBaseline(t) // 185 cm

	saved, err := f.svc.Save(f.ctx, f.user, progresschecks.Input{
		Measurements: progresscheck.Measurements{WaistCm: ptr(89), NeckCm: ptr(39.54), WaistNarrowCm: ptr(84)},
		Setup:        progresscheck.Setup{Profile: bodycomp.Male, Pose: progresscheck.Flexed, Estimated: []string{}},
	}, nil)
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	if _, err = f.bio.Record(f.ctx, f.user.ID, biometrics.Input{
		WeightKg: 102, HeightCm: 180, DateOfBirth: date(1990, 1, 1), Sex: "male",
	}); err != nil {
		t.Fatalf("change height: %v", err)
	}

	got, err := f.svc.Get(f.ctx, f.user, saved.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.HeightCm == nil || *got.HeightCm != 185 || *got.NeckCm != 39.5 || *got.WaistNarrowCm != 84 {
		t.Errorf("height %v, neck %v, narrow waist %v", got.HeightCm, got.NeckCm, got.WaistNarrowCm)
	}
	if got.Profile != bodycomp.Male || got.Pose != progresscheck.Flexed {
		t.Errorf("profile %q, pose %q", got.Profile, got.Pose)
	}
	if got.Estimated == nil {
		t.Error("\"none came from a photo\" was stored as \"did not say\"")
	}

	before, err := f.svc.Facts(f.ctx, f.user)
	if err != nil {
		t.Fatalf("facts: %v", err)
	}
	if bmi := progresschecks.Compose(got, before).BMI; math.Abs(*bmi-102/(1.85*1.85)) > 1e-9 {
		t.Errorf("BMI %v was worked out from today's height", *bmi)
	}
}

func TestSaveRefusesAnUnknownSetup(t *testing.T) {
	t.Parallel()
	_, err := progresscheck.Validate(progresscheck.Input{
		Measurements: progresscheck.Measurements{NeckCm: ptr(200)},
		Setup: progresscheck.Setup{
			HeightCm: ptr(20), Profile: "other", Pose: "jumping", Estimated: []string{"neck"},
		},
	}, date(2026, 10, 15))
	var fe apperr.FieldErrors
	if !apperr.As(err, &fe) {
		t.Fatalf("want field errors, got %v", err)
	}
	for _, field := range []string{"neck_cm", "height_cm", "equation_profile", "pose_state", "estimated_fields"} {
		if fe.Messages()[field] == "" {
			t.Errorf("no error on %s: %v", field, fe.Messages())
		}
	}
}

// vector is one worked example the apps check their own live line against, so
// what a person sees while typing is what the server answers.
type vector struct {
	Name          string                         `json:"name"`
	WeightKg      float64                        `json:"weightKg"`
	HeightCm      float64                        `json:"heightCm"`
	Profile       string                         `json:"equationProfile"`
	WaistCm       *float64                       `json:"waistCm,omitempty"`
	WaistNarrowCm *float64                       `json:"waistNarrowCm,omitempty"`
	HipsCm        *float64                       `json:"hipsCm,omitempty"`
	NeckCm        *float64                       `json:"neckCm,omitempty"`
	Want          progresschecks.CompositionView `json:"want"`
}

// The file is not named .golden.json because it is not an API response; the
// apps copy it beside the spec.
func TestCompositionVectors(t *testing.T) {
	t.Parallel()
	vectors := []vector{
		{Name: "design example", WeightKg: 97, HeightCm: 182, Profile: "male", WaistCm: ptr(89), NeckCm: ptr(39.5)},
		{Name: "women's equation", WeightKg: 64, HeightCm: 165, Profile: "female", WaistCm: ptr(76), WaistNarrowCm: ptr(70), HipsCm: ptr(96), NeckCm: ptr(33)},
		{Name: "women's equation without the narrow waist", WeightKg: 64, HeightCm: 165, Profile: "female", WaistCm: ptr(76), HipsCm: ptr(96), NeckCm: ptr(33)},
		{Name: "tape skipped", WeightKg: 80, HeightCm: 178, Profile: "skip", WaistCm: ptr(84)},
		{Name: "no neck yet", WeightKg: 80, HeightCm: 178, Profile: "male", WaistCm: ptr(84)},
		{Name: "underweight hides the target", WeightKg: 55, HeightCm: 180, Profile: "male", WaistCm: ptr(72), NeckCm: ptr(35)},
		{Name: "neck wider than waist", WeightKg: 80, HeightCm: 178, Profile: "male", WaistCm: ptr(50), NeckCm: ptr(60)},
	}
	for i, v := range vectors {
		vectors[i].Want = progresschecks.ProjectComposition(progresschecks.Compose(progresschecks.Check{
			MeasuredOn: date(2026, 10, 15), Source: progresscheck.SourceManual,
			Measurements: progresscheck.Measurements{
				WeightKg: &v.WeightKg, WaistCm: v.WaistCm, WaistNarrowCm: v.WaistNarrowCm, HipsCm: v.HipsCm, NeckCm: v.NeckCm,
			},
			Setup: progresscheck.Setup{HeightCm: &v.HeightCm, Profile: bodycomp.Profile(v.Profile)},
		}, goldenFacts))
	}
	apitest.AssertGolden(t, "composition_vectors.json", vectors)

	raw, err := os.ReadFile("testdata/composition_vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var back []vector
	if err := json.Unmarshal(raw, &back); err != nil || len(back) != len(vectors) {
		t.Errorf("the vectors do not read back: %d, %v", len(back), err)
	}
}
