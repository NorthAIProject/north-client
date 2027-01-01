package progresscheck

import (
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/NorthAIProject/north-client/internal/progresschecks/bodycomp"
)

// Quality is how well a set of photos could be read for body fat.
type Quality string

const (
	Usable   Quality = "usable"
	Limited  Quality = "limited"
	Rejected Quality = "rejected"
)

// Qualities is every quality a model may answer with.
var Qualities = []string{string(Usable), string(Limited), string(Rejected)}

// Rejections is every reason a model may give for refusing photos.
var Rejections = []string{
	"too_dark", "overexposed", "blurry", "loose_clothing", "torso_obscured",
	"extreme_angle", "multiple_subjects", "non_adult_or_uncertain", "not_body_photo",
}

// RejectedNotReadable is the server's own reason: the answer was a number no
// body has, so the photos were misread.
const RejectedNotReadable = "not_readable"

// Lightings is every kind of light a model may report. All but neutral and
// unknown flatter or hide definition.
var Lightings = []string{"neutral", "harsh_downlight", "backlit", "dim", "unknown"}

// The least a photo range may span, in percentage points: with two or more
// photos including the front, with fewer, and when something limited them.
const (
	minWidthStrong  = 3
	minWidthSingle  = 4
	minWidthLimited = 6
)

const (
	maxRetakeTips = 3
	maxCues       = 4
	maxCueLength  = 160
)

// BodyFatReply is a model's answer about body fat, before anything believes
// it. Zero percentages mean it gave none.
type BodyFatReply struct {
	Quality            string   `json:"quality_status"`
	RejectionReasons   []string `json:"rejection_reasons"`
	RetakeTips         []string `json:"retake_tips"`
	Lighting           string   `json:"lighting_bias"`
	VisualCues         []string `json:"visual_cues"`
	UncertaintyFactors []string `json:"uncertainty_factors"`
	LowPct             float64  `json:"bf_low_pct"`
	HighPct            float64  `json:"bf_high_pct"`
	Confidence         string   `json:"confidence"`
}

// Problem is what makes a reply worth asking for again, worded for the model.
// A rejection never is: refusing is a complete answer.
func (r BodyFatReply) Problem() error {
	if !slices.Contains(Qualities, r.Quality) {
		return errors.New("quality_status must be usable, limited or rejected")
	}
	if Quality(r.Quality) != Rejected && r.LowPct >= r.HighPct {
		return errors.New("bf_low_pct must be below bf_high_pct, and both are needed unless quality_status is rejected")
	}
	return nil
}

// PhotoEstimate is a validated reading of body fat from photos, kept without
// the photos.
type PhotoEstimate struct {
	ID uuid.UUID
	bodycomp.Range
	// Quality is Usable or Limited; rejected photos give no estimate.
	Quality            Quality
	Lighting           string
	Poses              []Pose
	PoseState          PoseState
	VisualCues         []string
	UncertaintyFactors []string
	// Provider is who read the photos, as the person was told before sending.
	Provider string
	// Model is what answered, empty when the provider did not say.
	Model         string
	PromptVersion int
	CreatedAt     time.Time
}

// Photo is the estimate as composition reads it.
func (e PhotoEstimate) Photo() *bodycomp.Photo {
	return &bodycomp.Photo{Range: e.Range, Strong: strongPoses(e.Poses), Limited: e.Quality == Limited}
}

// Rejection is why photos gave no estimate and what would fix it.
type Rejection struct {
	Reasons []string
	Tips    []string
}

// Judge turns a reply into an estimate or a rejection; exactly one is set. It
// decides the range's width and quality from what the server knows about the
// photos, never from what the model says it was given.
func (r BodyFatReply) Judge(poses []Pose, state PoseState) (*PhotoEstimate, *Rejection) {
	if Quality(r.Quality) == Rejected {
		return nil, &Rejection{Reasons: known(r.RejectionReasons, Rejections), Tips: clean(r.RetakeTips, maxRetakeTips)}
	}
	if r.LowPct < bodycomp.MinPct || r.HighPct > bodycomp.MaxPct {
		return nil, &Rejection{Reasons: []string{RejectedNotReadable}, Tips: clean(r.RetakeTips, maxRetakeTips)}
	}

	lighting := "unknown"
	if slices.Contains(Lightings, r.Lighting) {
		lighting = r.Lighting
	}
	quality := Usable
	if Quality(r.Quality) == Limited || state == Flexed || r.Confidence == "low" ||
		(lighting != "neutral" && lighting != "unknown") {
		quality = Limited
	}
	width := float64(minWidthSingle)
	switch {
	case quality == Limited:
		width = minWidthLimited
	case strongPoses(poses):
		width = minWidthStrong
	}
	return &PhotoEstimate{
		Range:   widen(bodycomp.Range{Low: r.LowPct, High: r.HighPct}, width),
		Quality: quality, Lighting: lighting, Poses: poses, PoseState: state,
		VisualCues: clean(r.VisualCues, maxCues), UncertaintyFactors: clean(r.UncertaintyFactors, maxCues),
	}, nil
}

// strongPoses is two or more photos with the front among them.
func strongPoses(poses []Pose) bool { return len(poses) >= 2 && slices.Contains(poses, Front) }

// widen stretches a range about its middle to at least width, moving it
// inside the believable bounds rather than cutting it there.
func widen(r bodycomp.Range, width float64) bodycomp.Range {
	if r.High-r.Low >= width {
		return r
	}
	low := min(max(r.Mid()-width/2, bodycomp.MinPct), bodycomp.MaxPct-width)
	return bodycomp.Range{Low: low, High: low + width}
}

// known keeps the values a client can name, each once.
func known(values, allowed []string) []string {
	out := []string{}
	for _, v := range values {
		if slices.Contains(allowed, v) && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

// clean is up to limit short lines with the empty ones dropped.
func clean(lines []string, limit int) []string {
	out := []string{}
	for _, l := range lines {
		if l = clip(strings.TrimSpace(l), maxCueLength); l != "" && len(out) < limit {
			out = append(out, l)
		}
	}
	return out
}
