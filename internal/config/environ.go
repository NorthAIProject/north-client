package config

import (
	"fmt"
	"maps"
	"os"
	"strings"

	"github.com/Netflix/go-env"
)

// rawEnv is every variable Load reads by a fixed name, as text. The numbers,
// booleans and durations stay text here too: go-env's own parse errors do not
// say which variable was wrong, and the parsers in config.go do. Nothing is
// trimmed here either, because some of these are secrets that Load passes
// through exactly as written.
//
// A misspelled tag leaves its field empty without a word, and an unexported
// field fails every Load. The characterization test is what catches both.
type rawEnv struct {
	GoEnv                           string `env:"GO_ENV"`
	BaseURL                         string `env:"BASE_URL"`
	PublicOrigins                   string `env:"PUBLIC_ORIGINS"`
	MCPConnectorURL                 string `env:"MCP_CONNECTOR_URL"`
	LogLevel                        string `env:"LOG_LEVEL"`
	DatabaseURL                     string `env:"DATABASE_URL"`
	MetricsSecret                   string `env:"METRICS_SECRET"`
	FeedsBaseURL                    string `env:"FEEDS_BASE_URL"`
	NewsTickerFeeds                 string `env:"NEWS_TICKER_FEEDS"`
	SMTPHost                        string `env:"SMTP_HOST"`
	SMTPUsername                    string `env:"SMTP_USERNAME"`
	SMTPPassword                    string `env:"SMTP_PASSWORD"`
	SMTPFrom                        string `env:"SMTP_FROM"`
	SMTPFromName                    string `env:"SMTP_FROM_NAME"`
	GoogleClientID                  string `env:"GOOGLE_CLIENT_ID"`
	GoogleClientSecret              string `env:"GOOGLE_CLIENT_SECRET"`
	GoogleIOSClientID               string `env:"GOOGLE_IOS_CLIENT_ID"`
	AppleBundleID                   string `env:"APPLE_BUNDLE_ID"`
	AppleTeamID                     string `env:"APPLE_TEAM_ID"`
	StravaClientID                  string `env:"STRAVA_CLIENT_ID"`
	StravaClientSecret              string `env:"STRAVA_CLIENT_SECRET"`
	TwilioAccountSID                string `env:"TWILIO_ACCOUNT_SID"`
	TwilioAuthToken                 string `env:"TWILIO_AUTH_TOKEN"`
	TwilioVerifyServiceSID          string `env:"TWILIO_VERIFY_SERVICE_SID"`
	FacebookAppID                   string `env:"FACEBOOK_APP_ID"`
	FacebookAppSecret               string `env:"FACEBOOK_APP_SECRET"`
	MCPListenAddr                   string `env:"MCP_LISTEN_ADDR"`
	MetricsListenAddr               string `env:"METRICS_LISTEN_ADDR"`
	PprofListenAddr                 string `env:"PPROF_LISTEN_ADDR"`
	TranscribeProviderOpenAIBaseURL string `env:"TRANSCRIBE_PROVIDER_OPENAI_BASEURL"`
	TranscribeProviderOpenAIAPIKey  string `env:"TRANSCRIBE_PROVIDER_OPENAI_APIKEY"`
	TranscribeProviderOpenAIModel   string `env:"TRANSCRIBE_PROVIDER_OPENAI_MODEL"`
	TranscribeProviderOpenAIModelEN string `env:"TRANSCRIBE_PROVIDER_OPENAI_MODEL_EN"`
	EmbeddingProvider               string `env:"EMBEDDING_PROVIDER"`
	EmbeddingModel                  string `env:"EMBEDDING_MODEL"`
	MCPAllowedOrigins               string `env:"MCP_ALLOWED_ORIGINS"`
	WebAuthnRPID                    string `env:"WEBAUTHN_RP_ID"`
	WebAuthnRPDisplayName           string `env:"WEBAUTHN_RP_DISPLAY_NAME"`
	WebAuthnRPOrigins               string `env:"WEBAUTHN_RP_ORIGINS"`
	TelegramBotToken                string `env:"TELEGRAM_BOT_TOKEN"`
	TelegramWebhookSecret           string `env:"TELEGRAM_WEBHOOK_SECRET"`
	TelegramBotUsername             string `env:"TELEGRAM_BOT_USERNAME"`
	VAPIDPublicKey                  string `env:"VAPID_PUBLIC_KEY"`
	VAPIDPrivateKey                 string `env:"VAPID_PRIVATE_KEY"`
	VAPIDSubject                    string `env:"VAPID_SUBJECT"`
	APNsKeyID                       string `env:"APNS_KEY_ID"`
	APNsTeamID                      string `env:"APNS_TEAM_ID"`
	APNsPrivateKey                  string `env:"APNS_PRIVATE_KEY"`
	APNsTopics                      string `env:"APNS_TOPICS"`
	AIProviderChain                 string `env:"AI_PROVIDER_CHAIN"`
	AIProviderChainFree             string `env:"AI_PROVIDER_CHAIN_FREE"`
	AIModel                         string `env:"AI_MODEL"`
	AIFastModel                     string `env:"AI_FAST_MODEL"`
	GeminiAPIKey                    string `env:"GEMINI_API_KEY"`
	GeminiModel                     string `env:"GEMINI_MODEL"`
	AIUploadProvider                string `env:"AI_UPLOAD_PROVIDER"`
	AnthropicAPIKey                 string `env:"ANTHROPIC_API_KEY"`
	AnthropicModel                  string `env:"ANTHROPIC_MODEL"`
	AnthropicEffort                 string `env:"ANTHROPIC_EFFORT"`
	AnthropicThinking               string `env:"ANTHROPIC_THINKING"`
	AnthropicScope                  string `env:"ANTHROPIC_SCOPE"`
	OpenRouterAPIKey                string `env:"OPENROUTER_API_KEY"`
	OpenRouterBaseURL               string `env:"OPENROUTER_BASE_URL"`
	OpenRouterModel                 string `env:"OPENROUTER_MODEL"`
	NVIDIAAPIKey                    string `env:"NVIDIA_API_KEY"`
	NVIDIABaseURL                   string `env:"NVIDIA_BASE_URL"`
	NVIDIAModel                     string `env:"NVIDIA_MODEL"`
	XAIAPIKey                       string `env:"XAI_API_KEY"`
	XAIBaseURL                      string `env:"XAI_BASE_URL"`
	XAIModel                        string `env:"XAI_MODEL"`
	HermesAPIKey                    string `env:"HERMES_API_KEY"`
	HermesBaseURL                   string `env:"HERMES_BASE_URL"`
	HermesModel                     string `env:"HERMES_MODEL"`
	OpenRouterSiteURL               string `env:"OPENROUTER_SITE_URL"`
	OpenRouterSiteName              string `env:"OPENROUTER_SITE_NAME"`
	OpenRouterFreeAPIKey            string `env:"OPENROUTER_FREE_API_KEY"`
	StorageEndpoint                 string `env:"STORAGE_ENDPOINT"`
	StorageRegion                   string `env:"STORAGE_REGION"`
	StorageBucket                   string `env:"STORAGE_BUCKET"`
	StorageAccessKey                string `env:"STORAGE_ACCESS_KEY"`
	StorageSecretKey                string `env:"STORAGE_SECRET_KEY"`
	PostHogAPIKey                   string `env:"POSTHOG_API_KEY"`
	PostHogHost                     string `env:"POSTHOG_HOST"`
	Port                            string `env:"PORT"`
	MCPRequestsPerMinute            string `env:"MCP_REQUESTS_PER_MINUTE"`
	AuthAttemptsPerEmailPerMinute   string `env:"AUTH_ATTEMPTS_PER_EMAIL_PER_MINUTE"`
	AuthAttemptsPerIPPerMinute      string `env:"AUTH_ATTEMPTS_PER_IP_PER_MINUTE"`
	TrustedProxies                  string `env:"TRUSTED_PROXIES"`
	OperatorUserIDs                 string `env:"OPERATOR_USER_IDS"`
	EmbeddingDimensions             string `env:"EMBEDDING_DIMENSIONS"`
	EncryptionKey                   string `env:"ENCRYPTION_KEY"`
	SessionLifetime                 string `env:"SESSION_LIFETIME"`
	StorageUsePathStyle             string `env:"STORAGE_USE_PATH_STYLE"`
	AutoMigrate                     string `env:"AUTO_MIGRATE"`
	FirstWeekEnabled                string `env:"FIRST_WEEK_ENABLED"`
	ProgressBodyFatPhotos           string `env:"PROGRESS_BODY_FAT_PHOTOS"`
	AIConsentRequired               string `env:"AI_CONSENT_REQUIRED"`
	AnthropicFirst                  string `env:"ANTHROPIC_FIRST"`
	AnthropicWebSearchMaxUses       string `env:"ANTHROPIC_WEB_SEARCH_MAX_USES"`
	SMTPPort                        string `env:"SMTP_PORT"`
	AIProvider                      string `env:"AI_PROVIDER"`
}

// readEnviron takes a snapshot of the environment. It is called by each Load
// and never cached, because the binaries read .env into the environment first.
//
// The snapshot comes back beside the struct for the variables whose names sit
// in a table, the quotas, so that they are read from the same moment as the
// rest. The map is built by hand because go-env's own reader refuses an entry
// without "=", which os.Getenv never minded.
func readEnviron() (rawEnv, env.EnvSet, error) {
	vars := env.EnvSet{}
	for _, entry := range os.Environ() {
		if k, v, ok := strings.Cut(entry, "="); ok {
			vars[k] = v
		}
	}

	// Unmarshal deletes every variable it matches from the set it is given, so
	// it gets a copy and callers get the whole snapshot.
	var raw rawEnv
	if err := env.Unmarshal(maps.Clone(vars), &raw); err != nil {
		return rawEnv{}, nil, fmt.Errorf("config: read environment: %w", err)
	}
	return raw, vars, nil
}
