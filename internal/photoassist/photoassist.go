// Package photoassist sends a person's photos to a model to be read: progress
// checks, and plates of food.
//
// It answers one question before anything is sent, which is where the photos
// would go, so a page can name the provider first.
package photoassist

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/NorthAIProject/north-client/internal/ai"
	"github.com/NorthAIProject/north-client/internal/ai/prompts"
	"github.com/NorthAIProject/north-client/internal/ai/providers"
	"github.com/NorthAIProject/north-client/internal/aicreds"
	apperr "github.com/NorthAIProject/north-client/internal/shared/errors"
	"github.com/NorthAIProject/north-client/internal/users"
)

// OwnProviders is the person's own connected provider. aicreds.Service
// satisfies it.
type OwnProviders interface {
	Get(ctx context.Context, userID uuid.UUID) (aicreds.Credential, error)
	For(ctx context.Context, userID uuid.UUID) (ai.Client, error)
}

// Assist decides where photos may go.
//
// Two places only: the person's own connected provider, when its catalogue
// entry reads photos, or Khepri's own Anthropic client. Photos never go to the
// free fallback chain, so this deliberately holds no ai.Runner. Nor does it
// fail over between the two: the page names one provider before anything is
// sent, and a silent switch would make that line untrue.
type Assist struct {
	own OwnProviders
	app ai.Client
}

// New takes either source as nil when it is not configured.
func New(own OwnProviders, app ai.Client) *Assist {
	return &Assist{own: own, app: app}
}

// Destination is the one provider photos would be sent to.
type Destination struct {
	// Label is the provider as a person knows it, for the consent line.
	Label string

	// Own is the person's own key, billed to their account.
	Own bool

	client ai.Client
}

// ProviderName is the registry name of the provider, for an error or a log.
func (d Destination) ProviderName() string { return d.client.Name() }

// ErrUnavailable means no provider may read these photos.
var ErrUnavailable = fmt.Errorf("photo assist: no provider may read these photos: %w", apperr.ErrUnavailable)

// Destination picks the provider. A connected provider that cannot see photos
// is passed over for Khepri's own client, not failed on.
func (a *Assist) Destination(ctx context.Context, userID uuid.UUID) (Destination, error) {
	if a == nil {
		return Destination{}, ErrUnavailable
	}
	if a.own != nil {
		cred, err := a.own.Get(ctx, userID)
		switch {
		case err == nil:
			if entry, ok := providers.ByName(cred.Provider); ok && entry.SeesImages {
				client, forErr := a.own.For(ctx, userID)
				if forErr != nil {
					return Destination{}, apperr.Wrap(forErr, "open connected provider")
				}
				if client != nil {
					return Destination{Label: entry.Label, Own: true, client: client}, nil
				}
			}
		case !apperr.Is(err, apperr.ErrNotFound):
			return Destination{}, apperr.Wrap(err, "read connected provider")
		}
	}
	if a.app != nil {
		label := "Anthropic (Claude)"
		if entry, ok := providers.ByName("anthropic"); ok {
			label = entry.Label
		}
		return Destination{Label: label, client: a.app}, nil
	}
	return Destination{}, ErrUnavailable
}

// MaxPhotoBytes is smaller than media's 8 MB: vision APIs refuse an image much
// over 5 MB once encoded, and a phone photo the page has downsized is a few
// hundred kilobytes.
const MaxPhotoBytes = 3_500_000

// Readable is the image types every provider in the catalogue reads.
var Readable = map[string]bool{"image/jpeg": true, "image/png": true, "image/webp": true}

// readAttempts is one call and one retry on a reply that cannot be used.
const readAttempts = 2

// ReadJSON sends one schema-constrained request to the destination and decodes
// the reply into out, asking once more when the reply is not the JSON asked
// for. No temperature or prefill: Haiku 5.5 refuses both.
func (d Destination) ReadJSON(ctx context.Context, prompt string, parts []ai.Part, schema *ai.Schema, maxTokens int, out any) error {
	_, err := d.Read(ctx, prompt, parts, schema, maxTokens, func(reply []byte) error {
		if json.Unmarshal(reply, out) != nil {
			return ErrNotJSON
		}
		return nil
	})
	return err
}

// ErrNotJSON is what a Read's accept function returns for a reply that does
// not decode.
var ErrNotJSON = errors.New("that was not valid JSON matching the schema")

// Read is ReadJSON for a caller with more to check than the JSON. accept
// decodes a reply and returns what is wrong with it; its words go to the model
// for the one retry. Read returns the model that gave the accepted reply, or
// "" when the provider did not say.
func (d Destination) Read(ctx context.Context, prompt string, parts []ai.Part, schema *ai.Schema, maxTokens int, accept func(reply []byte) error) (string, error) {
	system, err := prompts.Raw(prompt)
	if err != nil {
		return "", apperr.Wrap(err, "load prompt %s", prompt)
	}
	var refused error
	messages := []ai.Message{{Role: ai.RoleUser, Parts: parts}}
	for attempt := 1; attempt <= readAttempts; attempt++ {
		resp, genErr := d.client.Generate(ctx, ai.Request{
			System:         system,
			Messages:       messages,
			ResponseSchema: schema,
			MaxTokens:      maxTokens,
		})
		if apperr.Is(genErr, apperr.ErrAIConsentRequired) {
			// Theirs to answer, unlike a provider that is down.
			return "", genErr
		}
		if genErr != nil {
			return "", fmt.Errorf("%s via %s: %v: %w", prompt, d.client.Name(), genErr, apperr.ErrUnavailable)
		}
		if refused = accept(ai.JSONReply(resp.Text)); refused == nil {
			return resp.Model, nil
		}
		messages = append(messages,
			ai.ModelText(resp.Text),
			ai.UserText("Your answer cannot be used: "+refused.Error()+". Answer again, correctly."),
		)
	}
	return "", fmt.Errorf("%s via %s: %v: %w", prompt, d.client.Name(), refused, apperr.ErrUnavailable)
}

// Language is the person's language as a model should be told it.
func Language(user users.User) string {
	if user.Locale.Valid() {
		return user.Locale.Language()
	}
	return users.LocaleDefault.Language()
}
