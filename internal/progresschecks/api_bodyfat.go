package progresschecks

import (
	"errors"
	"net/http"

	"github.com/google/uuid"
	"github.com/labstack/echo/v5"

	"github.com/NorthAIProject/north-client/internal/auth"
	"github.com/NorthAIProject/north-client/internal/photoassist"
	"github.com/NorthAIProject/north-client/internal/progresschecks/bodycomp"
	"github.com/NorthAIProject/north-client/internal/progresschecks/progresscheck"
	apperr "github.com/NorthAIProject/north-client/internal/shared/errors"
	"github.com/NorthAIProject/north-client/internal/shared/httpx"
)

// maxBodyFatUpload fits three photos a provider can read plus the framing.
const maxBodyFatUpload = 3*photoassist.MaxPhotoBytes + 1<<20

// BodyFatRequest is the "setup" part of a body fat upload. Tape measurements
// do not belong in it, and sending one is refused.
type BodyFatRequest struct {
	HeightCm        *float64 `json:"heightCm,omitempty"`
	WeightKg        *float64 `json:"weightKg,omitempty"`
	EquationProfile string   `json:"equationProfile,omitempty"`
	PoseState       string   `json:"poseState,omitempty"`
}

// PhotoEstimateView is a validated body fat reading.
type PhotoEstimateView struct {
	ID   uuid.UUID `json:"id"`
	Low  float64   `json:"low"`
	High float64   `json:"high"`
	// Quality is usable or limited, as an open string.
	Quality string `json:"quality"`
	// Lighting is neutral, harsh_downlight, backlit, dim or unknown, as an
	// open string.
	Lighting           string   `json:"lighting"`
	PhotoCount         int      `json:"photoCount"`
	VisualCues         []string `json:"visualCues"`
	UncertaintyFactors []string `json:"uncertaintyFactors"`
	ProviderLabel      string   `json:"providerLabel"`
	// Model is what read the photos, absent when the provider did not say. A
	// trend marks where it changes.
	Model string `json:"model,omitempty"`
}

// BodyFatResult is the answer to a set of photos. Estimate is present unless
// Status is rejected, and nothing is saved when it is.
type BodyFatResult struct {
	// Status is usable, limited or rejected, as an open string.
	Status   string             `json:"status"`
	Estimate *PhotoEstimateView `json:"estimate,omitempty"`
	// RejectionReasons are open strings.
	RejectionReasons []string `json:"rejectionReasons"`
	RetakeTips       []string `json:"retakeTips"`
	ProviderLabel    string   `json:"providerLabel"`
	OwnProvider      bool     `json:"ownProvider"`
}

// bodyFat reads a body fat range off the photos in a multipart body.
func (a *API) bodyFat(c *echo.Context) error {
	r := c.Request()
	user := auth.MustUser(r.Context())
	r.Body = http.MaxBytesReader(c.Response(), r.Body, maxBodyFatUpload)
	// Held in memory whole: the person was told these photos are not kept, so
	// none is spooled to a temporary file.
	if err := r.ParseMultipartForm(maxBodyFatUpload); err != nil {
		return httpx.Fail(apperr.FieldErrors{}.Add("front", "The photos could not be read."), "The photos could not be read.")
	}
	defer func() { _ = r.MultipartForm.RemoveAll() }()

	var req BodyFatRequest
	if err := formJSON(r, "setup", &req); err != nil {
		return httpx.Fail(err, "The details could not be read.")
	}
	uploads, closeAll, err := formPhotos(r)
	defer closeAll()
	if err != nil {
		return httpx.Fail(err, "The photos could not be read.")
	}
	reading, err := a.svc.ReadBodyFat(r.Context(), user, BodyFatSetup{
		HeightCm: req.HeightCm, WeightKg: req.WeightKg,
		Profile: bodycomp.Profile(req.EquationProfile), Pose: progresscheck.PoseState(req.PoseState),
	}, uploads)
	if err != nil {
		return httpx.Fail(err, bodyFatFailure(err))
	}
	return c.JSON(http.StatusOK, ProjectBodyFat(reading))
}

// bodyFatFailure is the sentence for a reading that could not be made. Field
// errors add their own beside it.
func bodyFatFailure(err error) string {
	if errors.Is(err, ErrAssistUnavailable) {
		return "Photo estimates aren't available. You can still use tape measurements."
	}
	if errors.Is(err, apperr.ErrValidation) {
		return "Some details need fixing before the photos can be read."
	}
	return "The photos couldn't be read right now. Try again, or use tape measurements only."
}

// ProjectBodyFat is a reading's payload.
func ProjectBodyFat(r BodyFatReading) BodyFatResult {
	out := BodyFatResult{
		Status:           string(progresscheck.Rejected),
		RejectionReasons: []string{}, RetakeTips: []string{},
		ProviderLabel: r.By.Label, OwnProvider: r.By.Own,
	}
	if r.Rejection != nil {
		out.RejectionReasons, out.RetakeTips = r.Rejection.Reasons, r.Rejection.Tips
	}
	if r.Estimate != nil {
		view := ProjectPhotoEstimate(*r.Estimate)
		out.Status, out.Estimate = view.Quality, &view
	}
	return out
}

// ProjectPhotoEstimate is a body fat reading's payload.
func ProjectPhotoEstimate(e PhotoEstimate) PhotoEstimateView {
	return PhotoEstimateView{
		ID: e.ID, Low: roundTo(e.Low, 1), High: roundTo(e.High, 1),
		Quality: string(e.Quality), Lighting: e.Lighting, PhotoCount: len(e.Poses),
		VisualCues: e.VisualCues, UncertaintyFactors: e.UncertaintyFactors,
		ProviderLabel: e.Provider, Model: e.Model,
	}
}
