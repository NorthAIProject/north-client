package connections_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/NorthAIProject/north-client/internal/connections"
)

// These snippets were verified by running the real clients and reading what
// they wrote:
//
//	claude-code — claude mcp add --transport http --scope project rumosol <url> --header "Authorization: Bearer …"
//	codex-cli 0.147.0 — codex mcp add rumosol --url <url> --bearer-token-env-var RUMOSOL_MCP_TOKEN
//
// Both then produced exactly the config asserted below. A wrong snippet is
// worse than no snippet: it fails on the first attempt, which is the attempt
// that decides whether somebody bothers again. Re-verify against a real install
// before changing any of this.
func instructions(t *testing.T, kind connections.ClientKind) connections.Setup {
	t.Helper()

	svc := connections.NewService(nil, nil, "https://north.example.com")
	return svc.Instructions(kind, "nk_TESTTOKEN")
}

func TestClaudeCodeConfigMatchesWhatTheClientWrites(t *testing.T) {
	setup := instructions(t, connections.ClientClaudeCode)

	if !strings.Contains(setup.Config, "claude mcp add --transport http rumosol https://north.example.com/mcp") {
		t.Errorf("the CLI form does not match the client's own syntax:\n%s", setup.Config)
	}
	if !strings.Contains(setup.Config, `--header "Authorization: Bearer nk_TESTTOKEN"`) {
		t.Errorf("the CLI form does not pass the credential as a header:\n%s", setup.Config)
	}

	// The file form has to parse, and has to have the shape Claude Code writes.
	var parsed struct {
		MCPServers map[string]struct {
			Type    string            `json:"type"`
			URL     string            `json:"url"`
			Headers map[string]string `json:"headers"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(setup.Safe), &parsed); err != nil {
		t.Fatalf("the .mcp.json form is not valid JSON: %v\n%s", err, setup.Safe)
	}

	server, ok := parsed.MCPServers["rumosol"]
	if !ok {
		t.Fatalf("no server named rumosol:\n%s", setup.Safe)
	}
	if server.Type != "http" {
		t.Errorf("type = %q, want http", server.Type)
	}
	if server.URL != "https://north.example.com/mcp" {
		t.Errorf("url = %q", server.URL)
	}
	if server.Headers["Authorization"] != "Bearer ${RUMOSOL_MCP_TOKEN}" {
		t.Errorf("Authorization = %q, want the environment reference", server.Headers["Authorization"])
	}

	// The git-safe form must not contain the key, or it is not git-safe.
	if strings.Contains(setup.Safe, "nk_TESTTOKEN") {
		t.Error("the .mcp.json form contains the literal key")
	}
	if !strings.Contains(setup.Export, "nk_TESTTOKEN") {
		t.Error("the export line does not carry the key, so nothing supplies it")
	}
}

// Codex has no --header flag for HTTP servers; the credential is named, not
// inlined. Getting this wrong was the original bug in these snippets.
func TestCodexConfigMatchesWhatTheClientWrites(t *testing.T) {
	setup := instructions(t, connections.ClientCodex)

	if !strings.Contains(setup.Config, "codex mcp add rumosol --url https://north.example.com/mcp") {
		t.Errorf("the CLI form does not match the client's own syntax:\n%s", setup.Config)
	}
	if !strings.Contains(setup.Config, "--bearer-token-env-var RUMOSOL_MCP_TOKEN") {
		t.Errorf("the CLI form does not name the credential's environment variable:\n%s", setup.Config)
	}
	if strings.Contains(setup.Config, "--header") {
		t.Error("Codex has no --header flag for HTTP servers")
	}

	for _, want := range []string{
		"[mcp_servers.rumosol]",
		`url = "https://north.example.com/mcp"`,
		`bearer_token_env_var = "RUMOSOL_MCP_TOKEN"`,
	} {
		if !strings.Contains(setup.Safe, want) {
			t.Errorf("the config.toml form is missing %q:\n%s", want, setup.Safe)
		}
	}
	if strings.Contains(setup.Safe, "http_headers") {
		t.Error("http_headers is not a key Codex reads")
	}
	if strings.Contains(setup.Safe, "nk_TESTTOKEN") {
		t.Error("Codex never takes the key inline; the config must not contain it")
	}
}

// Whatever the client, the credential belongs in a header and never in the URL.
func TestNoSnippetPutsTheKeyInTheURL(t *testing.T) {
	for _, kind := range connections.ClientKinds {
		t.Run(string(kind), func(t *testing.T) {
			setup := instructions(t, kind)

			for name, text := range map[string]string{
				"config": setup.Config,
				"safe":   setup.Safe,
				"prompt": setup.Prompt,
			} {
				if strings.Contains(text, "/mcp?") || strings.Contains(text, "token=") {
					t.Errorf("%s puts the credential in the URL:\n%s", name, text)
				}
			}
		})
	}
}

// The prompt is handed to a model, so the rules it carries are the only ones
// that will be followed.
func TestTheSetupPromptCarriesTheRulesThatMatter(t *testing.T) {
	setup := instructions(t, connections.ClientOther)

	for _, want := range []string{
		"https://north.example.com/mcp",
		"nk_TESTTOKEN",
		"never in the URL",
		"Do not",
	} {
		if !strings.Contains(setup.Prompt, want) {
			t.Errorf("the prompt does not mention %q", want)
		}
	}

	// It names read-only tools for the check, and warns off the writing ones.
	// A verification step that logs a check-in has changed the user's record to
	// prove it could.
	for _, tool := range []string{"create_check_in", "add_goal_update", "ask_coach", "calculate_macros"} {
		if !strings.Contains(setup.Prompt, tool) {
			t.Errorf("the prompt does not warn against calling %s", tool)
		}
	}
}

// A preview has to be obviously a preview.
//
// The failure this guards against is quiet: somebody copies the snippet shown
// before they created anything, pastes it into a config file, and debugs a
// working setup that is authenticating with a string. So the placeholder must
// not look like a credential, and it must appear everywhere the real token
// would — a preview that silently dropped the token would look complete.
func TestPreviewCarriesAnObviouslyFakeToken(t *testing.T) {
	svc := connections.NewService(nil, nil, "https://north.example.com")

	for _, kind := range connections.ClientKinds {
		setup := svc.Preview(kind)

		if !strings.Contains(setup.Config, connections.PlaceholderToken) &&
			!strings.Contains(setup.Export, connections.PlaceholderToken) {
			t.Errorf("%s preview shows neither the placeholder in its config nor in its export:\n%s",
				kind, setup.Config)
		}
		if setup.Token != connections.PlaceholderToken {
			t.Errorf("%s preview token = %q, want the placeholder", kind, setup.Token)
		}
	}

	// Real keys are issued by connections.Issue; nothing about the placeholder
	// should resemble one. `nk_` is the prefix a person learns to look for.
	if strings.HasPrefix(connections.PlaceholderToken, "nk_") {
		t.Error("the placeholder is shaped like a real key, which is the one thing it must not be")
	}
	if !strings.Contains(connections.PlaceholderToken, "PASTE") {
		t.Error("the placeholder does not say what it is")
	}
}

// The prompt is shown in a narrow column that soft-wraps it. Hard breaks sized
// for a terminal wrapped a second time and stranded fragments like "Do not" on
// their own line, which reads as a broken paste rather than an instruction.
//
// Only the transport block keeps its own lines; everything else is one line per
// paragraph and lets the container decide.
func TestTheSetupPromptDoesNotHardWrapItsParagraphs(t *testing.T) {
	setup := instructions(t, connections.ClientOther)

	for _, line := range strings.Split(setup.Prompt, "\n") {
		// The aligned block is indented and exempt; blank lines separate
		// paragraphs.
		if line == "" || strings.HasPrefix(line, "  ") {
			continue
		}
		if strings.HasSuffix(line, "Do not") || strings.HasSuffix(line, "and") {
			t.Errorf("paragraph is hard-wrapped mid-sentence: %q", line)
		}
	}

	// The transport block still carries its three aligned lines.
	for _, want := range []string{"  Transport: streamable HTTP", "  URL:       ", "  Header:    Authorization: Bearer "} {
		if !strings.Contains(setup.Prompt, want) {
			t.Errorf("the transport block lost %q", want)
		}
	}
}

// The Muse message is sent to an agent in a chat, so it must never hold a
// credential, real or placeholder. It tells the agent where the key comes from
// instead: its own secure credential prompt.
func TestMuseMessageNamesRumosolAndCarriesNoKey(t *testing.T) {
	svc := connections.NewService(nil, nil, "https://north.example.com/")
	msg := svc.MuseMessage()

	for _, want := range []string{
		"https://north.example.com/mcp",
		"custom connector named Rumosol",
		"streamable HTTP",
		`"Authorization: Bearer <key>"`,
		"secure credential prompt",
		"list its tools",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("the Muse message does not mention %q:\n%s", want, msg)
		}
	}
	for _, never := range []string{"nk_", connections.PlaceholderToken, "north\""} {
		if strings.Contains(msg, never) {
			t.Errorf("the Muse message contains %q:\n%s", never, msg)
		}
	}
	if strings.Contains(msg, "\n") {
		t.Errorf("the Muse message is one paragraph, pasted as is:\n%s", msg)
	}
	if svc.MuseMessage() != msg || !strings.Contains(msg, svc.ConnectorURL()) {
		t.Error("the Muse message must name the same URL the settings page shows")
	}
}

// The agent-facing prompt names the product, not the repository.
func TestTheSetupPromptNamesRumosol(t *testing.T) {
	setup := instructions(t, connections.ClientOther)
	if !strings.Contains(setup.Prompt, `called "Rumosol"`) {
		t.Errorf("the prompt does not name the server Rumosol:\n%s", setup.Prompt)
	}
	if strings.Contains(setup.Prompt, `called "north"`) {
		t.Errorf("the prompt still calls the server north:\n%s", setup.Prompt)
	}
	// Both names were handed out before, so an agent that finds one updates it
	// rather than registering the same tools twice.
	if !strings.Contains(setup.Prompt, `"north" or "Khepri" already points at`) {
		t.Errorf("the prompt does not say what an entry under an old name is:\n%s", setup.Prompt)
	}
}
