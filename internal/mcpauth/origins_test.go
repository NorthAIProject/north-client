package mcpauth_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/NorthAIProject/north-client/internal/connections"
	"github.com/NorthAIProject/north-client/internal/mcpauth"
	"github.com/NorthAIProject/north-client/internal/mcpserver"
)

// otherOrigin is the second public name these tests give the deployment,
// beside baseURL (https://north.test). In production the pair is
// https://kheprios.com (BASE_URL) and https://rumosol.com.
const otherOrigin = "https://rumosol.test"

// dualHarness is newHarness with PUBLIC_ORIGINS set to both names.
func dualHarness(t *testing.T) harness {
	t.Helper()
	h := newHarness(t)
	h.svc.WithPublicOrigins([]string{otherOrigin})
	return h
}

// issue runs the whole consent flow for resource (empty: the client sent
// none) and returns the first tokens.
func (h harness) issue(t *testing.T, client mcpauth.Client, resource string) mcpauth.Tokens {
	t.Helper()
	ctx := context.Background()

	req, verifier, err := h.svc.BeginAuthorization(ctx, mcpauth.AuthorizeParams{
		ClientID:            client.ID,
		RedirectURI:         client.RedirectURIs[0],
		ResponseType:        "code",
		CodeChallenge:       testChallenge(),
		CodeChallengeMethod: mcpauth.ChallengeMethodS256,
		Resource:            resource,
	}, true)
	if err != nil {
		t.Fatalf("begin authorization for %q: %v", resource, err)
	}
	redirect, err := h.svc.Approve(ctx, req.ID, verifier, h.user.ID, "")
	if err != nil {
		t.Fatalf("approve: %v", err)
	}
	tokens, err := h.svc.ExchangeCode(ctx, mcpauth.CodeExchange{
		Code:         codeFrom(t, redirect),
		ClientID:     client.ID,
		RedirectURI:  client.RedirectURIs[0],
		CodeVerifier: testVerifier,
	})
	if err != nil {
		t.Fatalf("exchange: %v", err)
	}
	return tokens
}

// boundResource is the resource the grant behind an access token names.
func (h harness) boundResource(t *testing.T, accessToken string) string {
	t.Helper()
	_, _, resource, err := h.conns.AuthenticateBound(context.Background(), accessToken)
	if err != nil {
		t.Fatalf("the access token does not authenticate: %v", err)
	}
	return resource
}

// The discovery documents follow the Host the request arrived with, but only
// among the configured origins. Anything else — a spoofed Host, a lookalike,
// an X-Forwarded-Host — is answered as BASE_URL, so no request can make this
// server advertise an issuer or endpoints of its choosing.
func TestDiscoveryFollowsAnAllowListedHostAndNothingElse(t *testing.T) {
	svc := mcpauth.NewService(nil, nil, baseURL).WithPublicOrigins([]string{otherOrigin})

	for host, want := range map[string]string{
		"north.test":           baseURL,
		"rumosol.test":         otherOrigin,
		"RUMOSOL.test":         otherOrigin,
		"rumosol.test:443":     otherOrigin,
		"rumosol.test.":        otherOrigin,
		"":                     baseURL,
		"evil.example":         baseURL,
		"rumosol.test.evil":    baseURL,
		"evil.rumosol.test":    baseURL,
		"rumosol.test:8443":    baseURL,
		"rumosol.test@evil":    baseURL,
		"https://rumosol.test": baseURL,
	} {
		pr := svc.ProtectedResource(host)
		as := svc.AuthorizationServer(host)

		got := map[string]string{
			"resource":               pr.Resource,
			"authorization_servers":  strings.Join(pr.AuthorizationServers, ","),
			"resource_documentation": pr.ResourceDocumentation,
			"issuer":                 as.Issuer,
			"authorization_endpoint": as.AuthorizationEndpoint,
			"token_endpoint":         as.TokenEndpoint,
			"registration_endpoint":  as.RegistrationEndpoint,
			"revocation_endpoint":    as.RevocationEndpoint,
			"resource_metadata":      svc.ResourceMetadataURLFor(host),
			"resource_for":           svc.ResourceFor(host),
		}
		wantDoc := map[string]string{
			"resource":               want + "/mcp",
			"authorization_servers":  want,
			"resource_documentation": want + "/app/settings/connections",
			"issuer":                 want,
			"authorization_endpoint": want + "/oauth/authorize",
			"token_endpoint":         want + "/oauth/token",
			"registration_endpoint":  want + "/oauth/register",
			"revocation_endpoint":    want + "/oauth/revoke",
			"resource_metadata":      want + "/.well-known/oauth-protected-resource/mcp",
			"resource_for":           want + "/mcp",
		}
		for field, value := range got {
			if value != wantDoc[field] {
				t.Errorf("Host %q: %s = %q, want %q", host, field, value, wantDoc[field])
			}
		}
	}
}

// With PUBLIC_ORIGINS unset every host is BASE_URL, which is the behaviour
// before this change.
func TestWithoutPublicOriginsEveryHostIsTheBaseURL(t *testing.T) {
	svc := mcpauth.NewService(nil, nil, baseURL+"/")
	for _, host := range []string{"north.test", "rumosol.test", "evil.example", ""} {
		if got := svc.AuthorizationServer(host).Issuer; got != baseURL {
			t.Errorf("Host %q: issuer %q, want %q", host, got, baseURL)
		}
		if got := svc.ResourceFor(host); got != baseURL+"/mcp" {
			t.Errorf("Host %q: resource %q, want %q", host, got, baseURL+"/mcp")
		}
	}
}

// The same rule through the real router: the handler hands r.Host to the
// service and never consults X-Forwarded-Host, which anybody can send.
func TestTheDiscoveryEndpointsDoNotReflectAnUnlistedHost(t *testing.T) {
	h := dualHarness(t)
	router := h.machineRouter(t)

	for _, tc := range []struct {
		name, host, forwarded, want string
	}{
		{"listed host", "rumosol.test", "", otherOrigin},
		{"unlisted host", "evil.example", "", baseURL},
		{"forwarded host is ignored", "evil.example", "rumosol.test", baseURL},
		{"forwarded host cannot override", "rumosol.test", "evil.example", otherOrigin},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/.well-known/oauth-authorization-server", nil)
			req.Host = tc.host
			if tc.forwarded != "" {
				req.Header.Set("X-Forwarded-Host", tc.forwarded)
			}
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			var doc mcpauth.AuthorizationServerMetadata
			if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
				t.Fatalf("decode: %v", err)
			}
			if doc.Issuer != tc.want || doc.TokenEndpoint != tc.want+"/oauth/token" {
				t.Errorf("issuer %q, token endpoint %q; want %q", doc.Issuer, doc.TokenEndpoint, tc.want)
			}
			if strings.Contains(rec.Body.String(), "evil.example") {
				t.Errorf("the document reflects the request's host: %s", rec.Body.String())
			}
		})
	}
}

// A client may ask for a token for any of the deployment's origins, and for
// nothing else. A client that names no resource gets BASE_URL's, whatever
// host the request came through, because the authorize call reaches the API
// from the web app's server and its Host says nothing about the client.
func TestAuthorizationAcceptsOnlyAllowListedResources(t *testing.T) {
	h := dualHarness(t)
	ctx := context.Background()
	client := h.client(t)

	if got := h.boundResource(t, h.issue(t, client, otherOrigin+"/mcp").AccessToken); got != otherOrigin+"/mcp" {
		t.Errorf("a grant asked for at %s is bound to %q", otherOrigin, got)
	}
	if got := h.boundResource(t, h.issue(t, client, "").AccessToken); got != baseURL+"/mcp" {
		t.Errorf("a grant that named no resource is bound to %q, want BASE_URL's", got)
	}

	for _, resource := range []string{
		"https://evil.example/mcp",
		otherOrigin,                // the origin, not its /mcp endpoint
		otherOrigin + "/mcp/x",     // a path below it
		"https://RUMOSOL.test/mcp", // not the configured spelling
		"http://rumosol.test/mcp",  // another scheme
	} {
		_, _, err := h.svc.BeginAuthorization(ctx, mcpauth.AuthorizeParams{
			ClientID:            client.ID,
			RedirectURI:         client.RedirectURIs[0],
			ResponseType:        "code",
			CodeChallenge:       testChallenge(),
			CodeChallengeMethod: mcpauth.ChallengeMethodS256,
			Resource:            resource,
		}, true)
		var redirectable mcpauth.RedirectableError
		if !errors.As(err, &redirectable) || redirectable.Code != "invalid_target" {
			t.Errorf("resource %q: got %v, want invalid_target", resource, err)
		}
	}

	// Without the second origin configured, asking for it is refused: the
	// allow-list is what decides, not the shape of the URL.
	single := newHarness(t)
	_, _, err := single.svc.BeginAuthorization(ctx, mcpauth.AuthorizeParams{
		ClientID:            single.client(t).ID,
		RedirectURI:         "https://claude.ai/api/mcp/auth_callback",
		ResponseType:        "code",
		CodeChallenge:       testChallenge(),
		CodeChallengeMethod: mcpauth.ChallengeMethodS256,
		Resource:            otherOrigin + "/mcp",
	}, true)
	var redirectable mcpauth.RedirectableError
	if !errors.As(err, &redirectable) || redirectable.Code != "invalid_target" {
		t.Errorf("an unconfigured origin's resource: got %v, want invalid_target", err)
	}
}

// A code approved for one resource cannot be exchanged for another: RFC 8707
// at the token endpoint. This is "a token for A is refused at B" before any
// token exists.
func TestACodeForOneResourceCannotBeExchangedForAnother(t *testing.T) {
	h := dualHarness(t)
	ctx := context.Background()
	client := h.client(t)

	req, verifier := h.authorize(t, client, "") // bound to BASE_URL's resource
	redirect, err := h.svc.Approve(ctx, req.ID, verifier, h.user.ID, "")
	if err != nil {
		t.Fatalf("approve: %v", err)
	}
	_, err = h.svc.ExchangeCode(ctx, mcpauth.CodeExchange{
		Code:         codeFrom(t, redirect),
		ClientID:     client.ID,
		RedirectURI:  client.RedirectURIs[0],
		CodeVerifier: testVerifier,
		Resource:     otherOrigin + "/mcp",
	})
	if !errors.Is(err, mcpauth.ErrInvalidTarget) {
		t.Fatalf("exchanging a %s code for %s: got %v, want ErrInvalidTarget", baseURL, otherOrigin, err)
	}
}

// The migration case this change exists for. A connector set up against
// kheprios.com (BASE_URL here) holds a refresh token; after rumosol.com goes
// live its refresh may arrive on either name, or on a host nobody listed.
// Every one of those works, and the grant keeps the resource it was issued
// for — a refresh never retargets a grant, even when the client names the
// other origin's resource.
func TestRefreshingAnExistingGrantWorksOnAnyHostAndKeepsItsResource(t *testing.T) {
	h := dualHarness(t)
	router := h.machineRouter(t)
	client := h.client(t)

	tokens := h.issue(t, client, "")
	if got := h.boundResource(t, tokens.AccessToken); got != baseURL+"/mcp" {
		t.Fatalf("the original grant is bound to %q", got)
	}

	refreshToken := tokens.RefreshToken
	for _, tc := range []struct {
		name, host, resource string
	}{
		{"on the original host", "north.test", ""},
		{"on the new host", "rumosol.test", ""},
		{"on the new host naming the new resource", "rumosol.test", otherOrigin + "/mcp"},
		{"on an unlisted host", "evil.example", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			form := url.Values{
				"grant_type":    {"refresh_token"},
				"refresh_token": {refreshToken},
				"client_id":     {client.ID},
			}
			if tc.resource != "" {
				form.Set("resource", tc.resource)
			}
			req := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(form.Encode()))
			req.Host = tc.host
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("refresh returned %d: %s", rec.Code, rec.Body.String())
			}
			var got struct {
				AccessToken  string `json:"access_token"`
				RefreshToken string `json:"refresh_token"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatalf("decode: %v", err)
			}
			if resource := h.boundResource(t, got.AccessToken); resource != baseURL+"/mcp" {
				t.Errorf("after a refresh %s the grant is bound to %q, want %q", tc.name, resource, baseURL+"/mcp")
			}
			refreshToken = got.RefreshToken
		})
	}
}

// End to end through the resource server, wired the way cmd/api wires it:
// the refreshed kheprios.com token keeps working at kheprios.com, is refused
// at rumosol.com, and a pasted settings-page token works at both.
func TestTheResourceServerEnforcesTheGrantsResource(t *testing.T) {
	h := dualHarness(t)
	ctx := context.Background()
	client := h.client(t)

	base := h.issue(t, client, "")
	other := h.issue(t, client, otherOrigin+"/mcp")
	pasted, err := h.conns.Issue(ctx, h.user.ID, "Laptop", connections.ClientClaudeCode)
	if err != nil {
		t.Fatalf("issue a pasted token: %v", err)
	}

	endpoint := mcpserver.Endpoint(mcpserver.Config{
		Auth:                h.conns,
		ResourceMetadataURL: h.svc.ResourceMetadataURL(),
		Origins:             h.svc,
		Log:                 discardLog(),
	})

	authorised := func(host, token string) bool {
		req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{}`))
		req.Host = host
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		endpoint.ServeHTTP(rec, req)
		return rec.Code != http.StatusUnauthorized
	}

	for _, tc := range []struct {
		name, host, token string
		want              bool
	}{
		{"base grant at the base host", "north.test", base.AccessToken, true},
		{"base grant at the other host", "rumosol.test", base.AccessToken, false},
		{"base grant at an unlisted host", "evil.example", base.AccessToken, true},
		{"other grant at the other host", "rumosol.test", other.AccessToken, true},
		{"other grant at the base host", "north.test", other.AccessToken, false},
		{"pasted token at the base host", "north.test", pasted.Token, true},
		{"pasted token at the other host", "rumosol.test", pasted.Token, true},
	} {
		if got := authorised(tc.host, tc.token); got != tc.want {
			t.Errorf("%s: authorised = %t, want %t", tc.name, got, tc.want)
		}
	}
}

// The connector URL the settings card advertises (MCP_CONNECTOR_URL, checked
// by config.Load to be /mcp at an allow-listed origin) is exactly the resource
// discovery advertises at its own host. A client given that URL therefore
// discovers itself, and gets a grant its calls to that URL will satisfy.
func TestTheAdvertisedConnectorURLIsTheResourceDiscoveryNamesAtItsHost(t *testing.T) {
	svc := mcpauth.NewService(nil, nil, baseURL).WithPublicOrigins([]string{otherOrigin})

	for _, connector := range []string{baseURL + "/mcp", otherOrigin + "/mcp"} {
		u, err := url.Parse(connector)
		if err != nil {
			t.Fatalf("parse %s: %v", connector, err)
		}
		if got := svc.ResourceFor(u.Host); got != connector {
			t.Errorf("connector %s: discovery at %s advertises resource %q", connector, u.Host, got)
		}
		if got := svc.ProtectedResource(u.Host).Resource; got != connector {
			t.Errorf("connector %s: protected-resource document names %q", connector, got)
		}
	}
}

// A BASE_URL with a path (a deployment under a prefix) keeps working: a
// request that names no resource is bound to BASE_URL's own /mcp, which the
// allow-list must accept as written.
func TestABaseURLWithAPathStillIssuesForItsOwnResource(t *testing.T) {
	svc := mcpauth.NewService(nil, nil, "https://north.test/prefix/").
		WithPublicOrigins([]string{"https://north.test", otherOrigin})

	if got := svc.ResourceFor("north.test"); got != svc.Resource() {
		t.Errorf("ResourceFor(north.test) = %q, want BASE_URL's %q", got, svc.Resource())
	}
	if got := svc.Resource(); got != "https://north.test/prefix/mcp" {
		t.Errorf("Resource() = %q", got)
	}
	if got := svc.ResourceFor("rumosol.test"); got != otherOrigin+"/mcp" {
		t.Errorf("ResourceFor(rumosol.test) = %q", got)
	}
}
