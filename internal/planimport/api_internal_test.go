package planimport

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/NorthAIProject/north-client/internal/shared/middleware"
)

// The reason is logged so a refusal can be traced. What the file holds is not:
// the message can quote the model on it, and people name files after themselves.
func TestARefusedImportLogsItsReasonAndNothingFromTheFile(t *testing.T) {
	t.Parallel()

	var logged bytes.Buffer
	ctx := middleware.WithLogger(context.Background(), slog.New(slog.NewJSONHandler(&logged, nil)))

	refusal := notAPlan(modelReply{IsPlan: "no", NotPlanReason: "a blood test for Ana"}, KindWorkoutPlan)
	logRefusal(ctx, uuid.New(), "workout", "ana-results.PDF", 42, refusal)

	line := logged.String()
	for _, want := range []string{`"reason":"not_a_plan"`, `"plan":"workout"`, `"extension":".pdf"`, `"bytes":42`} {
		if !strings.Contains(line, want) {
			t.Errorf("log = %s, want %s in it", line, want)
		}
	}
	if strings.Contains(line, "blood") || strings.Contains(line, "results") {
		t.Errorf("the log carries the file's name or contents: %s", line)
	}

	logged.Reset()
	logRefusal(ctx, uuid.New(), "workout", "plan.pdf", 42, errors.New("database down"))
	if logged.Len() > 0 {
		t.Errorf("a failure that is not a refusal was logged as one: %s", logged.String())
	}
}
