package export_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/NorthAIProject/north-client/internal/conversations"
	"github.com/NorthAIProject/north-client/internal/documents"
	"github.com/NorthAIProject/north-client/internal/export"
	"github.com/NorthAIProject/north-client/internal/memories"
	"github.com/NorthAIProject/north-client/internal/progresschecks/bodycomp"
	"github.com/NorthAIProject/north-client/internal/progresschecks/progresscheck"
	"github.com/NorthAIProject/north-client/internal/shared/database/testdb"
	"github.com/NorthAIProject/north-client/internal/users"
)

// progressFake is one check with a body fat range, and one scan.
type progressFake struct{ check progresscheck.Check }

func (f progressFake) History(context.Context, users.User) ([]progresscheck.Check, error) {
	return []progresscheck.Check{f.check}, nil
}

func (progressFake) PhotoBytes(context.Context, users.User, uuid.UUID) (string, []byte, error) {
	return "", nil, nil
}

func (progressFake) SavedComparison(context.Context, users.User) (cmp progresscheck.Comparison, stale, ok bool, err error) {
	return cmp, false, false, nil
}

func (f progressFake) BodyFat(context.Context, users.User, []progresscheck.Check) (map[uuid.UUID]bodycomp.Fat, error) {
	return map[uuid.UUID]bodycomp.Fat{f.check.ID: {
		Range: bodycomp.Range{Low: 18, High: 22}, Source: bodycomp.SourceHybrid, Confidence: bodycomp.ModerateHigh,
	}}, nil
}

func (progressFake) Scans(context.Context, users.User) ([]progresscheck.Scan, error) {
	return []progresscheck.Scan{{ScannedOn: time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC), Method: "dexa", BodyFatPct: 19.8}}, nil
}

func TestExportCarriesBodyFatAndScans(t *testing.T) {
	pool := testdb.New(t)
	user := seedUser(t, pool, "export-progress@north.test")
	neck, height := 39.5, 182.0
	files := unzip(t, export.NewExporter(export.Options{
		Documents:     documents.NewService(documents.NewRepository(pool), nil, nil),
		Memories:      memories.NewService(memories.NewRepository(pool)),
		Conversations: conversations.NewService(conversations.NewRepository(pool)),
		Progress: progressFake{check: progresscheck.Check{
			ID: uuid.New(), MeasuredOn: time.Date(2026, 10, 15, 0, 0, 0, 0, time.UTC),
			Measurements: progresscheck.Measurements{NeckCm: &neck},
			Setup:        progresscheck.Setup{HeightCm: &height, Profile: bodycomp.Male, Pose: progresscheck.Relaxed},
			PhotoEstimate: &progresscheck.PhotoEstimate{
				Range: bodycomp.Range{Low: 18, High: 21}, Quality: progresscheck.Usable, Provider: "Anthropic (Claude)",
				Poses:      []progresscheck.Pose{progresscheck.Front, progresscheck.Side},
				VisualCues: []string{"Waist outline visible."}, UncertaintyFactors: []string{"No back photo."},
			},
		}},
	}), user)
	got := files["progress-checks.md"]
	for _, want := range []string{
		"2026-09-01: 19.8% body fat (dexa)", "- Neck: 39.5 cm", "- Height: 182.0 cm", "- Tape equation: male", "- Pose: relaxed",
		"- Estimated body fat: 18 to 22% (from tape and photos, confidence moderate high)",
		"- Read from 2 photos by Anthropic (Claude): 18.0 to 21.0%, quality usable",
		"Seen: Waist outline visible.", "Less certain because: No back photo.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the export lacks %q:\n%s", want, got)
		}
	}
}
