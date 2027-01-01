// Package config handles application configuration loading from environment variables and config files.
package config

import (
	"crypto/ecdsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/NorthAIProject/north-client/internal/ai"
	"github.com/NorthAIProject/north-client/internal/ai/providers"
	"github.com/NorthAIProject/north-client/internal/quota"
	"github.com/NorthAIProject/north-client/internal/shared/middleware"
	"github.com/NorthAIProject/north-client/internal/shared/secret"
	"github.com/NorthAIProject/north-client/internal/users"
)

// Config is the complete configuration of a North process. It is loaded once at
// startup and passed explicitly to whatever needs it. There is deliberately no
// package-level instance: a global would let any package reach configuration it
// has no business reading.
type Config struct {
	Env      Environment
	Port     int
	BaseURL  string
	LogLevel string

	// PublicOrigins are the extra public origins this deployment answers MCP
	// OAuth on, comma separated in PUBLIC_ORIGINS, each a bare scheme://host.
	//
	// BaseURL is always one of them whether or not it is listed, so empty — the
	// default — means BaseURL alone and nothing changes. A request whose Host is
	// one of these gets discovery documents, an issuer and a resource for that
	// origin; any other Host gets BaseURL's. It is a strict allow-list, because
	// the Host header is chosen by whoever sends the request.
	PublicOrigins []string

	// MCPConnectorURL is the MCP URL the settings page tells a person to paste
	// into their agent (MCP_CONNECTOR_URL). Defaults to BASE_URL + "/mcp".
	//
	// Its own value so that moving BASE_URL does not silently move what people
	// are told to paste, and so it can point at another public origin once
	// that origin is live. It must be "/mcp" at BASE_URL or at one of
	// PublicOrigins: anything else would advertise a URL whose OAuth discovery
	// documents describe a different resource.
	MCPConnectorURL string

	// TrustedProxies are the networks whose X-Forwarded-For may be believed.
	//
	// Empty by default, and that default is the safe one: with nothing set,
	// every rate limiter keys on the address it can actually see. Behind an
	// ingress that address is the proxy, so leaving this unset in a cluster
	// silently collapses every limiter into one shared bucket — set it to the
	// pod network CIDR there. See middleware.TrustedProxies.IPExtractor.
	TrustedProxies middleware.TrustedProxies

	// OperatorUserIDs are the accounts that review reported content at
	// /app/ops/moderation and get a push for every new report. Not a secret.
	OperatorUserIDs []uuid.UUID

	// AuthAttemptsPerEmailPerMinute bounds sign-in, sign-up and password-reset
	// attempts against one account from every address at once.
	AuthAttemptsPerEmailPerMinute int

	// AuthAttemptsPerAddressPerMinute bounds the same attempts from one
	// address against every account at once.
	AuthAttemptsPerAddressPerMinute int

	DatabaseURL string

	// News is the breaking-news ticker's source: the cluster's shared feed
	// aggregator plus the curated feed list. Empty base URL disables the
	// ticker everywhere (no sweep, no strip, settings page says so).
	News NewsConfig

	// MetricsSecret guards the /internal/metrics endpoint used by the
	// portfolio dashboard at facorreia.com/apps. Empty disables the route.
	MetricsSecret string

	SessionLifetime time.Duration

	// AutoMigrate controls whether a process applies pending goose migrations
	// as it starts. True is right everywhere a single process owns the
	// database — local development, docker compose, `task dev`.
	//
	// It is false in Kubernetes, where the web and worker Deployments would
	// otherwise race goose against each other on every rollout. There the
	// migration runs once, as `main migrate`, in the web release's PreSync hook,
	// and the worker waits for it before taking a job.
	AutoMigrate bool

	// FirstWeekEnabled (FIRST_WEEK_ENABLED) lets onboarding start a new
	// person's first week. Off by default until the daily loop is proven; weeks
	// already running carry on either way.
	FirstWeekEnabled bool

	// ProgressBodyFatPhotos (PROGRESS_BODY_FAT_PHOTOS) lets progress-check
	// photos be read for a body fat range. Off until the live accuracy test in
	// internal/progresschecks has passed on the production model.
	ProgressBodyFatPhotos bool

	// SMTP delivers transactional email. Optional, like the credentials below
	// it: without a host the password reset journey turns itself off rather
	// than pretending to send.
	SMTP SMTPConfig

	// Google OAuth (optional). Empty credentials disable the feature.
	GoogleClientID     string
	GoogleClientSecret string
	GoogleIOSClientID  string
	AppleBundleID      string
	AppleTeamID        string

	// Strava credentials are optional, like Google's: without them the
	// integration reports itself unavailable rather than failing the boot,
	// so a developer with no Strava app can still run everything else.
	StravaClientID     string
	StravaClientSecret string

	// Twilio Verify texts the codes that prove a phone number is somebody's.
	// Optional: without it production offers no phone number at all, and
	// development uses a stand-in that accepts 000000.
	Twilio TwilioConfig

	// Facebook is the Meta app behind "Connect Facebook" on the Friends page.
	// Optional, like Strava's: both empty hides the feature everywhere.
	FacebookAppID     string
	FacebookAppSecret string

	// WebAuthn relying party. RPID defaults to the host of BaseURL when empty.
	WebAuthnRPID        string
	WebAuthnDisplayName string
	// WebAuthnRPOrigins are the page origins a passkey ceremony may come from.
	// Empty means BaseURL alone, which is right whenever the web app shares the
	// API's origin; a web app on another origin (local dev) lists its own.
	WebAuthnRPOrigins []string

	Telegram TelegramConfig

	// Push signs Web Push requests. Optional: without a key pair the settings
	// page offers no button and nudges stay in the bell and on Telegram.
	Push PushConfig
	APNs APNsConfig

	AI         AIConfig
	Storage    StorageConfig
	Embedding  EmbeddingConfig
	Encryption EncryptionConfig
	PostHog    PostHogConfig
	Quota      QuotaConfig
	QuotaPro   QuotaConfig

	// MCPListenAddr is where cmd/mcp-server listens. It defaults to the
	// loopback interface rather than all of them: the MCP surface authenticates
	// with one static token for one account, so binding it wide by accident is
	// the mistake worth making impossible by default.
	MCPListenAddr string

	// MCPAllowedOrigins are browser origins permitted to reach /mcp, comma
	// separated in MCP_ALLOWED_ORIGINS.
	//
	// Empty by default, which rejects every browser: a real MCP client sends no
	// Origin header at all, so the only thing an Origin identifies is a web
	// page — and a web page reaching a loopback server is the DNS-rebinding
	// case, not a user.
	MCPAllowedOrigins []string

	// MCPRequestsPerMinute bounds the single token's call rate. Zero uses the
	// package default. ask_coach spends money on every call.
	MCPRequestsPerMinute int

	// MetricsListenAddr is where Prometheus scrapes. Loopback by default, and
	// empty turns the listener off entirely.
	//
	// Deliberately its own listener rather than a route on the public router:
	// request rates, model spend and job failure counts describe the business
	// to anyone who asks for them. /healthz is public because it answers one
	// bit; this answers rather more.
	MetricsListenAddr string

	// PprofListenAddr serves Go's runtime profiles for flame graphs; see
	// internal/shared/profiling. Loopback by default, reached with a
	// port-forward, and empty turns it off. Never public: a CPU profile costs
	// the process the seconds it records, and a heap dump describes it.
	PprofListenAddr string

	// Transcription points at the speech-to-text service. Empty switches voice
	// off, and both surfaces say so.
	Transcription TranscriptionConfig
}

// TranscriptionConfig points at a service speaking OpenAI's
// /v1/audio/transcriptions shape.
//
// Its own group rather than a member of AIConfig, deliberately: this is not a
// chat provider and must never end up in a chain. A chat model handed a
// recording answers the prompt instead of the audio, and its answer is then
// stored as the user's own words.
type TranscriptionConfig struct {
	// BaseURL is the API root including the version segment. Empty means voice
	// is off: both surfaces refuse in words and every typed path is untouched.
	BaseURL string

	// APIKey is empty for the cluster's own service, which sits behind a
	// NetworkPolicy rather than a credential.
	APIKey string

	// Model handles every language that is not English.
	Model string

	// EnglishModel is an English-only model, which is smaller and better at
	// English than a multilingual one of the same size. Empty means Model
	// answers everything.
	EnglishModel string
}

// Enabled reports whether there is anywhere to send a recording.
func (c TranscriptionConfig) Enabled() bool { return strings.TrimSpace(c.BaseURL) != "" }

// AIConfig selects and configures the AI providers. Provider names must match a
// client registered in internal/ai.
type AIConfig struct {
	// ConsentRequired refuses model calls for anyone who has not agreed to AI
	// data sharing. Off until the clients that ask the question have shipped.
	ConsentRequired bool

	// Chain is the ordered preference list of providers. The first one whose
	// credentials are present and which answers a request wins; the rest are
	// there for when it refuses.
	Chain []string

	// FreeChain is the equivalent for users on the free tier, so the cheap and
	// self-hosted backends carry them by default.
	FreeChain []string

	// Variants are the chain entries written as "provider=model": the same
	// backend as their base provider, pinned to a different model.
	//
	// They exist because a chain entry names a provider and a provider carries
	// exactly one model, which leaves "OpenRouter on Sonnet, then OpenRouter on
	// a free model" inexpressible. Derived from Chain and FreeChain during
	// Load; ProviderOptions turns each one into its own registered client.
	Variants []ProviderVariant

	// Model overrides the head provider's default model. Empty means each
	// provider uses its own configured model.
	Model     string
	FastModel string

	GeminiAPIKey string
	GeminiModel  string

	// UploadProvider handles work that needs a file upload API — form video
	// analysis. Not part of a chain: the OpenAI-dialect backends have no upload
	// endpoint, so there is nothing useful to fall back to.
	UploadProvider string

	OpenRouter OpenAICompatConfig
	NVIDIA     OpenAICompatConfig
	XAI        OpenAICompatConfig
	Hermes     OpenAICompatConfig

	Anthropic AnthropicConfig

	// OpenRouter's attribution headers. Its convention, not the dialect's.
	OpenRouterSiteURL  string
	OpenRouterSiteName string

	// OpenRouterFreeAPIKey funds the free floor — the tail of every chain,
	// reached by users with no key of their own and by deployments with no key
	// at all. Optional: unset, the free variants inherit OpenRouter's ordinary
	// key.
	//
	// It is separate so North's own floor can sit on a different account from
	// an operator's paid credit, and because a key handed to every user needs a
	// spend ceiling. That ceiling is enforced in Load: with this set, every
	// OpenRouter variant must name a ":free" model.
	OpenRouterFreeAPIKey string
}

// AnthropicConfig is Khepri's own Claude key, called over the native Messages
// API rather than through OpenRouter.
//
// It sits in front of the existing chain without replacing it. First is the
// switch: with it off, or with no key, the chains are exactly what
// AI_PROVIDER_CHAIN and AI_PROVIDER_CHAIN_FREE say, so turning it off is the
// whole of a rollback.
type AnthropicConfig struct {
	APIKey string
	Model  string

	// Effort is output_config.effort: low, medium, high, xhigh or max. Empty
	// leaves the model's default.
	Effort string

	// Thinking is adaptive or disabled.
	Thinking string

	// First puts anthropic at the head of the chain, ahead of whatever
	// AI_PROVIDER_CHAIN names. Needs APIKey to do anything.
	First bool

	// Scope is "all", which puts it at the head of the free chain too, or
	// "paid", which leaves free users on the chain they have.
	Scope string

	// WebSearchMaxUses lets the coach search the web through Anthropic, at
	// most this many times in one request. Zero is off, and the default: a
	// search is billed apart from tokens, at many times the price of the
	// turn that runs it.
	WebSearchMaxUses int
}

// Leads reports whether anthropic goes in front of the chains.
func (c AnthropicConfig) Leads() bool { return c.First && c.APIKey != "" }

// ProviderVariant is one chain entry of the form "provider=model".
//
// Entry is also the registry key. A variant registers under the exact string
// that named it, so Registry.Resolve finds it without a lookup table and the
// chain, the logs, and the registry all say the same thing.
type ProviderVariant struct {
	Entry string
	Base  string
	Model string
}

// EmbeddingConfig turns on semantic retrieval.
//
// Off unless Provider and Model are both set, and that default is deliberate:
// with no embeddings configured North retrieves by full text alone, which is
// what it did before and is a complete feature rather than a degraded one.
type EmbeddingConfig struct {
	// Provider names a registered OpenAI-dialect client that serves
	// /embeddings. NVIDIA NIM does; OpenRouter and xAI do not.
	Provider string

	Model string

	// Dimensions must match both the model and the vector column in
	// migrations/20260808192429_create_chunk_embeddings.sql. Checked at
	// startup, because the alternative is finding out mid-reindex.
	Dimensions int
}

// Enabled reports whether semantic retrieval is configured.
func (e EmbeddingConfig) Enabled() bool {
	return e.Provider != "" && e.Model != "" && e.Dimensions > 0
}

// EncryptionConfig holds the keys that seal user-supplied secrets at rest.
//
// Off unless ENCRYPTION_KEY is set, and that default is deliberate: a
// deployment with no key runs everything except the features that would have
// to store somebody's credential, which report themselves unavailable rather
// than storing it in the clear.
//
// The first key seals; the rest only open. See internal/shared/secret.
type EncryptionConfig struct {
	Keys []secret.Key
}

// Enabled reports whether secrets can be stored.
func (e EncryptionConfig) Enabled() bool { return len(e.Keys) > 0 }

// Sealer builds the encryptor these keys describe, or nil when none are
// configured.
//
// (nil, nil) is a supported result and the callers depend on it: a deployment
// without a key runs everything else, and the features that would have to store
// somebody's credential report themselves unavailable instead. An error here
// means keys were supplied and are unusable, which Load has already rejected —
// so a caller that sees one should refuse to start rather than continue without
// encryption it was told to use.
func (e EncryptionConfig) Sealer() (*secret.Sealer, error) {
	if !e.Enabled() {
		return nil, nil
	}
	return secret.NewSealer(e.Keys...)
}

// PostHogConfig reports the coach's LLM calls to PostHog's AI Observability.
//
// Optional, like Strava and Google: an empty APIKey in production just means
// no events. Unlike them, an empty APIKey in development fails the boot —
// see cmd/api/main.go — because a missing analytics key is a silent gap that
// only shows up as an empty dashboard, and every other optional integration
// here at least reports its own absence somewhere a person will see it.
type PostHogConfig struct {
	APIKey string
	Host   string
}

// SMTPConfig points at a mail submission endpoint.
//
// SMTP rather than a provider SDK because every transactional provider speaks
// it, so switching from one to another is an environment change rather than a
// code change — and it keeps a dependency out of go.mod for something the
// standard library already does.
type SMTPConfig struct {
	Host string
	Port int

	// Username and Password may be empty for a relay that authenticates by IP.
	// Hosted providers all want them.
	Username string
	Password string

	// From must be an address the provider has been configured to send for.
	// They reject anything else, so this is not free-form.
	From     string
	FromName string
}

// Enabled reports whether mail can actually be delivered.
//
// Host and From are the two that cannot be guessed. Everything else has a
// working default or is genuinely optional.
func (c SMTPConfig) Enabled() bool {
	return c.Host != "" && c.From != ""
}

// QuotaConfig bounds how often one account may take an action that costs money
// or real work. Every value is per hour.
//
// Zero means "use the package default" rather than "forbid", so an operator who
// mistypes a variable name gets the shipped bound rather than a feature that
// refuses everything. Deliberately not a map keyed by action name: an
// unrecognised key in an env var would be silent, and a misspelled limit that
// looks configured is worse than one that plainly is not.
//
// The same shape serves both tiers. Config.Quota holds the fallback, which is
// what free accounts and anything without a tier of its own get; Config.QuotaPro
// holds the paid ceilings. The variables an operator already sets are the
// fallback, so introducing a paid tier changed nobody's existing limits.
//
// Only the counts differ between tiers, never the window — see quota.NewLimits
// for why a per-tier window would hand a user a fresh budget for upgrading.
type QuotaConfig struct {
	CoachMessages     int
	DocumentUploads   int
	DocumentReindexes int
	ReportGenerations int
	MediaAnalyses     int
	AccountExports    int

	// QuickCaptures bounds the parse, which is a model call. The commit that
	// follows costs a transaction and is deliberately unguarded: refusing it
	// after somebody has already paid for the parse is the worst possible
	// place to stop them.
	QuickCaptures int

	// VoiceCaptures bounds transcription, which is a second model call before
	// the parse. Lower than QuickCaptures on purpose: a held button is the
	// easiest thing in the product to trigger by accident, and a pocket can
	// hold one for an hour.
	VoiceCaptures int

	// PlanImports bounds reading a plan out of a file. Only a document or a
	// photo costs a model call — a spreadsheet is read by code — but every
	// upload is counted, so the bound does not depend on which file arrives.
	PlanImports int

	// ProgressEstimates bounds reading measurements off progress-check photos.
	// Each is a vision call on up to six photos, and a person checks weekly at
	// most, so a handful an hour covers retakes.
	ProgressEstimates int

	// MealScans bounds reading a plate off a photo on the nutrition page. Each
	// is one vision call; three meals and a few retakes fit in an hour.
	MealScans int

	// MealPlanGenerations bounds building a meal plan with the coach. Each is
	// up to three model calls per provider carrying the whole food catalog,
	// the most expensive request in nutrition.
	MealPlanGenerations int

	// CheckInReplies bounds the coach's note under a saved check-in. A stored
	// note is free; only a changed check-in writes a new one, so this is an
	// abuse stop on editing in a loop, not a product limit.
	CheckInReplies int
}

// Limits renders the config as the per-action budgets the quota package wants.
// The window is left at zero so quota.NewLimits applies its own default and
// stays the single owner of that decision.
func (q QuotaConfig) Limits() map[quota.Action]quota.Limit {
	return map[quota.Action]quota.Limit{
		quota.CoachMessage:     {PerWindow: q.CoachMessages},
		quota.DocumentUpload:   {PerWindow: q.DocumentUploads},
		quota.DocumentReindex:  {PerWindow: q.DocumentReindexes},
		quota.ReportGenerate:   {PerWindow: q.ReportGenerations},
		quota.MediaAnalysis:    {PerWindow: q.MediaAnalyses},
		quota.AccountExport:    {PerWindow: q.AccountExports},
		quota.QuickCapture:     {PerWindow: q.QuickCaptures},
		quota.VoiceCapture:     {PerWindow: q.VoiceCaptures},
		quota.PlanImport:       {PerWindow: q.PlanImports},
		quota.ProgressEstimate: {PerWindow: q.ProgressEstimates},
		quota.MealPlanGenerate: {PerWindow: q.MealPlanGenerations},
		quota.MealScan:         {PerWindow: q.MealScans},
		quota.CheckInReply:     {PerWindow: q.CheckInReplies},
	}
}

// QuotaLimits maps tiers to their budgets, ready for quota.NewService.
//
// Only the free tier gets an entry of its own, for the same reason ChainSet
// does it that way: anything else — "pro" today, whatever billing invents
// later — falls back rather than resolving to no budget at all.
func (c *Config) QuotaLimits() quota.Limits {
	return quota.NewLimits(c.Quota.Limits(), map[string]map[quota.Action]quota.Limit{
		string(users.TierPro): c.QuotaPro.Limits(),
	})
}

// TelegramConfig configures the Telegram messaging adapter.
//
// Optional, like Google's and Strava's credentials: without a token the
// adapter is not built at all, so a developer with no bot still runs
// everything else.
type TelegramConfig struct {
	// BotToken is the credential from @BotFather. Empty disables messaging.
	BotToken string

	// WebhookSecret selects how updates arrive, because the two modes need
	// different things from the environment and only one can run per bot.
	//
	// Set, North serves a webhook — the production shape, and it requires a
	// public HTTPS URL. Empty, North long-polls instead, which needs nothing
	// but an outbound connection and is therefore the only mode that works on
	// localhost. Making the mode follow from the secret rather than from a
	// third variable means there is no combination that configures a webhook
	// with no secret, which would be an open endpoint.
	WebhookSecret string

	// BotUsername is shown in Settings so a person can find the bot. Cosmetic;
	// nothing authenticates against it.
	BotUsername string
}

// TwilioConfig is one Twilio Verify service. All three are needed; the
// service holds the code length, expiry and the message template.
type TwilioConfig struct {
	AccountSID       string
	AuthToken        string
	VerifyServiceSID string
}

// Enabled reports whether codes can really be texted.
func (c TwilioConfig) Enabled() bool {
	return c.AccountSID != "" && c.AuthToken != "" && c.VerifyServiceSID != ""
}

// Enabled reports whether the messaging adapter should be built.
func (c TelegramConfig) Enabled() bool { return c.BotToken != "" }

// UsesWebhook reports which inbound edge to run.
func (c TelegramConfig) UsesWebhook() bool { return c.WebhookSecret != "" }

// PushConfig is the VAPID key pair that identifies this deployment to the
// browsers' push services.
//
// Generated once with `main vapid-keygen`. The public key is embedded in the
// page and stored by every browser that subscribes, so replacing it silently
// orphans every existing subscription — treat the pair like a signing key,
// not like a password that is rotated on a schedule.
type PushConfig struct {
	VAPIDPublicKey  string
	VAPIDPrivateKey string

	// Subject is how a push service operator reaches whoever runs this
	// server: a mailto: address or an https URL. Defaults to BASE_URL.
	Subject string
}

// Enabled reports whether push can be sent at all.
func (c PushConfig) Enabled() bool {
	return c.VAPIDPublicKey != "" && c.VAPIDPrivateKey != ""
}

// APNsConfig is the token-based key that lets this server send to the iOS
// app through Apple's push service.
//
// The key is the .p8 file from the Apple Developer account, pasted whole as
// PEM. One key signs for every app on the team, so Topics is the allow-list of
// bundle identifiers a device may register under: the App Store build and the
// TestFlight beta, which installs beside it with its own identifier.
type APNsConfig struct {
	KeyID      string
	TeamID     string
	PrivateKey string
	Topics     []string
}

// Enabled reports whether APNs can be sent at all.
func (c APNsConfig) Enabled() bool {
	return c.KeyID != "" && c.TeamID != "" && c.PrivateKey != "" && len(c.Topics) > 0
}

// OpenAICompatConfig configures one backend speaking the OpenAI chat dialect.
type OpenAICompatConfig struct {
	APIKey  string
	BaseURL string
	Model   string
}

// StorageConfig describes an S3-compatible bucket. The same shape serves MinIO
// in development, S3, and Cloudflare R2.
type StorageConfig struct {
	Endpoint     string
	Region       string
	Bucket       string
	AccessKey    string
	SecretKey    string
	UsePathStyle bool
}

// Environment distinguishes development from production behaviour: asset
// caching, cookie flags, and log formatting all key off it.
type Environment string

const (
	EnvDevelopment Environment = "development"
	EnvProduction  Environment = "production"
)

// IsProduction reports whether the process is running in production. Anything
// that is not explicitly "production" is treated as development, so a missing
// or misspelled value fails safe towards the noisier, less trusting mode.
func (e Environment) IsProduction() bool { return e == EnvProduction }

// Load reads configuration from the environment and validates it.
//
// It fails fast: a process that starts with a missing database URL only to
// panic on the first request is harder to diagnose than one that refuses to
// start. All problems are collected and reported together so a fresh checkout
// does not require a dozen restart cycles to configure.
func Load() (*Config, error) {
	raw, vars, err := readEnviron()
	if err != nil {
		return nil, err
	}

	var problems []string

	require := func(key, value string) string {
		v := strings.TrimSpace(value)
		if v == "" {
			problems = append(problems, fmt.Sprintf("%s is required", key))
		}
		return v
	}

	cfg := &Config{
		Env:      Environment(optional(raw.GoEnv, string(EnvDevelopment))),
		BaseURL:  optional(raw.BaseURL, "http://localhost:8090"),
		LogLevel: optional(raw.LogLevel, "info"),

		PublicOrigins: publicOrigins(raw.PublicOrigins, &problems),

		DatabaseURL:   require("DATABASE_URL", raw.DatabaseURL),
		MetricsSecret: optional(raw.MetricsSecret, ""),

		// Named for the wire format's provider, matching Norviq's variables so
		// one grep finds every app pointed at the same service.
		News: NewsConfig{
			FeedsBaseURL: strings.TrimSpace(raw.FeedsBaseURL),
			CuratedFeeds: splitList(raw.NewsTickerFeeds),
		},

		SMTP: SMTPConfig{
			Host:     strings.TrimSpace(raw.SMTPHost),
			Username: strings.TrimSpace(raw.SMTPUsername),
			Password: raw.SMTPPassword,
			From:     strings.TrimSpace(raw.SMTPFrom),
			FromName: optional(raw.SMTPFromName, "Rumosol"),
		},

		GoogleClientID:     strings.TrimSpace(raw.GoogleClientID),
		GoogleClientSecret: strings.TrimSpace(raw.GoogleClientSecret),
		GoogleIOSClientID:  strings.TrimSpace(raw.GoogleIOSClientID),
		AppleBundleID:      strings.TrimSpace(raw.AppleBundleID),
		AppleTeamID:        strings.TrimSpace(raw.AppleTeamID),

		StravaClientID:     strings.TrimSpace(raw.StravaClientID),
		StravaClientSecret: strings.TrimSpace(raw.StravaClientSecret),

		Twilio: TwilioConfig{
			AccountSID:       strings.TrimSpace(raw.TwilioAccountSID),
			AuthToken:        strings.TrimSpace(raw.TwilioAuthToken),
			VerifyServiceSID: strings.TrimSpace(raw.TwilioVerifyServiceSID),
		},

		FacebookAppID:     strings.TrimSpace(raw.FacebookAppID),
		FacebookAppSecret: strings.TrimSpace(raw.FacebookAppSecret),

		MCPListenAddr:     optional(raw.MCPListenAddr, "127.0.0.1:8093"),
		MetricsListenAddr: optional(raw.MetricsListenAddr, "127.0.0.1:9090"),
		PprofListenAddr:   optional(raw.PprofListenAddr, "127.0.0.1:6060"),

		// Named for the wire format rather than the vendor, matching Norviq's
		// variables so one grep finds every app pointed at the same service.
		Transcription: TranscriptionConfig{
			BaseURL:      optional(raw.TranscribeProviderOpenAIBaseURL, ""),
			APIKey:       optional(raw.TranscribeProviderOpenAIAPIKey, ""),
			Model:        optional(raw.TranscribeProviderOpenAIModel, ""),
			EnglishModel: optional(raw.TranscribeProviderOpenAIModelEN, ""),
		},

		Embedding: EmbeddingConfig{
			Provider: optional(raw.EmbeddingProvider, ""),
			Model:    optional(raw.EmbeddingModel, ""),
		},
		MCPAllowedOrigins: commaList(raw.MCPAllowedOrigins),

		WebAuthnRPID:        optional(raw.WebAuthnRPID, ""),
		WebAuthnDisplayName: optional(raw.WebAuthnRPDisplayName, "Rumosol"),
		WebAuthnRPOrigins:   splitList(raw.WebAuthnRPOrigins),

		Telegram: TelegramConfig{
			BotToken:      strings.TrimSpace(raw.TelegramBotToken),
			WebhookSecret: strings.TrimSpace(raw.TelegramWebhookSecret),
			BotUsername:   strings.TrimPrefix(strings.TrimSpace(raw.TelegramBotUsername), "@"),
		},

		Push: PushConfig{
			VAPIDPublicKey:  strings.TrimSpace(raw.VAPIDPublicKey),
			VAPIDPrivateKey: strings.TrimSpace(raw.VAPIDPrivateKey),
			Subject:         strings.TrimSpace(raw.VAPIDSubject),
		},

		APNs: APNsConfig{
			KeyID:  strings.TrimSpace(raw.APNsKeyID),
			TeamID: strings.TrimSpace(raw.APNsTeamID),
			// A .env file cannot hold the .p8's newlines, so the escaped form is
			// accepted too.
			PrivateKey: strings.ReplaceAll(strings.TrimSpace(raw.APNsPrivateKey), `\n`, "\n"),
			Topics:     splitList(raw.APNsTopics),
		},

		AI: AIConfig{
			Chain:     providerChain(raw.AIProviderChain),
			FreeChain: providerChain(raw.AIProviderChainFree),

			// Both default to empty, meaning "whatever model the provider that
			// answers is configured with". A concrete default here would name a
			// model from one vendor and fail against every other.
			Model:     optional(raw.AIModel, ""),
			FastModel: optional(raw.AIFastModel, ""),

			GeminiAPIKey: raw.GeminiAPIKey,
			GeminiModel:  optional(raw.GeminiModel, "gemini-2.5-pro"),

			UploadProvider: optional(raw.AIUploadProvider, "gemini"),

			Anthropic: AnthropicConfig{
				APIKey:   strings.TrimSpace(raw.AnthropicAPIKey),
				Model:    optional(raw.AnthropicModel, "claude-haiku-5-5"),
				Effort:   optional(raw.AnthropicEffort, ""),
				Thinking: optional(raw.AnthropicThinking, "adaptive"),
				Scope:    optional(raw.AnthropicScope, "all"),
			},

			OpenRouter: OpenAICompatConfig{
				APIKey:  raw.OpenRouterAPIKey,
				BaseURL: optional(raw.OpenRouterBaseURL, "https://openrouter.ai/api/v1"),
				Model:   optional(raw.OpenRouterModel, "anthropic/claude-sonnet-4.5"),
			},
			NVIDIA: OpenAICompatConfig{
				APIKey:  raw.NVIDIAAPIKey,
				BaseURL: optional(raw.NVIDIABaseURL, "https://integrate.api.nvidia.com/v1"),
				Model:   optional(raw.NVIDIAModel, "meta/llama-3.3-70b-instruct"),
			},
			XAI: OpenAICompatConfig{
				APIKey:  raw.XAIAPIKey,
				BaseURL: optional(raw.XAIBaseURL, "https://api.x.ai/v1"),
				Model:   optional(raw.XAIModel, "grok-4.5"),
			},
			Hermes: OpenAICompatConfig{
				APIKey: raw.HermesAPIKey,
				// No default: Hermes is self-hosted and has no public address.
				BaseURL: raw.HermesBaseURL,
				Model:   optional(raw.HermesModel, "hermes-3"),
			},

			OpenRouterSiteURL:  raw.OpenRouterSiteURL,
			OpenRouterSiteName: optional(raw.OpenRouterSiteName, "Rumosol"),

			OpenRouterFreeAPIKey: strings.TrimSpace(raw.OpenRouterFreeAPIKey),
		},

		Storage: StorageConfig{
			Endpoint:  optional(raw.StorageEndpoint, "http://localhost:9000"),
			Region:    optional(raw.StorageRegion, "us-east-1"),
			Bucket:    optional(raw.StorageBucket, "north-media"),
			AccessKey: raw.StorageAccessKey,
			SecretKey: raw.StorageSecretKey,
		},

		PostHog: PostHogConfig{
			APIKey: raw.PostHogAPIKey,
			Host:   optional(raw.PostHogHost, "https://us.i.posthog.com"),
		},
	}

	port, err := intValue("PORT", raw.Port, 8090)
	if err != nil {
		problems = append(problems, err.Error())
	}
	cfg.Port = port

	mcpRate, err := intValue("MCP_REQUESTS_PER_MINUTE", raw.MCPRequestsPerMinute, 0)
	if err != nil {
		problems = append(problems, err.Error())
	}
	cfg.MCPRequestsPerMinute = mcpRate

	// Zero means the auth package's own default, the same contract
	// MCP_REQUESTS_PER_MINUTE has: the number belongs beside the code that
	// enforces it, not here.
	authEmailRate, err := intValue("AUTH_ATTEMPTS_PER_EMAIL_PER_MINUTE", raw.AuthAttemptsPerEmailPerMinute, 0)
	if err != nil {
		problems = append(problems, err.Error())
	}
	cfg.AuthAttemptsPerEmailPerMinute = authEmailRate

	authAddressRate, err := intValue("AUTH_ATTEMPTS_PER_IP_PER_MINUTE", raw.AuthAttemptsPerIPPerMinute, 0)
	if err != nil {
		problems = append(problems, err.Error())
	}
	cfg.AuthAttemptsPerAddressPerMinute = authAddressRate

	// A malformed CIDR is a boot failure rather than a warning. Silently
	// believing nobody would leave every limiter keyed on the ingress address,
	// which is the exact failure this setting exists to prevent.
	trusted, err := middleware.ParseTrustedProxies(raw.TrustedProxies)
	if err != nil {
		problems = append(problems, err.Error())
	}
	cfg.TrustedProxies = trusted

	operators, err := parseOperators(raw.OperatorUserIDs)
	if err != nil {
		problems = append(problems, err.Error())
	}
	cfg.OperatorUserIDs = operators

	// Per hour, not per minute: these are human actions with bursty shapes, and
	// three coach messages in a row is somebody thinking out loud rather than
	// somebody abusing the service.
	for _, q := range []struct {
		key   string
		def   int
		field *int
	}{
		{"QUOTA_COACH_MESSAGES_PER_HOUR", 30, &cfg.Quota.CoachMessages},
		{"QUOTA_DOCUMENT_UPLOADS_PER_HOUR", 60, &cfg.Quota.DocumentUploads},
		{"QUOTA_DOCUMENT_REINDEX_PER_HOUR", 10, &cfg.Quota.DocumentReindexes},
		{"QUOTA_REPORT_GENERATIONS_PER_HOUR", 10, &cfg.Quota.ReportGenerations},
		{"QUOTA_MEDIA_ANALYSES_PER_HOUR", 5, &cfg.Quota.MediaAnalyses},
		{"QUOTA_QUICK_CAPTURES_PER_HOUR", 60, &cfg.Quota.QuickCaptures},
		{"QUOTA_VOICE_CAPTURES_PER_HOUR", 40, &cfg.Quota.VoiceCaptures},
		{"QUOTA_PLAN_IMPORTS_PER_HOUR", 20, &cfg.Quota.PlanImports},
		{"QUOTA_PROGRESS_ESTIMATES_PER_HOUR", 10, &cfg.Quota.ProgressEstimates},
		{"QUOTA_MEAL_SCANS_PER_HOUR", 10, &cfg.Quota.MealScans},
		{"QUOTA_MEAL_PLAN_GENERATIONS_PER_HOUR", 10, &cfg.Quota.MealPlanGenerations},
		{"QUOTA_CHECK_IN_REPLIES_PER_HOUR", 10, &cfg.Quota.CheckInReplies},
		// Low because an export reads the whole account — every document out of
		// the bucket included — and nobody needs their entire history four times
		// in an hour.
		{"QUOTA_ACCOUNT_EXPORTS_PER_HOUR", 3, &cfg.Quota.AccountExports},

		// Paid ceilings. Generous multiples rather than "unlimited": these are
		// an abuse stop, not a product limit, and a paying account that somehow
		// runs a retry loop should still hit something.
		{"QUOTA_PRO_COACH_MESSAGES_PER_HOUR", 300, &cfg.QuotaPro.CoachMessages},
		{"QUOTA_PRO_DOCUMENT_UPLOADS_PER_HOUR", 300, &cfg.QuotaPro.DocumentUploads},
		{"QUOTA_PRO_DOCUMENT_REINDEX_PER_HOUR", 60, &cfg.QuotaPro.DocumentReindexes},
		{"QUOTA_PRO_REPORT_GENERATIONS_PER_HOUR", 60, &cfg.QuotaPro.ReportGenerations},
		{"QUOTA_PRO_MEDIA_ANALYSES_PER_HOUR", 20, &cfg.QuotaPro.MediaAnalyses},
		{"QUOTA_PRO_QUICK_CAPTURES_PER_HOUR", 600, &cfg.QuotaPro.QuickCaptures},
		{"QUOTA_PRO_VOICE_CAPTURES_PER_HOUR", 400, &cfg.QuotaPro.VoiceCaptures},
		{"QUOTA_PRO_PLAN_IMPORTS_PER_HOUR", 100, &cfg.QuotaPro.PlanImports},
		{"QUOTA_PRO_PROGRESS_ESTIMATES_PER_HOUR", 30, &cfg.QuotaPro.ProgressEstimates},
		{"QUOTA_PRO_MEAL_SCANS_PER_HOUR", 30, &cfg.QuotaPro.MealScans},
		{"QUOTA_PRO_MEAL_PLAN_GENERATIONS_PER_HOUR", 30, &cfg.QuotaPro.MealPlanGenerations},
		{"QUOTA_PRO_CHECK_IN_REPLIES_PER_HOUR", 30, &cfg.QuotaPro.CheckInReplies},
		// Not raised as far as the rest: an export reads every document in the
		// account out of the bucket, and paying for the product does not make
		// that cheap.
		{"QUOTA_PRO_ACCOUNT_EXPORTS_PER_HOUR", 10, &cfg.QuotaPro.AccountExports},
	} {
		v, quotaErr := intValue(q.key, vars[q.key], q.def)
		if quotaErr != nil {
			problems = append(problems, quotaErr.Error())
			continue
		}
		if v < 0 {
			problems = append(problems, q.key+" must not be negative")
			continue
		}
		*q.field = v
	}

	// 1024 is the width of the vector column. A model of another width needs a
	// migration, so a mismatch is refused at startup rather than at the first
	// insert of somebody's reindex.
	dims, err := intValue("EMBEDDING_DIMENSIONS", raw.EmbeddingDimensions, 1024)
	if err != nil {
		problems = append(problems, err.Error())
	}
	cfg.Embedding.Dimensions = dims
	if cfg.Embedding.Enabled() && dims != 1024 {
		problems = append(problems, "EMBEDDING_DIMENSIONS must be 1024 to match the chunk_embeddings column")
	}
	if (cfg.Embedding.Provider == "") != (cfg.Embedding.Model == "") {
		problems = append(problems, "EMBEDDING_PROVIDER and EMBEDDING_MODEL must be set together")
	}

	// A malformed key is always a problem, even though an absent one is not.
	// Somebody who set this variable meant to turn encryption on, and booting
	// anyway is the failure mode where credentials get written in the clear.
	// The error names the shape and never the value.
	keys, err := secret.ParseKeys(raw.EncryptionKey)
	if err != nil {
		problems = append(problems, "ENCRYPTION_KEY is invalid: "+err.Error())
	}
	cfg.Encryption.Keys = keys

	lifetime, err := durationValue("SESSION_LIFETIME", raw.SessionLifetime, 30*24*time.Hour)
	if err != nil {
		problems = append(problems, err.Error())
	}
	cfg.SessionLifetime = lifetime

	pathStyle, err := boolValue("STORAGE_USE_PATH_STYLE", raw.StorageUsePathStyle, true)
	if err != nil {
		problems = append(problems, err.Error())
	}
	cfg.Storage.UsePathStyle = pathStyle

	autoMigrate, err := boolValue("AUTO_MIGRATE", raw.AutoMigrate, true)
	if err != nil {
		problems = append(problems, err.Error())
	}
	cfg.AutoMigrate = autoMigrate

	firstWeek, err := boolValue("FIRST_WEEK_ENABLED", raw.FirstWeekEnabled, false)
	if err != nil {
		problems = append(problems, err.Error())
	}
	cfg.FirstWeekEnabled = firstWeek

	bodyFatPhotos, err := boolValue("PROGRESS_BODY_FAT_PHOTOS", raw.ProgressBodyFatPhotos, false)
	if err != nil {
		problems = append(problems, err.Error())
	}
	cfg.ProgressBodyFatPhotos = bodyFatPhotos

	aiConsentRequired, err := boolValue("AI_CONSENT_REQUIRED", raw.AIConsentRequired, false)
	if err != nil {
		problems = append(problems, err.Error())
	}
	cfg.AI.ConsentRequired = aiConsentRequired

	anthropicFirst, err := boolValue("ANTHROPIC_FIRST", raw.AnthropicFirst, false)
	if err != nil {
		problems = append(problems, err.Error())
	}
	cfg.AI.Anthropic.First = anthropicFirst
	webSearchMaxUses, err := intValue("ANTHROPIC_WEB_SEARCH_MAX_USES", raw.AnthropicWebSearchMaxUses, 0)
	if err != nil {
		problems = append(problems, err.Error())
	}
	cfg.AI.Anthropic.WebSearchMaxUses = webSearchMaxUses
	problems = append(problems, cfg.AI.Anthropic.problems()...)

	// 587 is the submission port, upgraded with STARTTLS. 465 is implicit TLS
	// and the mailer dials it encrypted; anything else is treated as 587-like.
	smtpPort, err := intValue("SMTP_PORT", raw.SMTPPort, 587)
	if err != nil {
		problems = append(problems, err.Error())
	}
	cfg.SMTP.Port = smtpPort

	// A half-configured mailer is refused rather than left to fail on the first
	// reset request. Somebody who set SMTP_HOST has said they want mail; a
	// missing SMTP_FROM at that point is a typo, not a decision, and finding
	// out at boot is cheaper than finding out from a locked-out user.
	if cfg.SMTP.Host != "" && cfg.SMTP.From == "" {
		problems = append(problems, "SMTP_FROM is required when SMTP_HOST is set")
	}
	if cfg.SMTP.From != "" && cfg.SMTP.Host == "" {
		problems = append(problems, "SMTP_HOST is required when SMTP_FROM is set")
	}

	// Half a key pair is a typo, not a decision, for the same reason as SMTP.
	// The subject defaults to the site itself, which is what a push service
	// operator would look up anyway.
	if (cfg.Push.VAPIDPublicKey == "") != (cfg.Push.VAPIDPrivateKey == "") {
		problems = append(problems, "VAPID_PUBLIC_KEY and VAPID_PRIVATE_KEY must be set together")
	}
	if cfg.Push.Subject == "" {
		cfg.Push.Subject = cfg.BaseURL
	}

	connectorURL, connectorErr := mcpConnectorURL(raw.MCPConnectorURL, cfg.BaseURL, cfg.PublicOrigins)
	if connectorErr != nil {
		problems = append(problems, "MCP_CONNECTOR_URL "+connectorErr.Error())
	}
	cfg.MCPConnectorURL = connectorURL
	if cfg.Push.Enabled() &&
		!strings.HasPrefix(cfg.Push.Subject, "mailto:") &&
		!strings.HasPrefix(cfg.Push.Subject, "https://") {
		problems = append(problems, "VAPID_SUBJECT must be a mailto: address or an https URL")
	}

	// Like VAPID, an APNs key with its identifiers half set is a typo.
	apnsSet := 0
	for _, v := range []string{cfg.APNs.KeyID, cfg.APNs.TeamID, cfg.APNs.PrivateKey} {
		if v != "" {
			apnsSet++
		}
	}
	if apnsSet != 0 && (apnsSet != 3 || len(cfg.APNs.Topics) == 0) {
		problems = append(problems, "APNS_KEY_ID, APNS_TEAM_ID, APNS_PRIVATE_KEY and APNS_TOPICS must be set together")
	}
	if cfg.APNs.Enabled() {
		if block, _ := pem.Decode([]byte(cfg.APNs.PrivateKey)); block == nil {
			problems = append(problems, "APNS_PRIVATE_KEY must be the .p8 file's PEM contents")
		} else if key, err := x509.ParsePKCS8PrivateKey(block.Bytes); err != nil {
			problems = append(problems, "APNS_PRIVATE_KEY could not be parsed as a PKCS#8 key")
		} else if _, ok := key.(*ecdsa.PrivateKey); !ok {
			problems = append(problems, "APNS_PRIVATE_KEY must be an EC key")
		}
	}

	// AI_PROVIDER is the older single-provider form. Honouring it as a
	// one-element chain keeps existing .env files and deployments working.
	//
	// The free floor is appended only when nothing was configured. An operator
	// who wrote a chain gets the chain they wrote — silently extending an
	// explicit list would send requests to a provider they did not name.
	if len(cfg.AI.Chain) == 0 {
		cfg.AI.Chain = append([]string{optional(raw.AIProvider, "gemini")}, freeFloor...)
	}
	if len(cfg.AI.FreeChain) == 0 {
		cfg.AI.FreeChain = append([]string{}, freeFloor...)
	}

	// Khepri's own Claude key goes in front of the chain an operator wrote,
	// which stays behind it untouched as the fallback. Prepended after the
	// defaults above, so a deployment that relies on them keeps them.
	if cfg.AI.Anthropic.Leads() {
		cfg.AI.Chain = prependProvider(cfg.AI.Chain, "anthropic")
		if cfg.AI.Anthropic.Scope == "all" {
			cfg.AI.FreeChain = prependProvider(cfg.AI.FreeChain, "anthropic")
		}
	}

	// Only the names are checked here. Whether a named provider has its
	// credential is settled in providers.Build, which skips the ones that do
	// not and fails only if nothing usable is left — that way one chain can be
	// shared between a laptop with two keys and a deployment with five.
	//
	// Reported once per distinct name: the free chain defaults to the main one,
	// so a single typo would otherwise be listed twice.
	reported := make(map[string]bool)
	seenVariant := make(map[string]bool)
	for _, entry := range append(append([]string{}, cfg.AI.Chain...), cfg.AI.FreeChain...) {
		base, model := parseChainEntry(entry)

		if !knownProviders[base] {
			if !reported[base] {
				reported[base] = true
				problems = append(problems, fmt.Sprintf(
					"%q is not a known AI provider (%s)", base, strings.Join(knownProviderNames(), ", ")))
			}
			continue
		}

		if model == "" || seenVariant[entry] {
			continue
		}
		seenVariant[entry] = true

		// Only the OpenAI-dialect backends are one client with a swappable
		// model. Gemini is a different SDK, and nothing needs a pinned Gemini
		// model yet, so asking for one is a typo worth reporting rather than a
		// branch worth writing.
		if !compatibleProviders[base] {
			problems = append(problems, fmt.Sprintf(
				"%q pins a model to %q, which is not an OpenAI-dialect provider; only %s accept provider=model",
				entry, base, strings.Join(compatibleProviderNames(), ", ")))
			continue
		}

		cfg.AI.Variants = append(cfg.AI.Variants, ProviderVariant{Entry: entry, Base: base, Model: model})
	}

	// The free key is North's own, offered to every user who has nothing else.
	// Restricting it to models that bill nothing is what makes that safe by
	// construction rather than by convention: a paid model on this key would
	// charge North for anonymous traffic.
	if cfg.AI.OpenRouterFreeAPIKey != "" {
		for _, v := range cfg.AI.Variants {
			if v.Base == "openrouter" && !strings.HasSuffix(v.Model, ":free") {
				problems = append(problems, fmt.Sprintf(
					"OPENROUTER_FREE_API_KEY is set, so %q must name a %q model; as written it would bill Rumosol's own account",
					v.Entry, ":free"))
			}
		}
	}

	if len(problems) > 0 {
		return nil, fmt.Errorf("invalid configuration:\n  - %s", strings.Join(problems, "\n  - "))
	}
	return cfg, nil
}

// Addr is the listen address for the HTTP server.
func (c *Config) Addr() string { return ":" + strconv.Itoa(c.Port) }

// ChainSet renders the configured chains as the coach's provider preference.
//
// Only the free tier gets an entry of its own. Anything else — "pro" today,
// whatever billing invents later — falls back to the main chain, so adding a
// tier does not silently leave its users with no provider at all.
// LogSecurityPosture names the settings that fail open when they are unset.
//
// Every one of these is deliberately optional, because a laptop must run
// without them. That same tolerance is a trap in production, where the symptom
// is not an error but a control that quietly does nothing. Boot is the only
// moment anyone is looking, so it is where this is said.
func (c *Config) LogSecurityPosture(log *slog.Logger) {
	if log == nil {
		return
	}

	if len(c.TrustedProxies) == 0 {
		// Worse than it sounds. With no trusted proxy, every limiter keys on
		// the address the process can see, which behind an ingress is the
		// ingress — so all callers share one bucket and the first few to
		// arrive spend the budget for everybody.
		msg := "TRUSTED_PROXIES is unset; rate limits will key on the peer address"
		if c.Env.IsProduction() {
			log.Error(msg + " — behind an ingress this collapses every limiter into one shared bucket. Set it to the pod network CIDR.")
		} else {
			log.Info(msg + " (correct with no proxy in front)")
		}
	}

	if c.Env.IsProduction() && !c.Encryption.Enabled() {
		log.Error("ENCRYPTION_KEY is unset in production; features that store a user's own credential will report themselves unavailable")
	}
}

// LogReady writes which providers will answer, and names any the chain asked
// for that were skipped because their credentials are missing.
//
// The usual footgun is AI_PROVIDER_CHAIN=hermes,fake with an empty
// HERMES_API_KEY: Hermes is skipped, fake becomes the default, and the coach
// replies with the fake string while MCP still works. That is not an error —
// a missing key is a normal laptop state — but it has to be loud at boot.
func (c AIConfig) LogReady(log *slog.Logger, r *ai.Registry) {
	if log == nil || r == nil {
		return
	}
	log.Info("ai providers ready",
		slog.String("default", r.DefaultName()),
		slog.Any("registered", r.Names()),
	)

	// providers.Build falls back to the fake client outside production rather
	// than refusing to start. That is a deliberate convenience and an easy
	// thing to spend an afternoon confused by, so it is stated in as many words
	// rather than left to be inferred from default=fake above.
	if r.DefaultName() == "fake" {
		log.Warn("no AI provider has its credentials set; the coach will reply with canned text",
			slog.Any("chain", c.Chain),
			slog.String("fix", "set OPENROUTER_API_KEY, or any other provider key named in AI_PROVIDER_CHAIN"),
		)
	}

	have := make(map[string]bool, len(r.Names()))
	for _, name := range r.Names() {
		have[name] = true
	}
	seen := make(map[string]bool)
	for _, name := range append(append([]string{}, c.Chain...), c.FreeChain...) {
		if name == "" || name == "fake" || have[name] || seen[name] {
			continue
		}
		seen[name] = true
		msg := "provider named in AI_PROVIDER_CHAIN was skipped (missing credentials)"
		if name == "hermes" {
			msg = "hermes named in AI_PROVIDER_CHAIN but HERMES_API_KEY or HERMES_BASE_URL is empty; coach will not use the gateway"
		}
		log.Warn(msg, slog.String("provider", name))
	}
}

func (c AIConfig) ChainSet() ai.ChainSet {
	return ai.NewChainSet(c.Chain, map[string][]string{
		string(users.TierFree): c.FreeChain,
	})
}

// ProviderOptions renders the AI configuration as the registry's build input.
//
// It lives here rather than in each main so that cmd/api and cmd/worker cannot
// drift apart — they previously repeated the same literal, and a provider added
// to one but not the other would have failed only in whichever process happened
// to need it.
//
// The dependency runs config -> providers, never the reverse: providers stays
// ignorant of how North reads its environment.
//
// The environment is a parameter rather than a field on AIConfig because it
// decides one thing only: whether a chain that resolves to nothing is a warning
// or a refusal to start.
func (c AIConfig) ProviderOptions(env Environment) providers.Options {
	opts := providers.Options{
		Chain:         c.Chain,
		AllowFakeHead: !env.IsProduction(),
		GeminiAPIKey:  c.GeminiAPIKey,
		GeminiModel:   c.GeminiModel,
		Anthropic: providers.Anthropic{
			APIKey:   c.Anthropic.APIKey,
			Model:    c.Anthropic.Model,
			Effort:   c.Anthropic.Effort,
			Thinking: c.Anthropic.Thinking,

			WebSearchMaxUses: c.Anthropic.WebSearchMaxUses,
		},
		Compatible: []providers.Compatible{
			{
				Name:    "openrouter",
				BaseURL: c.OpenRouter.BaseURL,
				APIKey:  c.OpenRouter.APIKey,
				Model:   c.OpenRouter.Model,
				Headers: map[string]string{
					"HTTP-Referer": c.OpenRouterSiteURL,
					"X-Title":      c.OpenRouterSiteName,
				},
				SupportsJSONSchema: true,
			},
			{
				Name:    "nvidia",
				BaseURL: c.NVIDIA.BaseURL,
				APIKey:  c.NVIDIA.APIKey,
				Model:   c.NVIDIA.Model,
				// NIM's strict json_schema support varies by model, and a
				// request it rejects fails outright. Asking in the prompt costs
				// a retry at worst.
				SupportsJSONSchema: false,
			},
			{
				Name:               "xai",
				BaseURL:            c.XAI.BaseURL,
				APIKey:             c.XAI.APIKey,
				Model:              c.XAI.Model,
				SupportsJSONSchema: true,
			},
			{
				Name:    "hermes",
				BaseURL: c.Hermes.BaseURL,
				APIKey:  c.Hermes.APIKey,
				Model:   c.Hermes.Model,
				// Depends on whichever model the gateway is fronting, so the
				// safe assumption is the weaker one.
				SupportsJSONSchema: false,
				// The gateway's API server (gateway/platforms/api_server.py)
				// runs the Hermes agent with its own toolset and never reads
				// the request's tools field; it reaches Khepri's capabilities
				// through the MCP server instead. It keeps its place in the
				// chain, and the coach reads its MCP lookups from the audit.
				IgnoresTools: true,
			},
		},
	}

	// A variant is its base backend with one field changed. Copying the base
	// spec keeps the address, the credential, and the dialect quirks in one
	// place: nothing about OpenRouter is stated twice, so nothing about it can
	// drift.
	for _, v := range c.Variants {
		spec, ok := findCompatible(opts.Compatible, v.Base)
		if !ok {
			continue
		}

		spec.Name = v.Entry
		spec.Model = v.Model

		// Load has already established that with a free key set, every
		// OpenRouter variant is a ":free" model.
		if v.Base == "openrouter" && c.OpenRouterFreeAPIKey != "" {
			spec.APIKey = c.OpenRouterFreeAPIKey
		}

		opts.Compatible = append(opts.Compatible, spec)
	}

	return opts
}

// findCompatible returns the base spec a variant is derived from. Missing is
// not an error: Load has already rejected variants on providers that have no
// OpenAI-dialect spec.
func findCompatible(specs []providers.Compatible, name string) (providers.Compatible, bool) {
	for _, spec := range specs {
		if spec.Name == name {
			return spec, true
		}
	}
	return providers.Compatible{}, false
}

// optional and the parsers below take the text of a variable, already read
// by readEnviron, and treat a blank one as absent. The ones that can fail take
// the variable's name as well, so the error can say which to fix.
func optional(raw, fallback string) string {
	if v := strings.TrimSpace(raw); v != "" {
		return v
	}
	return fallback
}

// knownProviders is the set of names internal/ai/providers can build. It exists
// so a typo in a chain is caught at boot rather than becoming a silently
// skipped provider — Resolve drops unknown names, which is the right behaviour
// at runtime and the wrong one for a misspelled configuration.
var knownProviders = map[string]bool{
	"anthropic":  true,
	"gemini":     true,
	"openrouter": true,
	"nvidia":     true,
	"xai":        true,
	"hermes":     true,
	"fake":       true,
}

func knownProviderNames() []string {
	return sortedNames(knownProviders)
}

// compatibleProviders is the subset of knownProviders that speak the OpenAI
// chat dialect, and so are one client with an interchangeable model. Only these
// can carry a "provider=model" variant.
var compatibleProviders = map[string]bool{
	"openrouter": true,
	"nvidia":     true,
	"xai":        true,
	"hermes":     true,
}

func compatibleProviderNames() []string {
	return sortedNames(compatibleProviders)
}

func sortedNames(set map[string]bool) []string {
	names := make([]string, 0, len(set))
	for name := range set {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// freeFloor is the last resort of every chain: OpenRouter models that cost
// nothing to call.
//
// It is the answer to "the coach must work on any machine". A checkout with one
// OpenRouter key — or a user with no key of their own, or an account that ran
// out of credit mid-conversation — still reaches a model, because these two
// cannot refuse on billing grounds. They are slower than the paid models above
// them in the chain, which is why they are last and not first.
//
// Free-tier slugs are retired and renamed by OpenRouter from time to time. When
// one stops resolving, the symptom is a 404 that ai.Failover walks past, not an
// outage.
//
// Only models that take tool calls and a long context belong here. The coach
// sends both, and a floor model that rejects either is not a floor. That is why
// z-ai/glm-5.2:free is gone: 32k context, no tools, and OpenRouter has already
// retired its free tier once, answering 404 "This model is unavailable for
// free" to every request.
var freeFloor = []string{
	"openrouter=nvidia/nemotron-3-ultra-550b-a55b:free",
	"openrouter=nvidia/nemotron-3-super-120b-a12b:free",
}

// prependProvider puts name at the head of chain, dropping any later mention
// of it so a provider that refused is not asked twice.
func prependProvider(chain []string, name string) []string {
	out := make([]string, 0, len(chain)+1)
	out = append(out, name)
	for _, entry := range chain {
		if entry != name {
			out = append(out, entry)
		}
	}
	return out
}

// maxWebSearchUses bounds ANTHROPIC_WEB_SEARCH_MAX_USES. Five searches is
// already fifty times the price of the turn around them; a larger number is a
// typo, not a setting.
const maxWebSearchUses = 5

// problems reports settings the API would reject on every request. Checked
// whether or not a key is set: a typo should fail the boot that introduced it,
// not the later one that adds the key.
func (c AnthropicConfig) problems() []string {
	var out []string
	switch c.Effort {
	case "", "low", "medium", "high", "xhigh", "max":
	default:
		out = append(out, fmt.Sprintf("ANTHROPIC_EFFORT must be low, medium, high, xhigh or max, got %q", c.Effort))
	}
	switch c.Thinking {
	case "adaptive", "disabled":
	default:
		out = append(out, fmt.Sprintf("ANTHROPIC_THINKING must be adaptive or disabled, got %q", c.Thinking))
	}
	// Thinking can be turned off only at effort high or below.
	if c.Thinking == "disabled" && (c.Effort == "xhigh" || c.Effort == "max") {
		out = append(out, fmt.Sprintf("ANTHROPIC_THINKING=disabled needs ANTHROPIC_EFFORT high or below, got %q", c.Effort))
	}
	switch c.Scope {
	case "all", "paid":
	default:
		out = append(out, fmt.Sprintf("ANTHROPIC_SCOPE must be all or paid, got %q", c.Scope))
	}
	if c.WebSearchMaxUses < 0 || c.WebSearchMaxUses > maxWebSearchUses {
		out = append(out, fmt.Sprintf("ANTHROPIC_WEB_SEARCH_MAX_USES must be 0 (off) to %d, got %d", maxWebSearchUses, c.WebSearchMaxUses))
	}
	if c.Model != "" && !strings.HasPrefix(c.Model, "claude-") {
		out = append(out, fmt.Sprintf("ANTHROPIC_MODEL must be a Claude model name such as claude-haiku-5-5, got %q", c.Model))
	}
	return out
}

// parseChainEntry splits a chain entry into its provider and its optional model
// override, returning an empty model for a plain provider name.
//
// The split is on the first "=" only. A model slug carries its own punctuation
// — "nvidia/nemotron-3-super-120b-a12b:free" is a single name, not a nested key — so everything
// after the first separator belongs to the model.
func parseChainEntry(entry string) (base, model string) {
	base, model, found := strings.Cut(entry, "=")
	if !found {
		return strings.TrimSpace(entry), ""
	}
	return strings.TrimSpace(base), strings.TrimSpace(model)
}

// providerChain parses a comma-separated preference list, discarding blanks so
// a trailing comma or a padded value is not treated as a provider named "".
func providerChain(raw string) []string {
	return commaList(raw)
}

// commaList parses a comma-separated setting, discarding blanks.
func commaList(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}

	parts := strings.Split(raw, ",")
	chain := make([]string, 0, len(parts))
	for _, part := range parts {
		if name := strings.TrimSpace(part); name != "" {
			chain = append(chain, name)
		}
	}
	return chain
}

func intValue(key, raw string, fallback int) (int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fallback, nil
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return fallback, fmt.Errorf("%s must be a number, got %q", key, raw)
	}
	return v, nil
}

func boolValue(key, raw string, fallback bool) (bool, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fallback, nil
	}
	v, err := strconv.ParseBool(raw)
	if err != nil {
		return fallback, fmt.Errorf("%s must be a boolean, got %q", key, raw)
	}
	return v, nil
}

func durationValue(key, raw string, fallback time.Duration) (time.Duration, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fallback, nil
	}
	v, err := time.ParseDuration(raw)
	if err != nil {
		return fallback, fmt.Errorf("%s must be a duration such as 720h, got %q", key, raw)
	}
	return v, nil
}

// NewsConfig points the breaking-news ticker at the shared feed aggregator.
type NewsConfig struct {
	FeedsBaseURL string
	CuratedFeeds []string
}

// Enabled reports whether the ticker can run at all on this deployment.
func (c NewsConfig) Enabled() bool { return c.FeedsBaseURL != "" }

// parseOperators reads OPERATOR_USER_IDS, comma-separated user ids. A
// malformed id fails boot: a typo would otherwise leave reports unreviewed.
func parseOperators(raw string) ([]uuid.UUID, error) {
	var out []uuid.UUID
	for _, part := range splitList(raw) {
		id, err := uuid.Parse(part)
		if err != nil {
			return nil, fmt.Errorf("OPERATOR_USER_IDS: %q is not a user id", part)
		}
		out = append(out, id)
	}
	return out, nil
}

// publicOrigins parses PUBLIC_ORIGINS into normalised scheme://host values.
//
// Each entry must be an origin and nothing more: a path, query, fragment or
// userinfo is a typo that would otherwise produce discovery documents
// pointing somewhere this server does not answer, so it is refused at boot.
func publicOrigins(raw string, problems *[]string) []string {
	var out []string
	seen := map[string]bool{}
	for _, entry := range splitList(raw) {
		origin, err := normaliseOrigin(entry)
		if err != nil {
			*problems = append(*problems, fmt.Sprintf("PUBLIC_ORIGINS: %q %s", entry, err))
			continue
		}
		if !seen[origin] {
			seen[origin] = true
			out = append(out, origin)
		}
	}
	return out
}

// mcpConnectorURL resolves MCP_CONNECTOR_URL, defaulting to BASE_URL's /mcp.
//
// The value must be exactly /mcp at BASE_URL or at one of the public origins,
// because those are the only URLs whose discovery documents advertise
// themselves as the resource: see internal/mcpauth's Service.ResourceFor.
func mcpConnectorURL(raw, baseURL string, publicOrigins []string) (string, error) {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return base + "/mcp", nil
	}

	origin, ok := strings.CutSuffix(raw, "/mcp")
	if !ok {
		return "", fmt.Errorf("%q must end in /mcp", raw)
	}
	normalised, err := normaliseOrigin(origin)
	if err != nil {
		return "", fmt.Errorf("%q: the part before /mcp %s", raw, err)
	}
	if normalised != origin {
		return "", fmt.Errorf("%q must be written as %s/mcp", raw, normalised)
	}

	allowed := append([]string{}, publicOrigins...)
	if b, baseErr := normaliseOrigin(base); baseErr == nil {
		allowed = append(allowed, b)
	}
	for _, candidate := range allowed {
		if candidate == origin {
			return raw, nil
		}
	}
	return "", fmt.Errorf("%q is not /mcp at BASE_URL or at one of PUBLIC_ORIGINS", raw)
}

// normaliseOrigin reduces an http(s) origin to lower-case scheme://host[:port]
// without a trailing slash, or says why it is not one.
func normaliseOrigin(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", errors.New("is not a URL")
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return "", errors.New("must start with https:// or http://")
	}
	if u.Host == "" || u.Hostname() == "" {
		return "", errors.New("has no host")
	}
	if u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return "", errors.New("must be an origin only (scheme://host), with no path, query or fragment")
	}
	return strings.ToLower(u.Scheme + "://" + u.Host), nil
}

// splitList parses a comma-separated list, trimming and dropping empties.
func splitList(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if p := strings.TrimSpace(part); p != "" {
			out = append(out, p)
		}
	}
	return out
}
