package progresschecks

import (
	"context"

	"github.com/google/uuid"

	"github.com/NorthAIProject/north-client/internal/progresschecks/progresscheck"
	"github.com/NorthAIProject/north-client/internal/users"
)

type Scan = progresscheck.Scan

// Scans is every scan the person entered, newest first.
func (s *Service) Scans(ctx context.Context, user users.User) ([]Scan, error) {
	return s.repo.Scans(ctx, user.ID)
}

// AddScan keeps a scan as its own dated point. It changes no estimate.
func (s *Service) AddScan(ctx context.Context, user users.User, in Scan) (Scan, error) {
	clean, err := progresscheck.ValidateScan(in, s.today(user))
	if err != nil {
		return Scan{}, err
	}
	return s.repo.CreateScan(ctx, user.ID, clean)
}

func (s *Service) DeleteScan(ctx context.Context, user users.User, id uuid.UUID) error {
	return s.repo.DeleteScan(ctx, id, user.ID)
}

// DeletePhotos removes every photo this person kept with a progress check, and
// what models wrote about them. Measurements, ranges and dates stay.
//
// The words go first: should storage fail halfway, what is left is photos the
// person can see and delete again, not a description of photos they believe
// are gone.
func (s *Service) DeletePhotos(ctx context.Context, user users.User) error {
	if err := s.repo.ClearPhotoText(ctx, user.ID); err != nil {
		return err
	}
	return s.photos.DeleteProgressPhotos(ctx, user.ID)
}
