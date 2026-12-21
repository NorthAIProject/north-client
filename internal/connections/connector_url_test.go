package connections_test

import (
	"strings"
	"testing"

	"github.com/NorthAIProject/north-client/internal/connections"
)

// The URL the settings card shows, and the one every setup snippet carries,
// is BASE_URL's /mcp until MCP_CONNECTOR_URL says otherwise. Pinned because
// it is what thousands of pasted connectors point at: it must never move as a
// side effect of BASE_URL moving.
func TestTheConnectorURLIsBaseURLUnlessConfigured(t *testing.T) {
	base := connections.NewService(nil, nil, "https://kheprios.com/")
	if got := base.ConnectorURL(); got != "https://kheprios.com/mcp" {
		t.Errorf("default ConnectorURL = %q, want https://kheprios.com/mcp", got)
	}
	if got := base.WithConnectorURL("").ConnectorURL(); got != "https://kheprios.com/mcp" {
		t.Errorf("an empty MCP_CONNECTOR_URL gives %q, want the default", got)
	}

	// BASE_URL moved, connector URL pinned to where people already pasted.
	moved := connections.NewService(nil, nil, "https://rumosol.com").
		WithConnectorURL("https://kheprios.com/mcp")
	if got := moved.ConnectorURL(); got != "https://kheprios.com/mcp" {
		t.Errorf("ConnectorURL = %q after BASE_URL moved, want the configured https://kheprios.com/mcp", got)
	}

	// And pointed at the new origin on its own.
	renamed := connections.NewService(nil, nil, "https://kheprios.com").
		WithConnectorURL("https://rumosol.com/mcp")
	if got := renamed.ConnectorURL(); got != "https://rumosol.com/mcp" {
		t.Errorf("ConnectorURL = %q, want https://rumosol.com/mcp", got)
	}
	for _, kind := range []connections.ClientKind{connections.ClientClaudeCode, connections.ClientCodex} {
		setup := renamed.Instructions(kind, "nk_TESTTOKEN")
		if setup.URL != "https://rumosol.com/mcp" {
			t.Errorf("%s setup URL = %q, want the connector URL", kind, setup.URL)
		}
		if strings.Contains(setup.Config, "kheprios.com") {
			t.Errorf("%s setup still names BASE_URL: %s", kind, setup.Config)
		}
	}
}
