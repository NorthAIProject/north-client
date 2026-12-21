package mcpserver

import (
	"context"
	"crypto/subtle"
	"log/slog"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/NorthAIProject/north-client/internal/analytics"
	apperr "github.com/NorthAIProject/north-client/internal/shared/errors"
	"github.com/NorthAIProject/north-client/internal/shared/middleware"
	"github.com/NorthAIProject/north-client/internal/shared/ratelimit"
	"github.com/NorthAIProject/north-client/internal/users"
)

// defaultRequestsPerMinute bounds an unmetered LLM-spend path. Generous for a
// human-driven agent, and low enough that a retry loop is noticed rather than
// billed.
const defaultRequestsPerMinute = 120

// Version is what the MCP handshake advertises.
//
// It lives here rather than in a binary because the tool surface is what it
// names, and that surface is now served from two processes. A version that
// differed between cmd/api and cmd/mcp-server would describe the same contract
// two ways. The contract this names is testdata/tools.golden.json.
//
// 0.2.0: every tool declares whether it writes, and results carry structured
// content as well as text.
//
// 0.3.0: the day's logs joined the surface — log_water, log_sleep,
// complete_habit, record_weight and log_food — so a connected agent can record
// what a person did, not only read it.
const Version = "0.3.0"

// Authenticator resolves a presented bearer token to the account it acts as.
//
// This is the whole multi-tenancy seam. A deployment that serves one person
// from an environment variable and one that serves everybody from a table
// differ only in which implementation is passed here, and a future OAuth
// verifier is a third one rather than a rewrite of this file.
type Authenticator interface {
	// Authenticate returns the user the token belongs to, or an error. Every
	// failure must be indistinguishable to the caller: naming which part was
	// wrong tells an unauthenticated client something it has not earned.
	Authenticate(ctx context.Context, token string) (users.User, error)
}

// Scopes an access token can carry.
//
// Two, deliberately. Read and write as one credential is what every token
// issued by hand is, and is honestly a lot to hand a third party; anything
// finer than this needs a vocabulary, and a vocabulary needs a reason.
const (
	ScopeRead      = "north:read"
	ScopeReadWrite = "north:read_write"
)

// ScopedAuthenticator is an Authenticator that also reports what the token is
// allowed to do.
//
// Optional. StaticAuthenticator does not implement it, which is why
// cmd/mcp-server needs no change — a token from an environment variable has
// always meant full access to the one configured account.
//
// It returns the scope as a string rather than a richer type so that
// implementing it costs an implementation nothing but the column it already
// stores. A shared struct would mean this package importing the one that
// stores it, and not importing it is the entire point of Authenticator.
type ScopedAuthenticator interface {
	AuthenticateScoped(ctx context.Context, token string) (users.User, string, error)
}

// BoundAuthenticator is a ScopedAuthenticator that also reports the RFC 8707
// resource the token's grant was issued for, empty when it is bound to none.
//
// Optional, like ScopedAuthenticator, and only consulted when Config.Origins
// is set: with no idea which resource a request reached there is nothing to
// compare the grant's resource with.
type BoundAuthenticator interface {
	AuthenticateBound(ctx context.Context, token string) (user users.User, scope, resource string, err error)
}

// Origins says which public name of this deployment a request reached, given
// its Host header. internal/mcpauth implements it from its allow-list.
//
// Both methods must return a configured value whatever the host — the
// fallback for an unknown host is BASE_URL's — so nothing a request sends is
// reflected into a response header.
type Origins interface {
	// ResourceFor is the RFC 8707 resource a request with this Host is
	// addressed to, such as https://rumosol.com/mcp.
	ResourceFor(host string) string
	// ResourceMetadataURLFor is the RFC 9728 document for that resource,
	// which the 401 points at.
	ResourceMetadataURLFor(host string) string
}

// audienceAllows is the resource-server half of the audience rule. It
// returns the resource the request is addressed to, for the log, and whether
// a token whose grant names resource may be used there.
//
// A grant is bound to the resource it was approved for, and a token from it
// is accepted only at that resource: a token issued for
// https://kheprios.com/mcp is refused at https://rumosol.com/mcp, even though
// both are this server. The exception is a grant bound to nothing (empty
// resource), which is every token pasted from the settings page; it is
// accepted at every origin, as it always has been.
//
// Without Origins configured nothing is compared, which is cmd/mcp-server.
func audienceAllows(origins Origins, host, resource string) (string, bool) {
	if origins == nil || resource == "" {
		return "", true
	}
	want := origins.ResourceFor(host)
	return want, resource == want
}

// writesAllowed reports whether a scope may call the tools that change
// something.
//
// Empty means full access, because that is what every token issued before
// scopes existed stores, and the migration that added the column deliberately
// did not backfill it. Anything unrecognised is refused instead: a scope this
// build does not know is a scope it cannot honour, and the safe direction for
// an unknown is fewer tools rather than all of them.
func writesAllowed(scope string) bool {
	switch scope {
	case "", ScopeReadWrite:
		return true
	default:
		return false
	}
}

// UserLoader is the slice of users.Service StaticAuthenticator needs.
type UserLoader interface {
	ByID(ctx context.Context, id uuid.UUID) (users.User, error)
}

// StaticAuthenticator is the original single-user behaviour: one token in the
// environment, one account, no per-caller identity.
//
// It is why cmd/mcp-server still works unchanged, and it must keep working —
// the tailnet deployment documented in skills/north-connect/SKILL.md depends on
// it. Anyone holding the token has full read and write access to that account,
// so this belongs behind a private interface and nowhere else.
type StaticAuthenticator struct {
	Token  string
	UserID uuid.UUID
	Users  UserLoader
}

func (a StaticAuthenticator) Authenticate(ctx context.Context, token string) (users.User, error) {
	// Compared in constant time so the response latency does not leak how much
	// of the token was correct.
	if subtle.ConstantTimeCompare([]byte(token), []byte(a.Token)) != 1 {
		return users.User{}, apperr.ErrUnauthenticated
	}
	user, err := a.Users.ByID(ctx, a.UserID)
	if err != nil {
		return users.User{}, apperr.Wrap(err, "load configured mcp user")
	}
	return user, nil
}

// Config is what the MCP server needs to serve.
type Config struct {
	Services Services

	// Auth decides who a request acts as. Required.
	Auth Authenticator

	// AllowedOrigins are the browser origins permitted to reach /mcp.
	//
	// Empty means no browser origin is allowed, which is the right default: a
	// real MCP client sends no Origin at all. See guardOrigin.
	AllowedOrigins []string

	// RequestsPerMinute bounds one account's call rate. Zero uses the default.
	RequestsPerMinute int

	// Funnel records that an outside agent actually called something, which
	// is what separates a token that was stored from one that is used. Nil is
	// a no-op, like everywhere else.
	Funnel *analytics.Funnel

	// ResourceMetadataURL points a client at the RFC 9728 document describing
	// which authorization server guards this endpoint. Appended to the
	// WWW-Authenticate header on a 401, which is how an unauthenticated client
	// bootstraps itself instead of simply failing.
	//
	// Empty leaves the header exactly as it was before OAuth existed. That is
	// what cmd/mcp-server gets: a static token from an environment variable on
	// a tailnet, with no authorization server to discover.
	ResourceMetadataURL string

	// Origins, when set, makes the endpoint aware of which public origin a
	// request reached: the 401 points at that origin's metadata document
	// (taking precedence over ResourceMetadataURL), and a token is checked
	// against the resource its grant was issued for — see audienceAllows.
	// Nil keeps one static challenge and no audience check.
	Origins Origins

	// TrustedProxies decide whether X-Forwarded-For may be believed when
	// keying the pre-authentication throttle. Empty keys on the peer, which
	// behind an ingress is the ingress — one bucket for the whole internet.
	TrustedProxies middleware.TrustedProxies

	Version string
	Log     *slog.Logger
}

// NewHandler builds the HTTP surface: health checks and the MCP endpoint.
//
// # Who a request acts as
//
// Identity comes from the bearer token via Config.Auth, and the tools are
// registered for that user alone. There is no user parameter anywhere in the
// tool surface, so a token is an authentication credential and never an
// authorisation bypass.
//
// A StaticAuthenticator maps every token to one configured account and must not
// be exposed publicly. The connections service maps each token to its owner and
// is what the public mount uses. Scopes do not exist yet: read and write are
// the same credential, which is a real limitation and the next thing OAuth
// should fix.
func NewHandler(cfg Config) http.Handler {
	mux := http.NewServeMux()

	// Unauthenticated on purpose: a health check that needs a credential is
	// useless to a load balancer, and it reveals nothing.
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("/readyz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ready"))
	})

	mux.Handle("/mcp", Endpoint(cfg))

	return mux
}

// Endpoint is the /mcp handler alone, without the health checks.
//
// cmd/api mounts this into its own router, which already answers /healthz;
// a second health check under a different name would leave two answers to the
// same question.
func Endpoint(cfg Config) http.Handler {
	log := cfg.Log
	if log == nil {
		log = slog.Default()
	}

	version := cfg.Version
	if version == "" {
		version = "0.1.0"
	}

	streamable := mcp.NewStreamableHTTPHandler(func(req *http.Request) *mcp.Server {
		s := mcp.NewServer(&mcp.Implementation{Name: "Khepri", Version: version}, nil)

		user, ok := userFrom(req.Context())
		if !ok {
			// Unreachable: authenticate runs first. An empty server exposes no
			// tools, which is the safe way to be wrong.
			return s
		}

		RegisterWithFunnel(s, cfg.Services, user, scopeFrom(req.Context()), cfg.Funnel)
		return s
	}, nil)

	// Order matters, and it is not the obvious one.
	//
	// The real throttle needs an identity, so it has to run after authentication
	// — which means a token-guessing loop would otherwise reach the database on
	// every attempt. throttleAnonymous sits in front to absorb that: generous
	// enough that no real client notices, cheap enough that a flood costs a map
	// lookup rather than a query. The browser check stays first because it is
	// cheaper still.
	return guardOrigin(cfg, log,
		throttleAnonymous(cfg, log,
			authenticate(cfg, log,
				throttle(cfg, log, streamable))))
}

// guardOrigin rejects requests carrying a browser origin North does not know.
//
// The SDK's StreamableHTTPHandler is constructed with no options, so nothing
// else here validates Origin or Host, and DNS-rebinding protection rested
// entirely on the loopback bind. Once this endpoint is mounted on the public
// web app that bind is gone, and this check is the whole defence — a page on
// the open web must not be able to drive somebody's coach with their browser's
// credentials.
//
// A request with no Origin passes: that is every real MCP client. Only a
// browser sets the header, and a browser is not the intended caller.
func guardOrigin(cfg Config, log *slog.Logger, next http.Handler) http.Handler {
	allowed := make(map[string]bool, len(cfg.AllowedOrigins))
	for _, origin := range cfg.AllowedOrigins {
		if origin = strings.TrimSpace(origin); origin != "" {
			allowed[strings.ToLower(origin)] = true
		}
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if origin := r.Header.Get("Origin"); origin != "" && !allowed[strings.ToLower(origin)] {
			log.Warn("mcp request rejected: unrecognised origin",
				slog.String("origin", origin),
				slog.String("remote", r.RemoteAddr))
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// anonymousPerMinute bounds unauthenticated attempts from one address.
//
// Far above anything a real client does, because this is not the spend limit —
// that is throttle's job, after the caller has a name. This exists only so a
// loop guessing tokens costs a map lookup instead of a database query.
const anonymousPerMinute = 600

// throttleAnonymous bounds requests by remote address before they are
// authenticated.
//
// Keyed by address, which throttle deliberately is not: an address is the only
// identity available before the token has been checked, and its weakness — a
// caller can change ports, or arrive from many hosts — is why this is a floor
// rather than the real limit.
func throttleAnonymous(cfg Config, log *slog.Logger, next http.Handler) http.Handler {
	buckets := ratelimit.New(anonymousPerMinute)
	clientIP := cfg.TrustedProxies.IPExtractor()

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Not RemoteAddr: behind an ingress that is the proxy, and every
		// caller would then share one bucket that any one of them can empty.
		addr := clientIP(r)

		if ok, _ := buckets.Allow(addr); !ok {
			log.Warn("mcp request throttled before authentication", slog.String("remote", r.RemoteAddr))
			w.Header().Set("Retry-After", "1")
			http.Error(w, "too many requests", http.StatusTooManyRequests)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// throttle bounds how often one account may call.
//
// ask_coach reaches a paid model on every invocation, and an agent in a retry
// loop is not hypothetical — the bill for one arrives before anyone notices.
// This runs after authenticate so the budget belongs to a known account: an
// unauthenticated caller can never consume an authenticated one's allowance.
func throttle(cfg Config, log *slog.Logger, next http.Handler) http.Handler {
	perMinute := cfg.RequestsPerMinute
	if perMinute <= 0 {
		perMinute = defaultRequestsPerMinute
	}
	buckets := ratelimit.New(perMinute)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, ok := userFrom(r.Context())
		if !ok {
			// Unreachable: authenticate runs first and sets the user.
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}

		if allowed, _ := buckets.Allow(user.ID.String()); !allowed {
			log.Warn("mcp request throttled",
				slog.String("remote", r.RemoteAddr),
				slog.String("user_id", user.ID.String()))
			w.Header().Set("Retry-After", "1")
			http.Error(w, "too many requests", http.StatusTooManyRequests)
			return
		}
		next.ServeHTTP(w, r)
	})
}

type userKey struct{}

func userFrom(ctx context.Context) (users.User, bool) {
	u, ok := ctx.Value(userKey{}).(users.User)
	return u, ok
}

// scopeKey rides beside userKey rather than being folded into it, so the
// existing userFrom callers are untouched by scopes existing.
type scopeKey struct{}

func scopeFrom(ctx context.Context) string {
	s, _ := ctx.Value(scopeKey{}).(string)
	return s
}

// challengeHeader is the WWW-Authenticate value every 401 from this endpoint
// carries.
//
// One constant string for every failure — absent, malformed, unknown, revoked
// and expired alike. RFC 6750 permits adding error="invalid_token" or
// error="expired_token", and clients would accept it; it must not be used,
// because an expired-versus-unknown distinction confirms that a guessed token
// once existed. There is a test pinning the byte equality.
//
// With Origins set the resource_metadata pointer depends on the request's
// host, but it is still one string per host for every failure, and always a
// configured one.
func challengeHeader(cfg Config, r *http.Request) string {
	metadataURL := cfg.ResourceMetadataURL
	if cfg.Origins != nil {
		metadataURL = cfg.Origins.ResourceMetadataURLFor(r.Host)
	}
	if metadataURL == "" {
		return `Bearer realm="north-mcp"`
	}
	return `Bearer realm="north-mcp", resource_metadata="` + metadataURL + `"`
}

// authenticate resolves the bearer token to an account and puts it on the
// request context for everything downstream.
func authenticate(cfg Config, log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		challenge := challengeHeader(cfg, r)

		token, ok := bearer(r)
		if !ok {
			unauthorized(w, log, r, challenge)
			return
		}

		// One call, whichever interface the configured authenticator satisfies.
		// A ScopedAuthenticator reports the scope alongside the account; a
		// plain one reports no scope, which writesAllowed reads as full access.
		var (
			user     users.User
			scope    string
			resource string
			err      error
		)
		if bound, ok := cfg.Auth.(BoundAuthenticator); ok && cfg.Origins != nil {
			user, scope, resource, err = bound.AuthenticateBound(r.Context(), token)
		} else if scoped, ok := cfg.Auth.(ScopedAuthenticator); ok {
			user, scope, err = scoped.AuthenticateScoped(r.Context(), token)
		} else {
			user, err = cfg.Auth.Authenticate(r.Context(), token)
		}
		if err != nil {
			if apperr.Is(err, apperr.ErrUnauthenticated) || apperr.Is(err, apperr.ErrNotFound) {
				unauthorized(w, log, r, challenge)
				return
			}
			// A lookup that failed for any other reason is North's problem, not
			// the caller's. The detail goes to the operator: naming the cause in
			// the response told an unauthenticated-enough client how the server
			// is configured, in exchange for nothing.
			log.Error("mcp cannot resolve its caller", slog.Any("error", err))
			http.Error(w, "server misconfigured", http.StatusInternalServerError)
			return
		}

		// The same 401 as an unknown token, so a caller cannot tell "real
		// token, wrong origin" from "no such token". The operator can.
		if want, ok := audienceAllows(cfg.Origins, r.Host, resource); !ok {
			log.Info("mcp token presented at another origin than it was issued for",
				slog.String("grant_resource", resource),
				slog.String("request_resource", want))
			unauthorized(w, log, r, challenge)
			return
		}

		ctx := context.WithValue(r.Context(), userKey{}, user)
		ctx = context.WithValue(ctx, scopeKey{}, scope)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func unauthorized(w http.ResponseWriter, log *slog.Logger, r *http.Request, challenge string) {
	log.Warn("mcp request rejected", slog.String("remote", r.RemoteAddr))
	w.Header().Set("WWW-Authenticate", challenge)
	http.Error(w, "unauthorized", http.StatusUnauthorized)
}

func bearer(r *http.Request) (string, bool) {
	header := r.Header.Get("Authorization")
	if header == "" {
		return "", false
	}
	token, found := strings.CutPrefix(header, "Bearer ")
	if !found {
		return "", false
	}
	token = strings.TrimSpace(token)
	return token, token != ""
}
