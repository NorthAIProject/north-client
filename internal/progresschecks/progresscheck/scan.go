package progresscheck

import (
	"math"
	"slices"
	"time"

	"github.com/google/uuid"

	apperr "github.com/NorthAIProject/north-client/internal/shared/errors"
)

// ScanMethods is every kind of scan a person can enter.
var ScanMethods = []string{"dexa", "bod_pod", "hydrostatic", "mri", "other"}

// A scan may report less than an estimate is allowed to, so its bounds are
// wider than bodycomp's. The same as the table's CHECK.
const (
	minScanPct = 1
	maxScanPct = 75
)

// Scan is body fat as a real scan reported it.
type Scan struct {
	ID         uuid.UUID
	ScannedOn  time.Time
	Method     string
	BodyFatPct float64
	CreatedAt  time.Time
}

// ValidateScan checks a scan as submitted. today is the person's local date.
func ValidateScan(s Scan, today time.Time) (Scan, error) {
	var errs apperr.FieldErrors
	if s.ScannedOn.IsZero() {
		s.ScannedOn = today
	}
	if s.ScannedOn.After(today) {
		errs = errs.Add("scanned_on", "That date is in the future.")
	}
	if !slices.Contains(ScanMethods, s.Method) {
		errs = errs.Add("method", "Choose one of the listed scans.")
	}
	if math.IsNaN(s.BodyFatPct) || s.BodyFatPct < minScanPct || s.BodyFatPct > maxScanPct {
		errs = errs.Add("body_fat_pct", "Body fat should be between 1 and 75 percent.")
	}
	s.BodyFatPct = math.Round(s.BodyFatPct*10) / 10
	return s, errs.OrNil()
}
