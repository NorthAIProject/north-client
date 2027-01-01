package progresschecks

import (
	"context"
	"fmt"
	"time"

	"github.com/NorthAIProject/north-client/internal/coach"
	"github.com/NorthAIProject/north-client/internal/progresschecks/bodycomp"
	"github.com/NorthAIProject/north-client/internal/progresschecks/progresscheck"
)

// summaryChecks is how far back the coach's trend line reaches.
const summaryChecks = 6

// ContextSource gives the coach one line: the latest progress check and how
// each measurement moved since the oldest of the last few. Under
// FitnessSummary, beside weight and training: it is the body's trend.
type ContextSource struct {
	svc *Service
}

func NewContextSource(svc *Service) *ContextSource { return &ContextSource{svc: svc} }

func (s *ContextSource) Name() string { return "progress-checks" }

func (s *ContextSource) Collect(ctx context.Context, req coach.ContextRequest, into *coach.Context) error {
	checks, err := s.svc.List(ctx, req.User, summaryChecks)
	if err != nil {
		return err
	}
	// Silent for someone who never checked: most people, most of the time.
	if line := progresscheck.Summary(checks); line != "" {
		into.FitnessSummary = append(into.FitnessSummary, line)
	}
	if len(checks) > 0 {
		facts, factsErr := s.svc.Facts(ctx, req.User)
		if factsErr != nil {
			return factsErr
		}
		if line := bodyFatLine(Compose(checks[0], facts), checks[0].MeasuredOn); line != "" {
			into.FitnessSummary = append(into.FitnessSummary, line)
		}
	}
	cmp, _, ok, err := s.svc.SavedComparison(ctx, req.User)
	if err != nil {
		return err
	}
	if ok {
		into.FitnessSummary = append(into.FitnessSummary, cmp.CoachLine())
	}
	return nil
}

// bodyFatLine is the latest body fat range as the coach reads it: what it
// rests on, and that it is an estimate.
func bodyFatLine(c Composition, on time.Time) string {
	if c.Fat == nil {
		return ""
	}
	evidence := map[bodycomp.Source]string{
		bodycomp.SourceTape:   "from tape measurements only",
		bodycomp.SourcePhoto:  "a model's reading of photos only",
		bodycomp.SourceHybrid: "from tape measurements and a model's reading of photos, which agree",
	}[c.Fat.Source]
	if c.Fat.Agreement == bodycomp.Differs {
		evidence = "from tape measurements and a model's reading of photos, which disagree, so it is wide and uncertain"
	}
	return fmt.Sprintf("Estimated body fat on %s: %.0f to %.0f%%, %s. A rough range, not a measurement.",
		on.Format("2 Jan 2006"), c.Fat.Low, c.Fat.High, evidence)
}

var _ coach.ContextSource = (*ContextSource)(nil)
