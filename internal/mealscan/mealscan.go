// Package mealscan reads a plate of food off a photo on the nutrition page.
//
// Nothing is stored. The person sees the estimate, corrects it, and adds it to
// the day through the food log (meals.LogEstimate). A photo sent to the coach
// takes the other path: the coach sees it itself and proposes the same
// estimate with its log_meal_estimate tool.
package mealscan

import (
	"context"
	"io"
	"net/http"

	"github.com/NorthAIProject/north-client/internal/ai"
	"github.com/NorthAIProject/north-client/internal/ai/prompts"
	"github.com/NorthAIProject/north-client/internal/mealscan/estimate"
	"github.com/NorthAIProject/north-client/internal/photoassist"
	"github.com/NorthAIProject/north-client/internal/shared/aiattr"
	apperr "github.com/NorthAIProject/north-client/internal/shared/errors"
	"github.com/NorthAIProject/north-client/internal/shared/i18n"
	"github.com/NorthAIProject/north-client/internal/spend"
	"github.com/NorthAIProject/north-client/internal/users"
)

// Kind is what a photo turned out to show.
type Kind string

const (
	KindMeal     Kind = "meal"
	KindPackaged Kind = "packaged"
	KindMenu     Kind = "menu"
	KindNotFood  Kind = "not_food"
)

// maxReplyTokens leaves room for the model to think about portions before it
// writes a full plate of items.
const maxReplyTokens = 3000

// Scan is one photo read.
type Scan struct {
	Kind Kind

	// Estimate is set only when the photo shows something to log.
	Estimate *estimate.Estimate

	Destination photoassist.Destination
}

// Service reads photos of food.
type Service struct {
	assist *photoassist.Assist
}

func NewService(assist *photoassist.Assist) *Service { return &Service{assist: assist} }

// Read estimates the plate in one photo.
func (s *Service) Read(ctx context.Context, user users.User, photo io.Reader) (Scan, error) {
	dest, err := s.assist.Destination(ctx, user.ID)
	if err != nil {
		return Scan{}, err
	}
	image, err := readPhoto(ctx, photo)
	if err != nil {
		return Scan{}, err
	}

	var reply struct {
		Kind Kind `json:"kind"`
		estimate.Estimate
	}
	ctx = aiattr.WithUser(ctx, user.ID, spend.SurfaceMealScan)
	parts := []ai.Part{image, ai.TextPart("Estimate this. Write the names and notes in " + photoassist.Language(user) + ".")}
	if err = dest.ReadJSON(ctx, prompts.MealScan, parts, schema(), maxReplyTokens, &reply); err != nil {
		return Scan{}, err
	}

	scan := Scan{Kind: reply.Kind, Destination: dest}
	switch reply.Kind {
	case KindMeal, KindPackaged:
		plate := reply.Clean()
		if !plate.Loggable() {
			// Called food, with none in it.
			scan.Kind = KindNotFood
			break
		}
		scan.Estimate = &plate
	case KindMenu:
	default:
		scan.Kind = KindNotFood
	}
	return scan, nil
}

func schema() *ai.Schema {
	properties := estimate.Properties()
	properties["kind"] = ai.Enum("what the photo shows",
		string(KindMeal), string(KindPackaged), string(KindMenu), string(KindNotFood))
	return ai.Object("A photo of food, read for a food log.", properties, append([]string{"kind"}, estimate.Required...)...)
}

func readPhoto(ctx context.Context, photo io.Reader) (ai.Part, error) {
	data, err := io.ReadAll(io.LimitReader(photo, photoassist.MaxPhotoBytes+1))
	if err != nil {
		return ai.Part{}, photoError(ctx, "nutrition.api.scan.read")
	}
	if len(data) > photoassist.MaxPhotoBytes {
		return ai.Part{}, photoError(ctx, "nutrition.api.scan.size")
	}
	mime := http.DetectContentType(data)
	if !photoassist.Readable[mime] {
		return ai.Part{}, photoError(ctx, "nutrition.api.scan.type")
	}
	return ai.Part{InlineData: data, MIMEType: mime}, nil
}

func photoError(ctx context.Context, key string) error {
	return apperr.FieldErrors{}.Add("photo", i18n.T(ctx, key))
}
