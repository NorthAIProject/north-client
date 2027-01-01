package progresschecks

import (
	"context"
	"math"
	"time"

	"github.com/google/uuid"

	"github.com/NorthAIProject/north-client/internal/biometrics/biometric"
	"github.com/NorthAIProject/north-client/internal/day/day"
	"github.com/NorthAIProject/north-client/internal/progresschecks/bodycomp"
	apperr "github.com/NorthAIProject/north-client/internal/shared/errors"
	"github.com/NorthAIProject/north-client/internal/users"
)

// adultAge is when the body fat equations, photo readings and BMI bands begin
// to apply.
const adultAge = 18

// Why a check has no body fat, in words a client switches on.
const (
	NoBirthDate = "birth_date"
	Under18     = "under_18"
)

// Facts is what composition reads from the person rather than from the check.
// The zero value is someone who never recorded their measurements.
type Facts struct {
	HeightCm float64
	BornOn   time.Time
}

// Facts loads them once, so a list of checks does not ask for each one.
func (s *Service) Facts(ctx context.Context, user users.User) (Facts, error) {
	b, err := s.weights.Current(ctx, user.ID)
	if apperr.Is(err, apperr.ErrNotFound) {
		return Facts{}, nil
	}
	if err != nil {
		return Facts{}, err
	}
	return Facts{HeightCm: b.HeightCm, BornOn: b.DateOfBirth}, nil
}

// blocked says why body fat is not worked out for someone on a day, or "".
func (f Facts) blocked(on time.Time) string {
	if f.BornOn.IsZero() {
		return NoBirthDate
	}
	if (biometric.Biometric{DateOfBirth: f.BornOn}).AgeYears(on) < adultAge {
		return Under18
	}
	return ""
}

// Composition is a check's results, and why body fat is missing when the
// person's age is the reason.
type Composition struct {
	bodycomp.Result
	Unavailable string
}

// Compose works out a check's composition. The height recorded with the check
// wins over today's, and age is taken on the day the check was made.
func Compose(c Check, f Facts) Composition {
	in := bodycomp.Input{HeightCm: f.HeightCm, Profile: c.Profile, Tape: c.Tape()}
	if c.HeightCm != nil {
		in.HeightCm = *c.HeightCm
	}
	if c.WeightKg != nil {
		in.WeightKg = *c.WeightKg
	}
	if c.PhotoEstimate != nil {
		in.Photo = c.PhotoEstimate.Photo()
	}
	out := Composition{Unavailable: f.blocked(c.MeasuredOn)}
	in.Adult = out.Unavailable == ""
	out.Result = bodycomp.Compute(in)
	return out
}

// BodyFat is the body fat range of each check that has one, by check id, for
// an export.
func (s *Service) BodyFat(ctx context.Context, user users.User, checks []Check) (map[uuid.UUID]bodycomp.Fat, error) {
	facts, err := s.Facts(ctx, user)
	if err != nil {
		return nil, err
	}
	out := map[uuid.UUID]bodycomp.Fat{}
	for _, c := range checks {
		if fat := Compose(c, facts).Fat; fat != nil {
			out[c.ID] = *fat
		}
	}
	return out, nil
}

// RangeView is a low and a high in the unit its field names.
type RangeView struct {
	Low  float64 `json:"low"`
	High float64 `json:"high"`
}

// BodyFatView is the body fat range with what it rests on. Always show it as a
// range, with its confidence.
type BodyFatView struct {
	RangeView
	// Source is tape, photo or hybrid, as an open string.
	Source string `json:"source"`
	// Confidence is tape_only, low, moderate or moderate_high, as an open
	// string.
	Confidence string `json:"confidence"`
	// Agreement is agrees or differs, as an open string, when a check has both
	// a tape estimate and a photo reading.
	Agreement string `json:"agreement,omitempty"`
}

// CompositionView is what a check's numbers work out to. Anything absent
// could not be worked out.
type CompositionView struct {
	BMI     *float64 `json:"bmi,omitempty"`
	BMIBand string   `json:"bmiBand,omitempty"`
	// WaistToHeight is the waist at the navel over height.
	WaistToHeight *float64     `json:"waistToHeight,omitempty"`
	TapePct       *float64     `json:"tapePct,omitempty"`
	BodyFat       *BodyFatView `json:"bodyFat,omitempty"`
	LeanKg        *RangeView   `json:"leanKg,omitempty"`
	FFMI          *RangeView   `json:"ffmi,omitempty"`
	// TargetPct bounds the target slider; absent, there is no slider.
	TargetPct *RangeView `json:"targetPct,omitempty"`
	// Unavailable is birth_date or under_18, as an open string, when that is
	// why there is no body fat.
	Unavailable string `json:"unavailable,omitempty"`
}

// ProjectComposition is a composition's payload.
func ProjectComposition(c Composition) CompositionView {
	out := CompositionView{
		BMI: rounded(c.BMI, 1), WaistToHeight: rounded(c.WaistToHeight, 2), TapePct: rounded(c.TapePct, 1),
		LeanKg: rangeView(c.LeanKg), FFMI: rangeView(c.FFMI), TargetPct: rangeView(c.Target),
		Unavailable: c.Unavailable,
	}
	if c.BMI != nil && c.Unavailable == "" {
		out.BMIBand = string(day.CategoryFor(*c.BMI))
	}
	if c.Fat != nil {
		out.BodyFat = &BodyFatView{
			RangeView: RangeView{Low: c.Fat.Low, High: c.Fat.High},
			Source:    string(c.Fat.Source), Confidence: string(c.Fat.Confidence), Agreement: string(c.Fat.Agreement),
		}
	}
	return out
}

func rangeView(r *bodycomp.Range) *RangeView {
	if r == nil {
		return nil
	}
	return &RangeView{Low: roundTo(r.Low, 1), High: roundTo(r.High, 1)}
}

func rounded(v *float64, decimals int) *float64 {
	if v == nil {
		return nil
	}
	r := roundTo(*v, decimals)
	return &r
}

func roundTo(v float64, decimals int) float64 {
	scale := math.Pow(10, float64(decimals))
	return math.Round(v*scale) / scale
}
