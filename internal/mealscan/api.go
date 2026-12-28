package mealscan

import (
	"errors"
	"net/http"

	"github.com/labstack/echo/v5"

	"github.com/NorthAIProject/north-client/internal/auth"
	"github.com/NorthAIProject/north-client/internal/mealscan/estimate"
	"github.com/NorthAIProject/north-client/internal/photoassist"
	"github.com/NorthAIProject/north-client/internal/quota"
	"github.com/NorthAIProject/north-client/internal/shared/httpx"
	"github.com/NorthAIProject/north-client/internal/shared/i18n"
)

// API is the nutrition page's photo scan.
type API struct {
	svc    *Service
	quotas *quota.Service
}

func NewAPI(svc *Service, quotas *quota.Service) *API { return &API{svc: svc, quotas: quotas} }

// RegisterUploads registers the scan in the upload group, whose body cap fits
// a photo.
func (a *API) RegisterUploads(g *echo.Group) {
	g.POST("/nutrition/scans", a.scan, a.quotas.GuardAPI(quota.MealScan))
}

// maxScanUpload fits one photo plus the framing.
const maxScanUpload = photoassist.MaxPhotoBytes + 1<<20

// ScanView is what the photo showed. Nothing is saved: the client shows the
// estimate, lets the person correct it, and adds it with
// POST /nutrition/log/estimates.
type ScanView struct {
	// Kind is meal, packaged, menu or not_food, as an open string.
	Kind string `json:"kind"`
	// Estimate is absent when there was nothing to log in the photo.
	Estimate      *estimate.View `json:"estimate,omitempty"`
	ProviderLabel string         `json:"providerLabel"`
	OwnProvider   bool           `json:"ownProvider"`
}

func (a *API) scan(c *echo.Context) error {
	r := c.Request()
	ctx := r.Context()

	r.Body = http.MaxBytesReader(c.Response(), r.Body, maxScanUpload)
	if err := r.ParseMultipartForm(4 << 20); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return httpx.Fail(photoError(ctx, "nutrition.api.scan.size"), i18n.T(ctx, "nutrition.api.scan.size"))
		}
		return httpx.Fail(photoError(ctx, "nutrition.api.scan.read"), i18n.T(ctx, "nutrition.api.scan.read"))
	}
	defer func() { _ = r.MultipartForm.RemoveAll() }()

	file, _, err := r.FormFile("photo")
	if err != nil {
		return httpx.Fail(photoError(ctx, "nutrition.api.scan.photo"), i18n.T(ctx, "nutrition.api.scan.photo"))
	}
	defer func() { _ = file.Close() }()

	scan, err := a.svc.Read(ctx, auth.MustUser(ctx), file)
	if err != nil {
		key := "nutrition.api.scan.failed"
		if errors.Is(err, photoassist.ErrUnavailable) {
			key = "nutrition.api.scan.off"
		}
		return httpx.Fail(err, i18n.T(ctx, key))
	}
	return c.JSON(http.StatusOK, project(scan))
}

func project(scan Scan) ScanView {
	out := ScanView{Kind: string(scan.Kind), ProviderLabel: scan.Destination.Label, OwnProvider: scan.Destination.Own}
	if scan.Estimate != nil {
		view := scan.Estimate.Project()
		out.Estimate = &view
	}
	return out
}
