package progresschecks

import (
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/labstack/echo/v5"

	"github.com/NorthAIProject/north-client/internal/auth"
	"github.com/NorthAIProject/north-client/internal/shared/echox"
	apperr "github.com/NorthAIProject/north-client/internal/shared/errors"
	"github.com/NorthAIProject/north-client/internal/shared/httpx"
)

// ScanRequest is a scan as entered. scannedOn defaults to today.
type ScanRequest struct {
	ScannedOn  string  `json:"scannedOn,omitempty"`
	Method     string  `json:"method"`
	BodyFatPct float64 `json:"bodyFatPct"`
}

type ScanView struct {
	ID        uuid.UUID `json:"id"`
	ScannedOn string    `json:"scannedOn"`
	// Method is dexa, bod_pod, hydrostatic, mri or other, as an open string.
	Method     string  `json:"method"`
	BodyFatPct float64 `json:"bodyFatPct"`
}

type ScansView struct {
	Scans []ScanView `json:"scans"`
}

func (a *API) scans(c *echo.Context) error { return a.respondScans(c, http.StatusOK) }

func (a *API) addScan(c *echo.Context) error {
	ctx := c.Request().Context()
	var req ScanRequest
	if err := echox.BindJSON(c, &req, httpx.ReadOptions{MaxBytes: 1 << 10}, "The scan could not be read."); err != nil {
		return err
	}
	in := Scan{Method: req.Method, BodyFatPct: req.BodyFatPct}
	if req.ScannedOn != "" {
		on, err := time.Parse(time.DateOnly, req.ScannedOn)
		if err != nil {
			return httpx.Fail(apperr.FieldErrors{}.Add("scanned_on", "The date is YYYY-MM-DD."), "The scan could not be read.")
		}
		in.ScannedOn = on
	}
	if _, err := a.svc.AddScan(ctx, auth.MustUser(ctx), in); err != nil {
		return httpx.Fail(err, "The scan could not be saved.")
	}
	return a.respondScans(c, http.StatusCreated)
}

func (a *API) deleteScan(c *echo.Context) error {
	ctx := c.Request().Context()
	id, err := uuid.Parse(c.Param("scanID"))
	if err != nil {
		return httpx.Fail(apperr.ErrNotFound, "No such scan.")
	}
	if err := a.svc.DeleteScan(ctx, auth.MustUser(ctx), id); err != nil {
		return httpx.Fail(err, "The scan could not be deleted.")
	}
	return a.respondScans(c, http.StatusOK)
}

func (a *API) respondScans(c *echo.Context, status int) error {
	ctx := c.Request().Context()
	scans, err := a.svc.Scans(ctx, auth.MustUser(ctx))
	if err != nil {
		return httpx.Fail(err, "Your scans could not be loaded.")
	}
	return c.JSON(status, ProjectScans(scans))
}

// ProjectScans is the scans payload.
func ProjectScans(scans []Scan) ScansView {
	out := ScansView{Scans: make([]ScanView, len(scans))}
	for i, s := range scans {
		out.Scans[i] = ScanView{ID: s.ID, ScannedOn: s.ScannedOn.Format(time.DateOnly), Method: s.Method, BodyFatPct: s.BodyFatPct}
	}
	return out
}

// deletePhotos removes every kept photo and answers with the checks as they
// are now.
func (a *API) deletePhotos(c *echo.Context) error {
	ctx := c.Request().Context()
	if err := a.svc.DeletePhotos(ctx, auth.MustUser(ctx)); err != nil {
		return httpx.Fail(err, "Some photos could not be deleted. Try again.")
	}
	return a.respondList(c, http.StatusOK, DefaultLimit)
}
