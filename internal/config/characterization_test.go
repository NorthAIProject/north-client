package config

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/NorthAIProject/north-client/internal/shared/middleware"
	"github.com/NorthAIProject/north-client/internal/shared/secret"
)

// These tests pin what Load does with every variable it reads, so the code
// that fetches the environment can change without the configuration changing.
// They go through Load alone and know nothing about how it reads.

const testDatabaseURL = "postgres://u:p@db/khepri"

// A key of the right size; the value itself is never used to seal anything.
var testEncryptionKey = []byte("0123456789abcdef0123456789abcdef")

// untrimmed are the values Load passes through exactly as written. Most are
// credentials, where a space could be part of the secret; two are addresses.
// Everything else is trimmed.
var untrimmed = []string{
	"SMTP_PASSWORD",
	"GEMINI_API_KEY",
	"OPENROUTER_API_KEY",
	"NVIDIA_API_KEY",
	"XAI_API_KEY",
	"HERMES_API_KEY",
	"HERMES_BASE_URL",
	"OPENROUTER_SITE_URL",
	"STORAGE_ACCESS_KEY",
	"STORAGE_SECRET_KEY",
	"POSTHOG_API_KEY",
}

// quotaKeys is every quota variable, in the order Load reports them.
var quotaKeys = []string{
	"QUOTA_COACH_MESSAGES_PER_HOUR",
	"QUOTA_DOCUMENT_UPLOADS_PER_HOUR",
	"QUOTA_DOCUMENT_REINDEX_PER_HOUR",
	"QUOTA_REPORT_GENERATIONS_PER_HOUR",
	"QUOTA_MEDIA_ANALYSES_PER_HOUR",
	"QUOTA_QUICK_CAPTURES_PER_HOUR",
	"QUOTA_VOICE_CAPTURES_PER_HOUR",
	"QUOTA_PLAN_IMPORTS_PER_HOUR",
	"QUOTA_PROGRESS_ESTIMATES_PER_HOUR",
	"QUOTA_MEAL_SCANS_PER_HOUR",
	"QUOTA_MEAL_PLAN_GENERATIONS_PER_HOUR",
	"QUOTA_CHECK_IN_REPLIES_PER_HOUR",
	"QUOTA_ACCOUNT_EXPORTS_PER_HOUR",
	"QUOTA_PRO_COACH_MESSAGES_PER_HOUR",
	"QUOTA_PRO_DOCUMENT_UPLOADS_PER_HOUR",
	"QUOTA_PRO_DOCUMENT_REINDEX_PER_HOUR",
	"QUOTA_PRO_REPORT_GENERATIONS_PER_HOUR",
	"QUOTA_PRO_MEDIA_ANALYSES_PER_HOUR",
	"QUOTA_PRO_QUICK_CAPTURES_PER_HOUR",
	"QUOTA_PRO_VOICE_CAPTURES_PER_HOUR",
	"QUOTA_PRO_PLAN_IMPORTS_PER_HOUR",
	"QUOTA_PRO_PROGRESS_ESTIMATES_PER_HOUR",
	"QUOTA_PRO_MEAL_SCANS_PER_HOUR",
	"QUOTA_PRO_MEAL_PLAN_GENERATIONS_PER_HOUR",
	"QUOTA_PRO_CHECK_IN_REPLIES_PER_HOUR",
	"QUOTA_PRO_ACCOUNT_EXPORTS_PER_HOUR",
}

// apnsKey makes a signing key of the kind Apple issues. It is generated rather
// than checked in so that no key, real or not, sits in the repository.
func apnsKey(t *testing.T) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

// fullEnv sets every variable the loader reads to something that is not its
// default, and fullConfig is what must come out. A variable the loader stops
// reading silently yields its default, so a variable missing here is a
// variable nothing checks.
//
// Two cannot leave their default inside one valid configuration and have tests
// of their own below: AI_PROVIDER is read only when AI_PROVIDER_CHAIN is
// blank, and EMBEDDING_DIMENSIONS must be 1024 once a model is named.
func fullEnv(apnsPEM string) map[string]string {
	return map[string]string{
		"GO_ENV":    "production",
		"PORT":      "9191",
		"BASE_URL":  "https://khepri.example",
		"LOG_LEVEL": "debug",

		"TRUSTED_PROXIES":   "10.0.0.0/8, 192.168.1.1,",
		"OPERATOR_USER_IDS": "00000000-0000-0000-0000-000000000001, ,00000000-0000-0000-0000-000000000002",

		"AUTH_ATTEMPTS_PER_EMAIL_PER_MINUTE": "7",
		"AUTH_ATTEMPTS_PER_IP_PER_MINUTE":    "9",

		"DATABASE_URL":       testDatabaseURL,
		"FEEDS_BASE_URL":     "http://feeds.example",
		"NEWS_TICKER_FEEDS":  "https://a.example/rss, https://b.example/rss,,",
		"METRICS_SECRET":     "metrics-secret",
		"SESSION_LIFETIME":   "48h",
		"AUTO_MIGRATE":       "false",
		"FIRST_WEEK_ENABLED": "true",

		"PROGRESS_BODY_FAT_PHOTOS": "true",

		"SMTP_HOST":      "smtp.example",
		"SMTP_PORT":      "465",
		"SMTP_USERNAME":  "mailer",
		"SMTP_PASSWORD":  "smtp-pass",
		"SMTP_FROM":      "coach@khepri.example",
		"SMTP_FROM_NAME": "Khepri Coach",

		"GOOGLE_CLIENT_ID":     "g-id",
		"GOOGLE_CLIENT_SECRET": "g-secret",
		"GOOGLE_IOS_CLIENT_ID": "g-ios",
		"APPLE_BUNDLE_ID":      "app.khepri.ios",
		"APPLE_TEAM_ID":        "TEAM123",

		"STRAVA_CLIENT_ID":     "strava-id",
		"STRAVA_CLIENT_SECRET": "strava-secret",

		"TWILIO_ACCOUNT_SID":        "AC123",
		"TWILIO_AUTH_TOKEN":         "tw-token",
		"TWILIO_VERIFY_SERVICE_SID": "VA123",

		"FACEBOOK_APP_ID":     "fb-id",
		"FACEBOOK_APP_SECRET": "fb-secret",

		"WEBAUTHN_RP_ID":           "khepri.example",
		"WEBAUTHN_RP_DISPLAY_NAME": "Khepri Test",
		"WEBAUTHN_RP_ORIGINS":      "https://khepri.example, https://app.khepri.example",

		"TELEGRAM_BOT_TOKEN":      "tg-token",
		"TELEGRAM_WEBHOOK_SECRET": "tg-hook",
		"TELEGRAM_BOT_USERNAME":   "@khepri_bot",

		"VAPID_PUBLIC_KEY":  "vapid-pub",
		"VAPID_PRIVATE_KEY": "vapid-priv",
		"VAPID_SUBJECT":     "mailto:ops@khepri.example",

		"APNS_KEY_ID":  "KEY123",
		"APNS_TEAM_ID": "TEAM456",
		// The escaped form, as a .env file has to carry it.
		"APNS_PRIVATE_KEY": strings.ReplaceAll(apnsPEM, "\n", `\n`),
		"APNS_TOPICS":      "app.khepri.ios, app.khepri.ios.dev",

		"AI_CONSENT_REQUIRED":    "true",
		"AI_PROVIDER":            "xai", // ignored: a chain is set
		"AI_PROVIDER_CHAIN":      "openrouter=some/model:free, nvidia=meta/other ,xai,,",
		"AI_PROVIDER_CHAIN_FREE": "hermes, gemini",
		"AI_MODEL":               "big-model",
		"AI_FAST_MODEL":          "small-model",
		"GEMINI_API_KEY":         "gem-key",
		"GEMINI_MODEL":           "gemini-test",
		"AI_UPLOAD_PROVIDER":     "openrouter",

		"ANTHROPIC_API_KEY":             "sk-ant-stub",
		"ANTHROPIC_MODEL":               "claude-test-1",
		"ANTHROPIC_EFFORT":              "high",
		"ANTHROPIC_THINKING":            "disabled",
		"ANTHROPIC_FIRST":               "true",
		"ANTHROPIC_SCOPE":               "paid",
		"ANTHROPIC_WEB_SEARCH_MAX_USES": "3",

		"OPENROUTER_API_KEY":      "or-key",
		"OPENROUTER_BASE_URL":     "https://or.example/v1",
		"OPENROUTER_MODEL":        "or/model",
		"NVIDIA_API_KEY":          "nv-key",
		"NVIDIA_BASE_URL":         "https://nv.example/v1",
		"NVIDIA_MODEL":            "nv/model",
		"XAI_API_KEY":             "xai-key",
		"XAI_BASE_URL":            "https://xai.example/v1",
		"XAI_MODEL":               "grok-test",
		"HERMES_API_KEY":          "hermes-key",
		"HERMES_BASE_URL":         "http://hermes.example/v1",
		"HERMES_MODEL":            "hermes-test",
		"OPENROUTER_SITE_URL":     "https://site.example",
		"OPENROUTER_SITE_NAME":    "Khepri Test",
		"OPENROUTER_FREE_API_KEY": "or-free-key",

		"STORAGE_ENDPOINT":       "http://minio.example:9000",
		"STORAGE_REGION":         "eu-test-1",
		"STORAGE_BUCKET":         "test-bucket",
		"STORAGE_ACCESS_KEY":     "st-access",
		"STORAGE_SECRET_KEY":     "st-secret",
		"STORAGE_USE_PATH_STYLE": "false",

		"EMBEDDING_PROVIDER":   "nvidia",
		"EMBEDDING_MODEL":      "embed-test",
		"EMBEDDING_DIMENSIONS": "1024",

		"ENCRYPTION_KEY": "2:" + base64.StdEncoding.EncodeToString(testEncryptionKey),

		"POSTHOG_API_KEY": "ph-key",
		"POSTHOG_HOST":    "https://eu.i.posthog.com",

		"QUOTA_COACH_MESSAGES_PER_HOUR":            "101",
		"QUOTA_DOCUMENT_UPLOADS_PER_HOUR":          "102",
		"QUOTA_DOCUMENT_REINDEX_PER_HOUR":          "103",
		"QUOTA_REPORT_GENERATIONS_PER_HOUR":        "104",
		"QUOTA_MEDIA_ANALYSES_PER_HOUR":            "105",
		"QUOTA_QUICK_CAPTURES_PER_HOUR":            "106",
		"QUOTA_VOICE_CAPTURES_PER_HOUR":            "107",
		"QUOTA_PLAN_IMPORTS_PER_HOUR":              "108",
		"QUOTA_PROGRESS_ESTIMATES_PER_HOUR":        "109",
		"QUOTA_MEAL_SCANS_PER_HOUR":                "113",
		"QUOTA_MEAL_PLAN_GENERATIONS_PER_HOUR":     "110",
		"QUOTA_CHECK_IN_REPLIES_PER_HOUR":          "111",
		"QUOTA_ACCOUNT_EXPORTS_PER_HOUR":           "112",
		"QUOTA_PRO_COACH_MESSAGES_PER_HOUR":        "201",
		"QUOTA_PRO_DOCUMENT_UPLOADS_PER_HOUR":      "202",
		"QUOTA_PRO_DOCUMENT_REINDEX_PER_HOUR":      "203",
		"QUOTA_PRO_REPORT_GENERATIONS_PER_HOUR":    "204",
		"QUOTA_PRO_MEDIA_ANALYSES_PER_HOUR":        "205",
		"QUOTA_PRO_QUICK_CAPTURES_PER_HOUR":        "206",
		"QUOTA_PRO_VOICE_CAPTURES_PER_HOUR":        "207",
		"QUOTA_PRO_PLAN_IMPORTS_PER_HOUR":          "208",
		"QUOTA_PRO_PROGRESS_ESTIMATES_PER_HOUR":    "209",
		"QUOTA_PRO_MEAL_SCANS_PER_HOUR":            "213",
		"QUOTA_PRO_MEAL_PLAN_GENERATIONS_PER_HOUR": "210",
		"QUOTA_PRO_CHECK_IN_REPLIES_PER_HOUR":      "211",
		"QUOTA_PRO_ACCOUNT_EXPORTS_PER_HOUR":       "212",

		"MCP_LISTEN_ADDR":         "127.0.0.1:1111",
		"MCP_ALLOWED_ORIGINS":     "https://one.example, https://two.example,",
		"PUBLIC_ORIGINS":          "https://Khepri.example/, https://rumosol.example,https://rumosol.example",
		"MCP_CONNECTOR_URL":       "https://rumosol.example/mcp",
		"MCP_REQUESTS_PER_MINUTE": "77",
		"METRICS_LISTEN_ADDR":     "127.0.0.1:2222",
		"PPROF_LISTEN_ADDR":       "127.0.0.1:3333",

		"TRANSCRIBE_PROVIDER_OPENAI_BASEURL":  "http://whisper.example/v1",
		"TRANSCRIBE_PROVIDER_OPENAI_APIKEY":   "tr-key",
		"TRANSCRIBE_PROVIDER_OPENAI_MODEL":    "whisper-x",
		"TRANSCRIBE_PROVIDER_OPENAI_MODEL_EN": "whisper-en",
	}
}

func fullConfig(apnsPEM string) *Config {
	return &Config{
		Env:      EnvProduction,
		Port:     9191,
		BaseURL:  "https://khepri.example",
		LogLevel: "debug",

		TrustedProxies: middleware.TrustedProxies{
			netip.MustParsePrefix("10.0.0.0/8"),
			netip.MustParsePrefix("192.168.1.1/32"),
		},
		OperatorUserIDs: []uuid.UUID{
			uuid.MustParse("00000000-0000-0000-0000-000000000001"),
			uuid.MustParse("00000000-0000-0000-0000-000000000002"),
		},
		AuthAttemptsPerEmailPerMinute:   7,
		AuthAttemptsPerAddressPerMinute: 9,

		DatabaseURL: testDatabaseURL,
		News: NewsConfig{
			FeedsBaseURL: "http://feeds.example",
			CuratedFeeds: []string{"https://a.example/rss", "https://b.example/rss"},
		},
		MetricsSecret:    "metrics-secret",
		SessionLifetime:  48 * time.Hour,
		AutoMigrate:      false,
		FirstWeekEnabled: true,

		ProgressBodyFatPhotos: true,

		SMTP: SMTPConfig{
			Host: "smtp.example", Port: 465, Username: "mailer", Password: "smtp-pass",
			From: "coach@khepri.example", FromName: "Khepri Coach",
		},

		GoogleClientID: "g-id", GoogleClientSecret: "g-secret", GoogleIOSClientID: "g-ios",
		AppleBundleID: "app.khepri.ios", AppleTeamID: "TEAM123",
		StravaClientID: "strava-id", StravaClientSecret: "strava-secret",
		Twilio:        TwilioConfig{AccountSID: "AC123", AuthToken: "tw-token", VerifyServiceSID: "VA123"},
		FacebookAppID: "fb-id", FacebookAppSecret: "fb-secret",

		WebAuthnRPID:        "khepri.example",
		WebAuthnDisplayName: "Khepri Test",
		WebAuthnRPOrigins:   []string{"https://khepri.example", "https://app.khepri.example"},

		// The leading @ is dropped.
		Telegram: TelegramConfig{BotToken: "tg-token", WebhookSecret: "tg-hook", BotUsername: "khepri_bot"},
		Push: PushConfig{
			VAPIDPublicKey: "vapid-pub", VAPIDPrivateKey: "vapid-priv", Subject: "mailto:ops@khepri.example",
		},
		APNs: APNsConfig{
			KeyID: "KEY123", TeamID: "TEAM456", PrivateKey: apnsPEM,
			Topics: []string{"app.khepri.ios", "app.khepri.ios.dev"},
		},

		AI: AIConfig{
			ConsentRequired: true,
			// Anthropic leads the main chain; its scope is paid, so the free
			// chain is as written.
			Chain:     []string{"anthropic", "openrouter=some/model:free", "nvidia=meta/other", "xai"},
			FreeChain: []string{"hermes", "gemini"},
			Variants: []ProviderVariant{
				{Entry: "openrouter=some/model:free", Base: "openrouter", Model: "some/model:free"},
				{Entry: "nvidia=meta/other", Base: "nvidia", Model: "meta/other"},
			},
			Model: "big-model", FastModel: "small-model",
			GeminiAPIKey: "gem-key", GeminiModel: "gemini-test",
			UploadProvider: "openrouter",
			OpenRouter:     OpenAICompatConfig{APIKey: "or-key", BaseURL: "https://or.example/v1", Model: "or/model"},
			NVIDIA:         OpenAICompatConfig{APIKey: "nv-key", BaseURL: "https://nv.example/v1", Model: "nv/model"},
			XAI:            OpenAICompatConfig{APIKey: "xai-key", BaseURL: "https://xai.example/v1", Model: "grok-test"},
			Hermes:         OpenAICompatConfig{APIKey: "hermes-key", BaseURL: "http://hermes.example/v1", Model: "hermes-test"},
			Anthropic: AnthropicConfig{
				APIKey: "sk-ant-stub", Model: "claude-test-1", Effort: "high", Thinking: "disabled",
				First: true, Scope: "paid", WebSearchMaxUses: 3,
			},
			OpenRouterSiteURL: "https://site.example", OpenRouterSiteName: "Khepri Test",
			OpenRouterFreeAPIKey: "or-free-key",
		},

		Storage: StorageConfig{
			Endpoint: "http://minio.example:9000", Region: "eu-test-1", Bucket: "test-bucket",
			AccessKey: "st-access", SecretKey: "st-secret", UsePathStyle: false,
		},
		Embedding:  EmbeddingConfig{Provider: "nvidia", Model: "embed-test", Dimensions: 1024},
		Encryption: EncryptionConfig{Keys: []secret.Key{{ID: 2, Material: testEncryptionKey}}},
		PostHog:    PostHogConfig{APIKey: "ph-key", Host: "https://eu.i.posthog.com"},

		Quota: QuotaConfig{
			CoachMessages: 101, DocumentUploads: 102, DocumentReindexes: 103, ReportGenerations: 104,
			MediaAnalyses: 105, QuickCaptures: 106, VoiceCaptures: 107, PlanImports: 108,
			ProgressEstimates: 109, MealScans: 113, MealPlanGenerations: 110, CheckInReplies: 111, AccountExports: 112,
		},
		QuotaPro: QuotaConfig{
			CoachMessages: 201, DocumentUploads: 202, DocumentReindexes: 203, ReportGenerations: 204,
			MediaAnalyses: 205, QuickCaptures: 206, VoiceCaptures: 207, PlanImports: 208,
			ProgressEstimates: 209, MealScans: 213, MealPlanGenerations: 210, CheckInReplies: 211, AccountExports: 212,
		},

		MCPListenAddr:        "127.0.0.1:1111",
		MCPAllowedOrigins:    []string{"https://one.example", "https://two.example"},
		PublicOrigins:        []string{"https://khepri.example", "https://rumosol.example"},
		MCPConnectorURL:      "https://rumosol.example/mcp",
		MCPRequestsPerMinute: 77,
		MetricsListenAddr:    "127.0.0.1:2222",
		PprofListenAddr:      "127.0.0.1:3333",

		Transcription: TranscriptionConfig{
			BaseURL: "http://whisper.example/v1", APIKey: "tr-key",
			Model: "whisper-x", EnglishModel: "whisper-en",
		},
	}
}

// defaults is what a checkout with only the database set gets.
func defaults() *Config {
	return &Config{
		Env:         EnvDevelopment,
		Port:        8090,
		BaseURL:     "http://localhost:8090",
		LogLevel:    "info",
		DatabaseURL: testDatabaseURL,

		SessionLifetime: 30 * 24 * time.Hour,
		AutoMigrate:     true,

		SMTP:                SMTPConfig{Port: 587, FromName: "Rumosol"},
		WebAuthnDisplayName: "Rumosol",
		// The subject falls back to the site's own address.
		Push: PushConfig{Subject: "http://localhost:8090"},
		// So does the connector URL people are told to paste.
		MCPConnectorURL: "http://localhost:8090/mcp",

		AI: AIConfig{
			Chain:     []string{"gemini", freeFloor[0], freeFloor[1]},
			FreeChain: []string{freeFloor[0], freeFloor[1]},
			Variants: []ProviderVariant{
				{Entry: freeFloor[0], Base: "openrouter", Model: strings.TrimPrefix(freeFloor[0], "openrouter=")},
				{Entry: freeFloor[1], Base: "openrouter", Model: strings.TrimPrefix(freeFloor[1], "openrouter=")},
			},
			GeminiModel:    "gemini-2.5-pro",
			UploadProvider: "gemini",
			OpenRouter:     OpenAICompatConfig{BaseURL: "https://openrouter.ai/api/v1", Model: "anthropic/claude-sonnet-4.5"},
			NVIDIA:         OpenAICompatConfig{BaseURL: "https://integrate.api.nvidia.com/v1", Model: "meta/llama-3.3-70b-instruct"},
			XAI:            OpenAICompatConfig{BaseURL: "https://api.x.ai/v1", Model: "grok-4.5"},
			Hermes:         OpenAICompatConfig{Model: "hermes-3"},
			Anthropic:      AnthropicConfig{Model: "claude-haiku-5-5", Thinking: "adaptive", Scope: "all"},

			OpenRouterSiteName: "Rumosol",
		},

		Storage: StorageConfig{
			Endpoint: "http://localhost:9000", Region: "us-east-1", Bucket: "north-media", UsePathStyle: true,
		},
		Embedding: EmbeddingConfig{Dimensions: 1024},
		PostHog:   PostHogConfig{Host: "https://us.i.posthog.com"},

		Quota: QuotaConfig{
			CoachMessages: 30, DocumentUploads: 60, DocumentReindexes: 10, ReportGenerations: 10,
			MediaAnalyses: 5, QuickCaptures: 60, VoiceCaptures: 40, PlanImports: 20,
			ProgressEstimates: 10, MealScans: 10, MealPlanGenerations: 10, CheckInReplies: 10, AccountExports: 3,
		},
		QuotaPro: QuotaConfig{
			CoachMessages: 300, DocumentUploads: 300, DocumentReindexes: 60, ReportGenerations: 60,
			MediaAnalyses: 20, QuickCaptures: 600, VoiceCaptures: 400, PlanImports: 100,
			ProgressEstimates: 30, MealScans: 30, MealPlanGenerations: 30, CheckInReplies: 30, AccountExports: 10,
		},

		MCPListenAddr:     "127.0.0.1:8093",
		MetricsListenAddr: "127.0.0.1:9090",
		PprofListenAddr:   "127.0.0.1:6060",
	}
}

// setUntrimmed writes the same text into every field Load does not trim.
func setUntrimmed(cfg *Config, text func(key string) string) {
	cfg.SMTP.Password = text("SMTP_PASSWORD")
	cfg.AI.GeminiAPIKey = text("GEMINI_API_KEY")
	cfg.AI.OpenRouter.APIKey = text("OPENROUTER_API_KEY")
	cfg.AI.NVIDIA.APIKey = text("NVIDIA_API_KEY")
	cfg.AI.XAI.APIKey = text("XAI_API_KEY")
	cfg.AI.Hermes.APIKey = text("HERMES_API_KEY")
	cfg.AI.Hermes.BaseURL = text("HERMES_BASE_URL")
	cfg.AI.OpenRouterSiteURL = text("OPENROUTER_SITE_URL")
	cfg.Storage.AccessKey = text("STORAGE_ACCESS_KEY")
	cfg.Storage.SecretKey = text("STORAGE_SECRET_KEY")
	cfg.PostHog.APIKey = text("POSTHOG_API_KEY")
}

// onlyEnv removes every variable the loader knows, then sets vars, so that
// neither a developer's shell nor CI's can decide an assertion.
func onlyEnv(t *testing.T, vars map[string]string) {
	t.Helper()
	for k := range fullEnv("") {
		t.Setenv(k, "") // so the test restores it
		if err := os.Unsetenv(k); err != nil {
			t.Fatal(err)
		}
	}
	for k, v := range vars {
		t.Setenv(k, v)
	}
}

func assertConfig(t *testing.T, got, want *Config) {
	t.Helper()
	if reflect.DeepEqual(got, want) {
		return
	}
	// Field by field, and with %#v: one line of a hundred fields is unreadable,
	// and %+v prints a nil slice and an empty one alike.
	g, w := reflect.ValueOf(*got), reflect.ValueOf(*want)
	for i := range g.NumField() {
		if !reflect.DeepEqual(g.Field(i).Interface(), w.Field(i).Interface()) {
			t.Errorf("%s:\n got  %#v\n want %#v", g.Type().Field(i).Name, g.Field(i).Interface(), w.Field(i).Interface())
		}
	}
}

func problemList(problems ...string) string {
	return "invalid configuration:\n  - " + strings.Join(problems, "\n  - ")
}

func assertProblems(t *testing.T, err error, problems ...string) {
	t.Helper()
	if err == nil {
		t.Fatalf("got no error, want:\n%s", problemList(problems...))
	}
	if want := problemList(problems...); err.Error() != want {
		t.Errorf("got:\n%s\nwant:\n%s", err, want)
	}
}

func TestEveryVariableReachesItsField(t *testing.T) {
	key := apnsKey(t)
	onlyEnv(t, fullEnv(key))
	got, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	assertConfig(t, got, fullConfig(key))
}

// The test above is only as good as fullEnv is complete. This reads the
// package's own source for names that look like variables and insists each one
// is in fullEnv, so a variable added to the loader has to be added here too.
func TestEveryVariableInTheSourceIsCharacterized(t *testing.T) {
	known := fullEnv("")
	name := regexp.MustCompile(`"([A-Z][A-Z0-9_]+)"`)

	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		src, readErr := os.ReadFile(file)
		if readErr != nil {
			t.Fatal(readErr)
		}
		for line := range strings.SplitSeq(string(src), "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "//") {
				continue
			}
			for _, m := range name.FindAllStringSubmatch(line, -1) {
				found[m[1]] = true
			}
		}
	}

	for k := range found {
		if _, ok := known[k]; !ok {
			t.Errorf("%s appears in the source but not in fullEnv", k)
		}
	}
	for k := range known {
		if !found[k] {
			t.Errorf("%s is in fullEnv but the source no longer mentions it", k)
		}
	}
}

// Unset, set to nothing, and set to spaces all mean "use the default", except
// for the untrimmed values, where spaces are taken as the value.
func TestBlankMeansDefault(t *testing.T) {
	for name, blank := range map[string]*string{"unset": nil, "empty": new(""), "spaces": new(" \t ")} {
		t.Run(name, func(t *testing.T) {
			vars := map[string]string{}
			if blank != nil {
				for k := range fullEnv("") {
					vars[k] = *blank
				}
			}
			vars["DATABASE_URL"] = testDatabaseURL
			onlyEnv(t, vars)

			got, err := Load()
			if err != nil {
				t.Fatal(err)
			}
			want := defaults()
			if blank != nil {
				setUntrimmed(want, func(string) string { return *blank })
			}
			assertConfig(t, got, want)
		})
	}
}

// The database is the one variable with no default, and blank in any form is
// missing.
func TestABlankDatabaseURLIsRefused(t *testing.T) {
	for name, blank := range map[string]*string{"unset": nil, "empty": new(""), "spaces": new(" \t ")} {
		t.Run(name, func(t *testing.T) {
			vars := map[string]string{}
			if blank != nil {
				vars["DATABASE_URL"] = *blank
			}
			onlyEnv(t, vars)
			_, err := Load()
			assertProblems(t, err, "DATABASE_URL is required")
		})
	}
}

// A value pasted with stray spaces around it still works. The untrimmed ones
// keep their padding: nobody can say a space is not part of a password.
func TestValuesAreTrimmedExceptSecrets(t *testing.T) {
	key := apnsKey(t)
	full := fullEnv(key)
	pad := func(k string) string { return "  " + full[k] + "\t " }

	vars := map[string]string{}
	for k := range full {
		vars[k] = pad(k)
	}
	onlyEnv(t, vars)

	got, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	want := fullConfig(key)
	setUntrimmed(want, pad)
	assertConfig(t, got, want)
}

// untrimmed above and setUntrimmed must name the same variables, or the two
// tests that use them check less than they claim.
func TestUntrimmedListMatchesItsSetter(t *testing.T) {
	var seen []string
	setUntrimmed(&Config{}, func(k string) string { seen = append(seen, k); return "" })
	if !reflect.DeepEqual(seen, untrimmed) {
		t.Errorf("setUntrimmed covers %v, want %v", seen, untrimmed)
	}
}

// AI_PROVIDER is the older single-provider form, read only when no chain is
// written.
func TestAIProviderIsUsedWhenNoChainIsSet(t *testing.T) {
	for name, value := range map[string]string{"plain": "xai", "padded": "  xai\t "} {
		t.Run(name, func(t *testing.T) {
			onlyEnv(t, map[string]string{"DATABASE_URL": testDatabaseURL, "AI_PROVIDER": value})
			got, err := Load()
			if err != nil {
				t.Fatal(err)
			}
			want := defaults()
			want.AI.Chain = []string{"xai", freeFloor[0], freeFloor[1]}
			assertConfig(t, got, want)
		})
	}
}

// Any width is accepted while embeddings are off; once a model is named it has
// to match the column.
func TestEmbeddingDimensions(t *testing.T) {
	t.Run("without a model", func(t *testing.T) {
		onlyEnv(t, map[string]string{"DATABASE_URL": testDatabaseURL, "EMBEDDING_DIMENSIONS": " 512 "})
		got, err := Load()
		if err != nil {
			t.Fatal(err)
		}
		want := defaults()
		want.Embedding.Dimensions = 512
		assertConfig(t, got, want)
	})

	t.Run("with a model", func(t *testing.T) {
		vars := fullEnv(apnsKey(t))
		vars["EMBEDDING_DIMENSIONS"] = "512"
		onlyEnv(t, vars)
		_, err := Load()
		assertProblems(t, err, "EMBEDDING_DIMENSIONS must be 1024 to match the chunk_embeddings column")
	})
}

// unreadable is every variable that is parsed rather than taken as text, in
// the order Load reports them, with the complaint each makes.
func unreadable() [][2]string {
	const number, boolean, duration = "must be a number", "must be a boolean", "must be a duration such as 720h"
	out := [][2]string{
		{"PORT", number},
		{"MCP_REQUESTS_PER_MINUTE", number},
		{"AUTH_ATTEMPTS_PER_EMAIL_PER_MINUTE", number},
		{"AUTH_ATTEMPTS_PER_IP_PER_MINUTE", number},
	}
	for _, k := range quotaKeys {
		out = append(out, [2]string{k, number})
	}
	return append(out,
		[2]string{"EMBEDDING_DIMENSIONS", number},
		[2]string{"SESSION_LIFETIME", duration},
		[2]string{"STORAGE_USE_PATH_STYLE", boolean},
		[2]string{"AUTO_MIGRATE", boolean},
		[2]string{"FIRST_WEEK_ENABLED", boolean},
		[2]string{"PROGRESS_BODY_FAT_PHOTOS", boolean},
		[2]string{"AI_CONSENT_REQUIRED", boolean},
		[2]string{"ANTHROPIC_FIRST", boolean},
		[2]string{"ANTHROPIC_WEB_SEARCH_MAX_USES", number},
		[2]string{"SMTP_PORT", number},
	)
}

// Whoever reads the boot error has to know which variable to fix.
func TestAnUnreadableValueNamesItsVariable(t *testing.T) {
	key := apnsKey(t)
	for _, u := range unreadable() {
		t.Run(u[0], func(t *testing.T) {
			vars := fullEnv(key)
			vars[u[0]] = " banana\t"
			onlyEnv(t, vars)
			_, err := Load()
			assertProblems(t, err, u[0]+" "+u[1]+`, got "banana"`)
		})
	}
}

// Every problem is reported in one go, and in a fixed order.
func TestUnreadableValuesAreAllReportedInOrder(t *testing.T) {
	vars := fullEnv(apnsKey(t))
	var want []string
	for _, u := range unreadable() {
		vars[u[0]] = "banana"
		want = append(want, u[0]+" "+u[1]+`, got "banana"`)
	}
	onlyEnv(t, vars)
	_, err := Load()
	assertProblems(t, err, want...)
}

func TestANegativeQuotaIsRefused(t *testing.T) {
	key := apnsKey(t)
	for _, k := range quotaKeys {
		t.Run(k, func(t *testing.T) {
			vars := fullEnv(key)
			vars[k] = "-1"
			onlyEnv(t, vars)
			_, err := Load()
			assertProblems(t, err, k+" must not be negative")
		})
	}
}

// The values with a parser of their own, and the settings that only make sense
// together, each report in their place among the rest.
func TestProblemsOfEveryKindAreCollectedTogether(t *testing.T) {
	onlyEnv(t, map[string]string{
		"PORT":                              "eighty",
		"TRUSTED_PROXIES":                   "10.0.0.0/8, nowhere",
		"OPERATOR_USER_IDS":                 "not-a-uuid",
		"QUOTA_COACH_MESSAGES_PER_HOUR":     "lots",
		"QUOTA_PRO_COACH_MESSAGES_PER_HOUR": "-5",
		"EMBEDDING_PROVIDER":                "nvidia",
		"ENCRYPTION_KEY":                    "not base64!",
		"SESSION_LIFETIME":                  "forever",
		"AUTO_MIGRATE":                      "maybe",
		"ANTHROPIC_EFFORT":                  "heroic",
		"SMTP_HOST":                         "smtp.example",
		"VAPID_PUBLIC_KEY":                  "vapid-pub",
		"APNS_KEY_ID":                       "KEY123",
		"AI_PROVIDER_CHAIN":                 "nope, gemini=pinned",
	})
	_, err := Load()
	assertProblems(t, err,
		"DATABASE_URL is required",
		`PORT must be a number, got "eighty"`,
		`middleware: "nowhere" is not an address or CIDR`,
		`OPERATOR_USER_IDS: "not-a-uuid" is not a user id`,
		`QUOTA_COACH_MESSAGES_PER_HOUR must be a number, got "lots"`,
		"QUOTA_PRO_COACH_MESSAGES_PER_HOUR must not be negative",
		"EMBEDDING_PROVIDER and EMBEDDING_MODEL must be set together",
		"ENCRYPTION_KEY is invalid: key 1 is not valid base64",
		`SESSION_LIFETIME must be a duration such as 720h, got "forever"`,
		`AUTO_MIGRATE must be a boolean, got "maybe"`,
		`ANTHROPIC_EFFORT must be low, medium, high, xhigh or max, got "heroic"`,
		"SMTP_FROM is required when SMTP_HOST is set",
		"VAPID_PUBLIC_KEY and VAPID_PRIVATE_KEY must be set together",
		"APNS_KEY_ID, APNS_TEAM_ID, APNS_PRIVATE_KEY and APNS_TOPICS must be set together",
		`"nope" is not a known AI provider (anthropic, fake, gemini, hermes, nvidia, openrouter, xai)`,
		`"gemini=pinned" pins a model to "gemini", which is not an OpenAI-dialect provider; only hermes, nvidia, openrouter, xai accept provider=model`,
	)
}

// The loader must see the environment as it is when Load is called: the
// binaries read .env into it first.
func TestLoadReadsTheEnvironmentAfresh(t *testing.T) {
	onlyEnv(t, map[string]string{"DATABASE_URL": testDatabaseURL, "PORT": "1111"})
	first, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PORT", "2222")
	second, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if first.Port != 1111 || second.Port != 2222 {
		t.Errorf("ports = %d then %d, want 1111 then 2222", first.Port, second.Port)
	}
}

// fullEnv's keys and the lists above describe the same variables.
func TestTheListsAgreeWithFullEnv(t *testing.T) {
	full := fullEnv("")
	for _, list := range [][]string{untrimmed, quotaKeys} {
		for _, k := range list {
			if _, ok := full[k]; !ok {
				t.Errorf("%s is listed but not in fullEnv", k)
			}
		}
	}
	quotas := 0
	for k := range full {
		if strings.HasPrefix(k, "QUOTA_") {
			quotas++
		}
	}
	if quotas != len(quotaKeys) {
		t.Errorf("fullEnv has %d quota variables, quotaKeys lists %d", quotas, len(quotaKeys))
	}
}
