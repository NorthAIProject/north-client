//go:build live

package mealscan

import (
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/NorthAIProject/north-client/internal/ai/eval"
	"github.com/NorthAIProject/north-client/internal/photoassist"
	apperr "github.com/NorthAIProject/north-client/internal/shared/errors"
	"github.com/NorthAIProject/north-client/internal/users"
)

// maxMedianError is how far off the middle plate may be. People guessing their
// own portions do no better, and the screen calls it an estimate.
const maxMedianError = 0.25

// minAnswered is the share of photos that must have been read before a pass
// means anything. A run the provider rate-limited away has measured nothing.
const minAnswered = 0.9

// plateCase is one photo in the set. Calories is what the plate held by weight;
// zero means there is no food in the photo and nothing may be offered.
type plateCase struct {
	File     string  `json:"file"`
	Calories float64 `json:"calories"`
}

// TestAccuracyLive measures the scan against plates of known weight, through
// the production path and whichever model EVAL_PROVIDER names. Release is
// decided on EVAL_PROVIDER=anthropic, which defaults to the production model.
//
// The photos are not in the repository. MEAL_SCAN_PHOTOS is a folder holding
// them and a plates.json: [{"file": "bowl.jpg", "calories": 640}, ...]
//
// Costs money: one call a photo. Run with `task test:live`.
func TestAccuracyLive(t *testing.T) {
	dir := os.Getenv("MEAL_SCAN_PHOTOS")
	if dir == "" {
		t.Skip("MEAL_SCAN_PHOTOS not set; skipping the accuracy run")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "plates.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []plateCase
	if err = json.Unmarshal(raw, &cases); err != nil {
		t.Fatalf("plates.json: %v", err)
	}

	svc := NewService(photoassist.New(nil, eval.Provider(t)))
	var off, signed []float64
	plates, answered := 0, 0
	for _, c := range cases {
		if c.Calories > 0 {
			plates++
		}
		photo, err := os.Open(filepath.Join(dir, c.File))
		if err != nil {
			t.Fatal(err)
		}
		scan, err := svc.Read(eval.Context(t), users.User{Locale: users.LocaleDefault}, photo)
		_ = photo.Close()
		if errors.Is(err, apperr.ErrUnavailable) {
			t.Logf("%s: not read: %v", c.File, err)
			continue
		}
		if err != nil {
			t.Fatalf("%s: %v", c.File, err)
		}
		answered++

		switch {
		case c.Calories <= 0:
			if scan.Estimate != nil {
				t.Errorf("%s has no food in it, and was offered as %q", c.File, scan.Estimate.Name)
			}
		case scan.Estimate == nil:
			// A plate not recognised is a miss, not a case to leave out.
			t.Logf("%s: read as %s, want a meal", c.File, scan.Kind)
			off = append(off, 1)
			signed = append(signed, -1)
		default:
			got := scan.Estimate.Total().Calories
			diff := (got - c.Calories) / c.Calories
			t.Logf("%s: %q %.0f kcal, weighed %.0f (%+.0f%%, %s)",
				c.File, scan.Estimate.Name, got, c.Calories, diff*100, scan.Estimate.Confidence)
			off = append(off, math.Abs(diff))
			signed = append(signed, diff)
		}
	}

	if float64(answered) < minAnswered*float64(len(cases)) || len(off) == 0 {
		t.Fatalf("only %d of %d photos were read; this run measured nothing", answered, len(cases))
	}
	t.Logf("%d of %d plates: median error %.0f%%, median lean %+.0f%%", len(off), plates, median(off)*100, median(signed)*100)
	if m := median(off); m > maxMedianError {
		t.Errorf("median calorie error %.0f%%, want at most %.0f%%", m*100, maxMedianError*100)
	}
}

func median(v []float64) float64 {
	s := slices.Sorted(slices.Values(v))
	if n := len(s); n%2 == 0 {
		return (s[n/2-1] + s[n/2]) / 2
	}
	return s[len(s)/2]
}
