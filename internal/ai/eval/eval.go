// Package eval holds North's grounding evaluations.
//
// One set of cases (see Cases), graded at two depths.
//
// Offline — grounding_test.go, no build tag — asks whether the facts a case
// carries actually reach the model, by rendering the fixture through the real
// coach.PromptBuilder. No provider, no database, no cost, so it runs on every
// push. Most regressions are caught here: a renamed heading, a context source
// that quietly stopped contributing.
//
// Live — grounding_live_test.go, behind the `live` build tag, run with
// `task test:live` — asks what a real model did with that prompt. These are the
// only tests that call a paid provider, so an ordinary `go test ./...` never
// spends money and never fails because a provider is having a bad afternoon.
//
// The two tiers share their fixtures on purpose. Evals that hand-write their
// own version of the context block drift away from what the application sends
// and end up grading a format that no longer exists.
package eval

import (
	"context"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/NorthAIProject/north-client/internal/ai"
	"github.com/NorthAIProject/north-client/internal/ai/anthropic"
	"github.com/NorthAIProject/north-client/internal/ai/gemini"
	"github.com/NorthAIProject/north-client/internal/ai/openaicompat"
)

// timeout bounds a single live call. Generous, because a large model under load
// is slow, not broken.
const timeout = 2 * time.Minute

// compatible describes the OpenAI-dialect backends the evals can run against.
// A table rather than a switch, so a new backend is one line here and the list
// in the error message stays correct by construction.
var compatible = map[string]struct {
	keyEnv             string
	baseURLEnv         string
	defaultBaseURL     string
	defaultModel       string
	supportsJSONSchema bool
}{
	"openrouter": {"OPENROUTER_API_KEY", "OPENROUTER_BASE_URL", "https://openrouter.ai/api/v1", "anthropic/claude-sonnet-4.5", true},
	"nvidia":     {"NVIDIA_API_KEY", "NVIDIA_BASE_URL", "https://integrate.api.nvidia.com/v1", "meta/llama-3.3-70b-instruct", false},
	"xai":        {"XAI_API_KEY", "XAI_BASE_URL", "https://api.x.ai/v1", "grok-4.5", true},
	"hermes":     {"HERMES_API_KEY", "HERMES_BASE_URL", "", "hermes-3", false},
}

// Provider builds the client under test, skipping when its key is absent so a
// contributor with only one key can still run the evals they can afford.
func Provider(t *testing.T) ai.Client {
	t.Helper()

	name := strings.ToLower(os.Getenv("EVAL_PROVIDER"))
	if name == "" {
		name = "gemini"
	}

	if name == "gemini" {
		key := os.Getenv("GEMINI_API_KEY")
		if key == "" {
			t.Skip("GEMINI_API_KEY not set; skipping live evaluation")
		}
		model := envOr("EVAL_MODEL", "gemini-2.5-flash")
		c, err := gemini.New(context.Background(), gemini.Options{APIKey: key, DefaultModel: model})
		if err != nil {
			t.Fatalf("build gemini client: %v", err)
		}
		// Which model produced a reply is the first thing anyone reading a
		// failure needs, and it is not recoverable from the output otherwise.
		t.Logf("evaluating against gemini/%s", model)
		return c
	}

	// The Messages API itself, not a gateway: it is what production calls, and
	// Haiku 5.5 behaves differently behind a translated dialect. Set
	// ANTHROPIC_EFFORT to production's to grade what people get.
	if name == "anthropic" {
		key := os.Getenv("ANTHROPIC_API_KEY")
		if key == "" {
			t.Skip("ANTHROPIC_API_KEY not set; skipping live evaluation")
		}
		model := envOr("EVAL_MODEL", "claude-haiku-5-5")
		c, err := anthropic.New(anthropic.Options{
			APIKey: key, DefaultModel: model,
			Effort: envOr("ANTHROPIC_EFFORT", ""), Thinking: envOr("ANTHROPIC_THINKING", ""),
		})
		if err != nil {
			t.Fatalf("build anthropic client: %v", err)
		}
		t.Logf("evaluating against anthropic/%s", model)
		return c
	}

	spec, ok := compatible[name]
	if !ok {
		t.Fatalf("unknown EVAL_PROVIDER %q (want gemini, anthropic, %s)", name, strings.Join(compatibleNames(), ", "))
		return nil
	}

	key := os.Getenv(spec.keyEnv)
	if key == "" {
		t.Skipf("%s not set; skipping live evaluation", spec.keyEnv)
	}
	baseURL := envOr(spec.baseURLEnv, spec.defaultBaseURL)
	if baseURL == "" {
		t.Skipf("%s not set; skipping live evaluation", spec.baseURLEnv)
	}

	model := envOr("EVAL_MODEL", spec.defaultModel)
	c, err := openaicompat.New(openaicompat.Options{
		Name:               name,
		BaseURL:            baseURL,
		APIKey:             key,
		DefaultModel:       model,
		SupportsJSONSchema: spec.supportsJSONSchema,
	})
	if err != nil {
		t.Fatalf("build %s client: %v", name, err)
	}
	t.Logf("evaluating against %s/%s", name, model)
	return c
}

func compatibleNames() []string {
	names := make([]string, 0, len(compatible))
	for name := range compatible {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Context bounds a live call.
func Context(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	t.Cleanup(cancel)
	return ctx
}

// Collect drains a stream into a single string.
func Collect(ch <-chan ai.StreamChunk) (string, error) {
	var out strings.Builder
	for chunk := range ch {
		if chunk.Err != nil {
			return out.String(), chunk.Err
		}
		out.WriteString(chunk.Text)
	}
	return out.String(), nil
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
