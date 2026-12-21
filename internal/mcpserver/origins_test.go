package mcpserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	apperr "github.com/NorthAIProject/north-client/internal/shared/errors"
	"github.com/NorthAIProject/north-client/internal/users"
)

const (
	kheprios = "https://kheprios.com"
	rumosol  = "https://rumosol.com"
)

// stubOrigins is the allow-list internal/mcpauth implements: a known host
// maps to its configured origin, anything else to the first (BASE_URL).
type stubOrigins map[string]string

func (o stubOrigins) origin(host string) string {
	if origin, ok := o[host]; ok {
		return origin
	}
	return kheprios
}

func (o stubOrigins) ResourceFor(host string) string { return o.origin(host) + "/mcp" }

func (o stubOrigins) ResourceMetadataURLFor(host string) string {
	return o.origin(host) + "/.well-known/oauth-protected-resource/mcp"
}

func twoOrigins() stubOrigins {
	return stubOrigins{"kheprios.com": kheprios, "rumosol.com": rumosol}
}

// stubBoundAuth is one token whose grant was issued for resource.
type stubBoundAuth struct {
	stubScopedAuth
	resource string
}

func (a stubBoundAuth) AuthenticateBound(ctx context.Context, token string) (users.User, string, string, error) {
	user, scope, err := a.AuthenticateScoped(ctx, token)
	if err != nil {
		return users.User{}, "", "", apperr.ErrUnauthenticated
	}
	return user, scope, a.resource, nil
}

func call(cfg Config, host, token string) (*httptest.ResponseRecorder, bool) {
	var reached bool
	h := authenticate(cfg, discardLog(), okHandler(&reached))

	req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	req.Host = host
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec, reached
}

// The 401 points a client at the metadata document of the origin it reached,
// so a client that pasted rumosol.com/mcp discovers rumosol.com. A host that
// is not on the allow-list is never reflected: it gets BASE_URL's pointer.
func TestTheChallengePointsAtTheOriginTheRequestReached(t *testing.T) {
	cfg := Config{
		Auth:                stubScopedAuth{user: newUser(), token: "t"},
		ResourceMetadataURL: "https://ignored.example/.well-known/oauth-protected-resource/mcp",
		Origins:             twoOrigins(),
	}

	for host, want := range map[string]string{
		"kheprios.com":     kheprios,
		"rumosol.com":      rumosol,
		"evil.example":     kheprios,
		"rumosol.com.evil": kheprios,
	} {
		rec, _ := call(cfg, host, "")
		wantHeader := `Bearer realm="north-mcp", resource_metadata="` + want + `/.well-known/oauth-protected-resource/mcp"`
		if got := rec.Header().Get("WWW-Authenticate"); got != wantHeader {
			t.Errorf("Host %s: WWW-Authenticate = %q, want %q", host, got, wantHeader)
		}
	}
}

// The audience rule: a token is accepted only at the resource its grant was
// issued for. A token bound to nothing — pasted from the settings page — is
// accepted everywhere, which is "unless the grant says otherwise".
func TestATokenIsAcceptedOnlyAtTheResourceItsGrantNames(t *testing.T) {
	user := newUser()

	for name, tc := range map[string]struct {
		resource string
		host     string
		want     bool
	}{
		"kheprios grant at kheprios":       {kheprios + "/mcp", "kheprios.com", true},
		"kheprios grant at rumosol":        {kheprios + "/mcp", "rumosol.com", false},
		"rumosol grant at rumosol":         {rumosol + "/mcp", "rumosol.com", true},
		"rumosol grant at kheprios":        {rumosol + "/mcp", "kheprios.com", false},
		"kheprios grant at unlisted host":  {kheprios + "/mcp", "evil.example", true},
		"rumosol grant at unlisted host":   {rumosol + "/mcp", "evil.example", false},
		"unbound token at rumosol":         {"", "rumosol.com", true},
		"unbound token at kheprios":        {"", "kheprios.com", true},
		"unbound token at an unlisted one": {"", "evil.example", true},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := Config{
				Auth: stubBoundAuth{
					stubScopedAuth: stubScopedAuth{user: user, token: "tok", scope: ScopeReadWrite},
					resource:       tc.resource,
				},
				Origins: twoOrigins(),
			}
			rec, reached := call(cfg, tc.host, "tok")
			if reached != tc.want {
				t.Fatalf("reached = %t, want %t (status %d)", reached, tc.want, rec.Code)
			}
		})
	}
}

// A real token at the wrong origin must look exactly like a token that does
// not exist, or the 401 confirms the token is real.
func TestAWrongOriginIsIndistinguishableFromAnUnknownToken(t *testing.T) {
	cfg := Config{
		Auth: stubBoundAuth{
			stubScopedAuth: stubScopedAuth{user: newUser(), token: "tok", scope: ScopeReadWrite},
			resource:       kheprios + "/mcp",
		},
		Origins: twoOrigins(),
	}

	wrongOrigin, reached := call(cfg, "rumosol.com", "tok")
	if reached {
		t.Fatal("a kheprios.com token was accepted at rumosol.com")
	}
	unknown, _ := call(cfg, "rumosol.com", "nope")

	if wrongOrigin.Code != unknown.Code ||
		wrongOrigin.Header().Get("WWW-Authenticate") != unknown.Header().Get("WWW-Authenticate") ||
		wrongOrigin.Body.String() != unknown.Body.String() {
		t.Errorf("wrong origin answered %d %q %q; unknown token answered %d %q %q",
			wrongOrigin.Code, wrongOrigin.Header().Get("WWW-Authenticate"), wrongOrigin.Body.String(),
			unknown.Code, unknown.Header().Get("WWW-Authenticate"), unknown.Body.String())
	}
}

// Without Origins there is nothing to compare a resource with, so a bound
// token is accepted as before. That is cmd/mcp-server, and every test that
// builds a Config without it.
func TestWithoutOriginsTheResourceIsNotChecked(t *testing.T) {
	cfg := Config{Auth: stubBoundAuth{
		stubScopedAuth: stubScopedAuth{user: newUser(), token: "tok", scope: ScopeReadWrite},
		resource:       rumosol + "/mcp",
	}}
	if _, reached := call(cfg, "kheprios.com", "tok"); !reached {
		t.Fatal("a bound token was refused with no Origins configured")
	}
}
