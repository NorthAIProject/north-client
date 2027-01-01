package progresschecks

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/google/uuid"

	"github.com/NorthAIProject/north-client/internal/ai"
	"github.com/NorthAIProject/north-client/internal/ai/prompts"
	"github.com/NorthAIProject/north-client/internal/photoassist"
	"github.com/NorthAIProject/north-client/internal/progresschecks/bodycomp"
	"github.com/NorthAIProject/north-client/internal/progresschecks/progresscheck"
	"github.com/NorthAIProject/north-client/internal/shared/aiattr"
	apperr "github.com/NorthAIProject/north-client/internal/shared/errors"
	"github.com/NorthAIProject/north-client/internal/spend"
	"github.com/NorthAIProject/north-client/internal/users"
)

// bodyFatPromptVersion is stored with every estimate. Raise it with any change
// to the prompt or the checks that could move a result.
const bodyFatPromptVersion = 1

// maxBodyFatTokens stays under what the Anthropic client turns thinking on at,
// and fits the longest answer the schema allows.
const maxBodyFatTokens = 900

// BodyFatOff is why photos cannot be read for body fat when it is not the
// person's age: switched off, or no provider may read them.
const BodyFatOff = "off"

// WithBodyFatPhotos switches reading body fat from photos on or off.
func (s *Service) WithBodyFatPhotos(on bool) *Service {
	s.bodyFatPhotos = on
	return s
}

// BodyFatUnavailable is why this person cannot have photos read for body fat,
// or "" when they can. It does not look at the provider.
func (s *Service) BodyFatUnavailable(ctx context.Context, user users.User) (string, error) {
	if !s.bodyFatPhotos {
		return BodyFatOff, nil
	}
	facts, err := s.Facts(ctx, user)
	if err != nil {
		return "", err
	}
	return facts.blocked(s.today(user)), nil
}

// BodyFatSetup is what goes to the model beside the photos. Tape measurements
// are deliberately not among it: a reading that had seen them could not be
// compared with them.
type BodyFatSetup struct {
	HeightCm *float64
	WeightKg *float64
	Profile  bodycomp.Profile
	Pose     progresscheck.PoseState
}

// BodyFatReading is one answer about a set of photos: an estimate or a
// rejection, and who read them.
type BodyFatReading struct {
	Estimate  *PhotoEstimate
	Rejection *progresscheck.Rejection
	By        Destination
}

// ReadBodyFat asks for a body fat range from today's photos. The photos are
// not stored. An estimate is kept without them, so the save that follows names
// it instead of sending numbers a client could have made up.
func (s *Service) ReadBodyFat(ctx context.Context, user users.User, setup BodyFatSetup, uploads []PhotoUpload) (BodyFatReading, error) {
	switch reason, err := s.BodyFatUnavailable(ctx, user); {
	case err != nil:
		return BodyFatReading{}, err
	case reason == BodyFatOff:
		return BodyFatReading{}, ErrAssistUnavailable
	case reason == NoBirthDate:
		return BodyFatReading{}, apperr.FieldErrors{}.Add("date_of_birth", "Add your date of birth first. Body fat ranges are for adults.")
	case reason != "":
		return BodyFatReading{}, apperr.FieldErrors{}.Add("date_of_birth", "Body fat ranges are for people aged 18 and over.")
	}
	// The same bounds, and the same rounding, a saved check gets.
	if _, err := progresscheck.Validate(Input{
		Measurements: Measurements{WeightKg: setup.WeightKg},
		Setup:        progresscheck.Setup{HeightCm: setup.HeightCm, Profile: setup.Profile, Pose: setup.Pose},
	}, s.today(user)); err != nil {
		return BodyFatReading{}, err
	}
	if setup.Profile == bodycomp.Skip {
		setup.Profile = ""
	}
	// The check takes its pose from the reading, so the reading has to have one.
	if setup.Pose == "" {
		setup.Pose = progresscheck.Relaxed
	}
	dest, err := s.assist.Destination(ctx, user.ID)
	if err != nil {
		return BodyFatReading{}, err
	}
	estimate, rejection, err := askBodyFat(ctx, dest, user, setup, uploads)
	if err != nil {
		return BodyFatReading{}, err
	}
	if rejection != nil {
		return BodyFatReading{Rejection: rejection, By: dest}, nil
	}
	saved, err := s.repo.CreatePhotoEstimate(ctx, user.ID, *estimate)
	if err != nil {
		return BodyFatReading{}, err
	}
	return BodyFatReading{Estimate: &saved, By: dest}, nil
}

// askBodyFat sends the photos and judges the answer. Exactly one of the
// estimate and the rejection is set when there is no error.
func askBodyFat(ctx context.Context, dest Destination, user users.User, setup BodyFatSetup, uploads []PhotoUpload) (*PhotoEstimate, *progresscheck.Rejection, error) {
	photos, err := readEstimatePhotos(uploads)
	if err != nil {
		return nil, nil, err
	}
	poses := make([]progresscheck.Pose, len(uploads))
	for i, u := range uploads {
		poses[i] = u.Pose
	}

	about, err := json.Marshal(bodyFatInput{
		HeightCm: setup.HeightCm, WeightKg: setup.WeightKg,
		Profile: setup.Profile, Pose: setup.Pose, Angles: poses,
	})
	if err != nil {
		return nil, nil, apperr.Wrap(err, "encode body fat input")
	}
	parts := append([]ai.Part{ai.TextPart(string(about))}, photos...)
	parts = append(parts, ai.TextPart("Estimate the body fat range. Write the text fields in "+photoassist.Language(user)+"."))

	var reply progresscheck.BodyFatReply
	ctx = aiattr.WithUser(ctx, user.ID, spend.SurfaceProgressBodyFat)
	model, err := dest.Read(ctx, prompts.ProgressBodyFat, parts, bodyFatSchema, maxBodyFatTokens, func(raw []byte) error {
		// A fresh value each time, so a retry cannot inherit the first answer.
		var r progresscheck.BodyFatReply
		if json.Unmarshal(raw, &r) != nil {
			return photoassist.ErrNotJSON
		}
		reply = r
		return r.Problem()
	})
	if err != nil {
		return nil, nil, err
	}

	estimate, rejection := reply.Judge(poses, setup.Pose)
	if estimate != nil {
		estimate.Provider, estimate.Model, estimate.PromptVersion = dest.Label, model, bodyFatPromptVersion
	}
	return estimate, rejection, nil
}

// unsavedEstimate finds the estimate a check is being saved with. One that is
// gone, already saved, or someone else's reads the same.
func (s *Service) unsavedEstimate(ctx context.Context, user users.User, id *uuid.UUID) (*PhotoEstimate, error) {
	if id == nil {
		return nil, nil
	}
	e, err := s.repo.UnsavedPhotoEstimate(ctx, *id, user.ID)
	if errors.Is(err, apperr.ErrNotFound) {
		return nil, apperr.FieldErrors{}.Add("photo_estimate_id", "That photo estimate is no longer available. Estimate from the photos again.")
	}
	if err != nil {
		return nil, err
	}
	return &e, nil
}

// bodyFatInput is the one line of facts sent with the photos.
type bodyFatInput struct {
	HeightCm *float64                `json:"height_cm,omitempty"`
	WeightKg *float64                `json:"weight_kg,omitempty"`
	Profile  bodycomp.Profile        `json:"equation_profile,omitempty"`
	Pose     progresscheck.PoseState `json:"pose_state,omitempty"`
	Angles   []progresscheck.Pose    `json:"photo_angles"`
}

// bodyFatSchema has every field required: OpenAI's strict mode refuses a
// schema with optional ones. Zero stands for "no estimate". What was seen
// comes before the numbers, so the numbers are written from it.
var bodyFatSchema = ai.Object("An approximate body fat range read from progress photos.", map[string]*ai.Schema{
	"quality_status":      ai.Enum("Whether the photos can be read.", progresscheck.Qualities...),
	"rejection_reasons":   ai.Array("Why the photos were rejected; empty otherwise.", ai.Enum("One reason.", progresscheck.Rejections...)),
	"retake_tips":         ai.Array("Up to 3 specific tips when rejected; empty otherwise.", ai.String("One short tip.")),
	"lighting_bias":       ai.Enum("The light in the photos.", progresscheck.Lightings...),
	"visual_cues":         ai.Array("Up to 4 short neutral observations; empty when rejected.", ai.String("One observation.")),
	"uncertainty_factors": ai.Array("Up to 4 things that made this less certain.", ai.String("One thing.")),
	"bf_low_pct":          ai.Number("Lower end in percent, in whole or half points, or 0 when rejected."),
	"bf_high_pct":         ai.Number("Upper end in percent, in whole or half points, or 0 when rejected."),
	"confidence":          ai.Enum("Moderate at most.", "moderate", "low"),
}, "quality_status", "rejection_reasons", "retake_tips", "lighting_bias", "visual_cues", "uncertainty_factors",
	"bf_low_pct", "bf_high_pct", "confidence")
