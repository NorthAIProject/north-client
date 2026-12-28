package progresschecks

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/NorthAIProject/north-client/internal/ai"
	"github.com/NorthAIProject/north-client/internal/ai/prompts"
	"github.com/NorthAIProject/north-client/internal/photoassist"
	"github.com/NorthAIProject/north-client/internal/progresschecks/progresscheck"
	"github.com/NorthAIProject/north-client/internal/shared/aiattr"
	apperr "github.com/NorthAIProject/north-client/internal/shared/errors"
	"github.com/NorthAIProject/north-client/internal/spend"
	"github.com/NorthAIProject/north-client/internal/users"
)

type Estimate = progresscheck.Estimate

// Assist decides where progress-check photos may go for an estimate: the
// person's own connected provider or Rumosol's Anthropic client, never the
// free chain. See package photoassist.
type (
	Assist      = photoassist.Assist
	Destination = photoassist.Destination
)

// NewAssist takes either source as nil when it is not configured.
func NewAssist(own photoassist.OwnProviders, app ai.Client) *Assist {
	return photoassist.New(own, app)
}

// ErrAssistUnavailable means no provider may read these photos, and the page
// offers the manual form only.
var ErrAssistUnavailable = photoassist.ErrUnavailable

// WithAssist lets the service estimate measurements from photos.
func (s *Service) WithAssist(a *Assist) *Service {
	s.assist = a
	return s
}

// AssistDestination is where this person's photos would go, so the page can
// name it before they press the button.
func (s *Service) AssistDestination(ctx context.Context, user users.User) (Destination, error) {
	return s.assist.Destination(ctx, user.ID)
}

// Estimate reads waist, hips and chest off today's photos. Nothing is stored:
// the person sees the numbers in the form and saves what they accept.
//
// The newest earlier check with a tape-measured waist and photos goes along as
// a scale reference, and height when it is known.
func (s *Service) Estimate(ctx context.Context, user users.User, uploads []PhotoUpload) (Estimate, Destination, error) {
	dest, err := s.assist.Destination(ctx, user.ID)
	if err != nil {
		return Estimate{}, Destination{}, err
	}
	today, err := readEstimatePhotos(uploads)
	if err != nil {
		return Estimate{}, dest, err
	}

	parts := []ai.Part{ai.TextPart("Today's photos.")}
	parts = append(parts, today...)
	reference, err := s.estimateReference(ctx, user)
	if err != nil {
		return Estimate{}, dest, err
	}
	parts = append(parts, reference...)
	parts = append(parts, ai.TextPart("Estimate today's waist, hips and chest. Write the notes in "+photoassist.Language(user)+"."))

	var reply estimateReply
	ctx = aiattr.WithUser(ctx, user.ID, spend.SurfaceProgressEstimate)
	if err := dest.ReadJSON(ctx, prompts.ProgressEstimate, parts, estimateSchema, 400, &reply); err != nil {
		return Estimate{}, dest, err
	}
	return reply.estimate().Clean(), dest, nil
}

// readEstimatePhotos checks each photo is one a provider can read. Front or
// side is needed: a back photo alone shows no waist from the front and no
// depth from the side.
func readEstimatePhotos(uploads []PhotoUpload) ([]ai.Part, error) {
	if err := distinctPoses(uploads); err != nil {
		return nil, err
	}
	var parts []ai.Part
	usable := false
	for _, u := range uploads {
		data, err := io.ReadAll(io.LimitReader(u.Body, photoassist.MaxPhotoBytes+1))
		if err != nil {
			return nil, apperr.FieldErrors{}.Add(string(u.Pose), "That photo could not be read.")
		}
		if len(data) > photoassist.MaxPhotoBytes {
			return nil, apperr.FieldErrors{}.Add(string(u.Pose), "That photo is too large to estimate from. Try a smaller one.")
		}
		mime := http.DetectContentType(data)
		if !photoassist.Readable[mime] {
			return nil, apperr.FieldErrors{}.Add(string(u.Pose), "Estimates need a JPEG, PNG or WebP photo.")
		}
		if u.Pose != progresscheck.Back {
			usable = true
		}
		parts = append(parts,
			ai.TextPart("Today, "+string(u.Pose)+":"),
			ai.Part{InlineData: data, MIMEType: mime},
		)
	}
	if !usable {
		return nil, apperr.FieldErrors{}.Add(string(progresscheck.Front), "Add a front or side photo to estimate from.")
	}
	return parts, nil
}

// estimateReference is the scale the model compares against: the newest
// earlier check whose waist was measured and that has a front or side photo,
// and the person's height. Either may be missing.
func (s *Service) estimateReference(ctx context.Context, user users.User) ([]ai.Part, error) {
	var parts []ai.Part

	checks, err := s.repo.List(ctx, user.ID, DefaultLimit)
	if err != nil {
		return nil, err
	}
	for _, c := range checks {
		if c.WaistCm == nil {
			continue
		}
		images, photoErr := s.storedPhotos(ctx, user, c, "Earlier")
		if photoErr != nil {
			return nil, photoErr
		}
		if len(images) == 0 {
			continue
		}
		parts = append(parts, ai.TextPart(fmt.Sprintf(
			"Earlier photos from %s, when the tape measured the waist at %.1f cm.",
			c.MeasuredOn.Format("2 January 2006"), *c.WaistCm)))
		parts = append(parts, images...)
		break
	}

	bio, err := s.weights.Current(ctx, user.ID)
	switch {
	case err == nil && bio.HeightCm > 0:
		parts = append(parts, ai.TextPart(fmt.Sprintf("Height: %.0f cm.", bio.HeightCm)))
	case err != nil && !apperr.Is(err, apperr.ErrNotFound):
		return nil, err
	}
	return parts, nil
}

// estimateSchema has every field required: OpenAI's strict mode refuses a
// schema with optional ones. Zero stands for "not visible".
var estimateSchema = ai.Object("Tape measurements read off progress-check photos.", map[string]*ai.Schema{
	"notes":      ai.String("One short neutral line on what limited the estimate, or \"Clear photos.\""),
	"confidence": ai.Enum("How well the photos show the measurement lines.", progresscheck.Confidences...),
	"waist_cm":   ai.Number("Waist circumference at the navel in cm, or 0 when the photos do not show it."),
	"hips_cm":    ai.Number("Hip circumference at the widest point in cm, or 0 when the photos do not show it."),
	"chest_cm":   ai.Number("Chest circumference at nipple height in cm, or 0 when the photos do not show it."),
}, "notes", "confidence", "waist_cm", "hips_cm", "chest_cm")

type estimateReply struct {
	Notes      string  `json:"notes"`
	Confidence string  `json:"confidence"`
	WaistCm    float64 `json:"waist_cm"`
	HipsCm     float64 `json:"hips_cm"`
	ChestCm    float64 `json:"chest_cm"`
}

func (r estimateReply) estimate() Estimate {
	return Estimate{
		WaistCm: &r.WaistCm, HipsCm: &r.HipsCm, ChestCm: &r.ChestCm,
		Confidence: r.Confidence, Notes: strings.TrimSpace(r.Notes),
	}
}

// storedPhotos are a saved check's front and side photos as model input, each
// labelled "<label>, <pose>:". A photo whose file is gone, or of a type no
// provider reads, is left out rather than failing the request.
func (s *Service) storedPhotos(ctx context.Context, user users.User, c Check, label string) ([]ai.Part, error) {
	var parts []ai.Part
	for _, pose := range []progresscheck.Pose{progresscheck.Front, progresscheck.Side} {
		photo, ok := c.Photo(pose)
		if !ok {
			continue
		}
		mime, data, err := s.photos.ReadBytes(ctx, user.ID, photo.MediaID)
		if apperr.Is(err, apperr.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, apperr.Wrap(err, "read progress photo")
		}
		if !photoassist.Readable[mime] {
			continue
		}
		parts = append(parts, ai.TextPart(label+", "+string(pose)+":"), ai.Part{InlineData: data, MIMEType: mime})
	}
	return parts, nil
}
