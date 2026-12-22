package workouts

import (
	"context"
	"strings"
	"time"

	apperr "github.com/NorthAIProject/north-client/internal/shared/errors"
	"github.com/NorthAIProject/north-client/internal/users"
	"github.com/NorthAIProject/north-client/internal/workouts/plan"
)

// importProvider fills workout_plans.provider for an imported plan. The column
// records which generation a plan came from; for an import there was none.
const importProvider = "import"

// ImportPlan stores a plan the person read in from a file and confirmed.
//
// It is stored exactly like a generated one — same JSONB shape, same
// versioning, same edit routes — so nothing downstream needs to know where it
// came from. The differences are the provenance columns and the placeholder
// intake row (see CreateImportedIntake).
func (s *Service) ImportPlan(ctx context.Context, user users.User, p Plan) (StoredPlan, error) {
	p.Name = strings.TrimSpace(p.Name)
	for i := range p.Days {
		// Stored in the generator's spelling, which NextSession and the phone
		// both compare against.
		if wd, ok := parseImportedWeekday(p.Days[i].Weekday); ok {
			p.Days[i].Weekday = wd
		}
	}

	if problems := plan.ValidateImported(p); len(problems) > 0 {
		return StoredPlan{}, apperr.Wrap(apperr.ErrValidation, "%s", strings.Join(problems, "; "))
	}

	// First what the reader matched, blanking any slug the catalog doesn't
	// have; then the rest by name.
	if namesCatalog(p) {
		s.applyCatalog(ctx, &p)
	}
	s.matchCatalog(ctx, &p)
	s.applyCatalog(ctx, &p)

	intake, err := s.repo.CreateImportedIntake(ctx, user.ID, len(p.Days))
	if err != nil {
		return StoredPlan{}, err
	}

	stored, err := s.repo.CreatePlan(ctx, StoredPlan{
		UserID:   user.ID,
		IntakeID: intake.ID,
		Plan:     p,
		Provider: importProvider,
		Source:   SourceImported,
	})
	if err != nil {
		return StoredPlan{}, err
	}

	// Followed from now on, as a generated plan is: importing a plan is
	// asking to train from it.
	if err := s.repo.SetActivePlan(ctx, user.ID, stored.IntakeID); err != nil {
		return StoredPlan{}, err
	}
	if err := s.followInThisWeek(ctx, user, stored, time.Now()); err != nil {
		return StoredPlan{}, err
	}
	return stored, nil
}

// namesCatalog reports whether any exercise of p already carries a slug.
func namesCatalog(p Plan) bool {
	for _, day := range p.Days {
		for _, ex := range day.Exercises {
			if ex.CatalogSlug != "" {
				return true
			}
		}
	}
	return false
}

func parseImportedWeekday(label string) (string, bool) {
	label = strings.TrimSpace(label)
	for _, d := range []string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"} {
		if strings.EqualFold(d, label) {
			return d, true
		}
	}
	return "", false
}
