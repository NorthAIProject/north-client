package config

import (
	"strings"
	"testing"
)

// PUBLIC_ORIGINS is a strict allow-list the MCP OAuth server builds discovery
// documents from, so anything that is not a bare origin is refused at boot
// rather than becoming a document that points nowhere.
func TestPublicOriginsMustBeBareOrigins(t *testing.T) {
	for _, bad := range []string{
		"kheprios.com",
		"ftp://kheprios.com",
		"https://kheprios.com/mcp",
		"https://kheprios.com?x=1",
		"https://kheprios.com#frag",
		"https://user@kheprios.com",
		"https://",
	} {
		t.Run(bad, func(t *testing.T) {
			_, err := loadWith(t, map[string]string{"PUBLIC_ORIGINS": "https://rumosol.com," + bad})
			if err == nil || !strings.Contains(err.Error(), "PUBLIC_ORIGINS") {
				t.Fatalf("PUBLIC_ORIGINS=%q loaded; want a boot error naming it, got %v", bad, err)
			}
		})
	}
}

func TestPublicOriginsDefaultToNothingExtra(t *testing.T) {
	cfg, err := loadWith(t, map[string]string{"BASE_URL": "https://kheprios.com"})
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(cfg.PublicOrigins) != 0 {
		t.Fatalf("PublicOrigins = %v with PUBLIC_ORIGINS unset; want none, so BASE_URL alone applies", cfg.PublicOrigins)
	}
}

// The connector URL the settings page advertises defaults to BASE_URL's /mcp,
// so nothing changes until MCP_CONNECTOR_URL is set, and setting BASE_URL
// alone moves it with BASE_URL only while MCP_CONNECTOR_URL is unset.
func TestTheConnectorURLDefaultsToBaseURL(t *testing.T) {
	cfg, err := loadWith(t, map[string]string{"BASE_URL": "https://kheprios.com/", "MCP_CONNECTOR_URL": ""})
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.MCPConnectorURL != "https://kheprios.com/mcp" {
		t.Fatalf("MCPConnectorURL = %q, want https://kheprios.com/mcp", cfg.MCPConnectorURL)
	}
}

// It may name another public origin, but only an allow-listed one, and only
// its /mcp: discovery at that host then advertises exactly this resource.
func TestTheConnectorURLMustBeAnAdvertisedResource(t *testing.T) {
	both := map[string]string{
		"BASE_URL":       "https://kheprios.com",
		"PUBLIC_ORIGINS": "https://kheprios.com,https://rumosol.com",
	}

	ok := map[string]string{"MCP_CONNECTOR_URL": "https://rumosol.com/mcp"}
	for k, v := range both {
		ok[k] = v
	}
	cfg, err := loadWith(t, ok)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.MCPConnectorURL != "https://rumosol.com/mcp" {
		t.Fatalf("MCPConnectorURL = %q", cfg.MCPConnectorURL)
	}

	for _, bad := range []string{
		"https://evil.example/mcp", // not allow-listed
		"https://rumosol.com",      // not the /mcp endpoint
		"https://rumosol.com/mcp/", // not exactly /mcp
		"https://Rumosol.com/mcp",  // not the advertised spelling
		"http://rumosol.com/mcp",   // another scheme
		"rumosol.com/mcp",
	} {
		env := map[string]string{"MCP_CONNECTOR_URL": bad}
		for k, v := range both {
			env[k] = v
		}
		if _, err := loadWith(t, env); err == nil || !strings.Contains(err.Error(), "MCP_CONNECTOR_URL") {
			t.Errorf("MCP_CONNECTOR_URL=%q loaded; want a boot error naming it, got %v", bad, err)
		}
	}

	// Without rumosol.com in PUBLIC_ORIGINS it cannot be advertised.
	if _, err := loadWith(t, map[string]string{
		"BASE_URL": "https://kheprios.com", "PUBLIC_ORIGINS": "", "MCP_CONNECTOR_URL": "https://rumosol.com/mcp",
	}); err == nil {
		t.Error("a connector URL at an origin outside PUBLIC_ORIGINS loaded")
	}
}
