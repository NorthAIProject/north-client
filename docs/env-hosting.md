# Environment variables for a hosted North

> What the platform repo has to put on the k3s Deployment so a public
> North (for example `https://www.duxos.ai`) actually works.
>
> Source of truth is `internal/config/config.go`. This file is the operator
> view of the same list: what must be set, what can stay at its default, and
> what must **not** be copied from a laptop `.env`.
>
> Written 2026-08-18. If a variable is not in this file, North does not read
> it.

Local development stays in `.env` / `.env.example`. Do not paste that file
into the cluster. The defaults are for `localhost`.

---

## Which process this is for

The published image (`Dockerfile`) runs **`cmd/api` only**. That process
serves the site, `POST /mcp`, `POST /ingest/health`, and the Telegram
webhook.

Two other binaries share the same `config.Load()` but are **not** in the
image today:

| Binary | Role | On a public k3s cluster |
|---|---|---|
| `cmd/api` | HTTP + per-user MCP at `/mcp` | Yes — this is the app |
| `cmd/worker` | Background jobs (document index, video analysis, reports, Strava, memory extraction) | Same secrets as web, when that Deployment exists. Jobs otherwise sit in `jobs` forever |
| `cmd/mcp-server` | One static token, one account, listen `:8093` | **No.** Private / tailnet only. Public MCP is `/mcp` on web |

Give web and worker the same `DATABASE_URL`, `ENCRYPTION_KEY`, storage, and
AI keys. If both listen for metrics on one host, give them different
`METRICS_LISTEN_ADDR` values.

---

## What production needs

A laptop can omit Google, Strava, Telegram, PostHog, and embeddings — the
binary still starts. **A production deploy cannot.** Those features are
part of the product. Leaving them empty ships a site that boots and is
missing sign-in, fitness, messaging, analytics, and semantic search.

The process will not crash to tell you. Check the platform Secret against
this list before the first public cutover.

| Variable | Set it to | Why |
|---|---|---|
| `GO_ENV` | `production` | Cookie flags, CSRF, JSON logs, embedded assets. The image already sets this; keep it explicit in the platform Secret/ConfigMap so a override cannot slip back to `development` |
| `BASE_URL` | `https://www.duxos.ai` | Public origin with **no** `:8090`. Builds MCP snippets, OAuth callbacks, WebAuthn RP ID, Strava redirect, Telegram webhook URL, password-reset links |
| `DATABASE_URL` | cluster Postgres DSN | **Required to boot.** Needs pgvector (the Compose image is `pgvector/pgvector:pg18`) |
| `ENCRYPTION_KEY` | `openssl rand -base64 32` | Seals BYOK provider keys and Strava tokens. Unset still boots, but BYOK is unavailable and Strava tokens are stored in plaintext. Set-but-malformed **fails the boot** |
| `STORAGE_ENDPOINT` | the real S3 / R2 / MinIO URL | Default is `http://localhost:9000` |
| `STORAGE_BUCKET` | the media bucket | Default `north-media` is fine if that bucket exists |
| `STORAGE_ACCESS_KEY` | bucket access key | Empty default: the client is built, then every upload fails |
| `STORAGE_SECRET_KEY` | bucket secret | Same |
| `STORAGE_USE_PATH_STYLE` | `false` for S3 and R2; `true` for MinIO | Default is `true` (MinIO). Wrong value looks like a credentials bug |
| `STORAGE_REGION` | bucket region, e.g. `auto` on R2 | Default `us-east-1` |
| At least one provider key that appears in `AI_PROVIDER_CHAIN` | see [AI](#ai) | Otherwise the registry has only `fake`, and the coach replies with the fake string |
| `GOOGLE_CLIENT_ID` + `GOOGLE_CLIENT_SECRET` | Google Cloud OAuth client | "Continue with Google". Empty hides the button |
| `GOOGLE_IOS_CLIENT_ID` | Google Cloud iOS OAuth client IDs, comma-separated | Native iOS Google ID-token audiences. Google binds an iOS client to one bundle ID, so list one for the App Store build and one for Khepri Beta. Independent of `GOOGLE_CLIENT_SECRET`. Empty disables native Google sign-in |
| `APPLE_BUNDLE_ID` | Bundle IDs, comma-separated, e.g. `com.fernandocorreia.khepri,com.fernandocorreia.khepri.beta` | Native Sign in with Apple audiences, one per build that can sign in. Empty disables native Apple sign-in |
| `APPLE_TEAM_ID` | Apple developer team ID, e.g. `84X9WYBF36` | With `APPLE_BUNDLE_ID`, serves `/.well-known/apple-app-site-association` so the iOS app can use passkeys for this domain. Empty serves 404 |
| `STRAVA_CLIENT_ID` + `STRAVA_CLIENT_SECRET` | Strava API application | Fitness connect. Empty makes the integration report itself unavailable |
| `TWILIO_ACCOUNT_SID` + `TWILIO_AUTH_TOKEN` + `TWILIO_VERIFY_SERVICE_SID` | Twilio console → Verify → Services | Verified phone numbers for contact matching. Empty in production hides the phone card and API; in development a stand-in accepts code `000000`. See [Friend finding](#friend-finding-twilio-verify-and-facebook) |
| `FACEBOOK_APP_ID` + `FACEBOOK_APP_SECRET` | Meta for Developers → App settings → Basic | Connect Facebook on the Friends page and in the app. Empty hides it. See [Friend finding](#friend-finding-twilio-verify-and-facebook) |
| `TELEGRAM_BOT_TOKEN` + `TELEGRAM_BOT_USERNAME` + `TELEGRAM_WEBHOOK_SECRET` | @BotFather token, bot name, `openssl rand -hex 32` | Messaging gateway. Empty builds no adapter. Production uses webhook mode, not polling |
| `POSTHOG_API_KEY` | PostHog project key | Coach LLM observability and the product funnel. Empty in production is a silent no-op dashboard |
| `VAPID_PUBLIC_KEY` + `VAPID_PRIVATE_KEY` | `main vapid-keygen`, once | Web Push for nudges. Empty hides the "nudges on this device" row and the dashboard offer; nudges stay in the bell and on Telegram. See [Web Push](#web-push) |
| `APNS_KEY_ID` + `APNS_TEAM_ID` + `APNS_PRIVATE_KEY` + `APNS_TOPICS` | Apple Developer → Keys (a .p8 with APNs enabled) | Nudges on the iOS app's lock screen. Empty makes device registration answer 503; nudges stay in the bell. See [APNs](#apns) |
| `EMBEDDING_PROVIDER` + `EMBEDDING_MODEL` | `nvidia` + `nvidia/nv-embedqa-e5-v5` | Semantic document retrieval. Empty leaves full-text only. NVIDIA NIM is the backend that actually serves `/embeddings` |

`PORT` can stay at `8090`. TLS and the hostname belong on the Ingress. The
pod listens HTTP; `BASE_URL` is still `https://…`.

### `BASE_URL` is the one from the settings conversation

Settings renders MCP setup as `BASE_URL + "/mcp"`. Leave
`BASE_URL=http://localhost:8090` on the cluster and every user is handed:

```json
"url": "http://localhost:8090/mcp"
```

Set it to the origin people type in a browser:

```bash
BASE_URL=https://www.duxos.ai
```

No trailing slash. Scheme `https`. Host exactly as served (apex vs `www` is
a real difference for OAuth and WebAuthn). No port if 443 is the public one.

That same value is the Google redirect `{BASE_URL}/auth/google/callback`,
the Strava redirect `{BASE_URL}/app/fitness/strava/callback`, and the
Telegram webhook `{BASE_URL}/webhooks/telegram`.

---

## Suggested platform set (copy into the platform repo)

Non-secret ConfigMap:

```bash
GO_ENV=production
PORT=8090
BASE_URL=https://www.duxos.ai
LOG_LEVEL=info

# Replace with whatever the cluster actually runs.
AI_PROVIDER_CHAIN=openrouter,hermes,nvidia
AI_PROVIDER_CHAIN_FREE=nvidia,hermes
AI_UPLOAD_PROVIDER=gemini

OPENROUTER_SITE_URL=https://www.duxos.ai
OPENROUTER_SITE_NAME=North

EMBEDDING_PROVIDER=nvidia
EMBEDDING_MODEL=nvidia/nv-embedqa-e5-v5
EMBEDDING_DIMENSIONS=1024

WEBAUTHN_RP_DISPLAY_NAME=North
TELEGRAM_BOT_USERNAME=<bot username, no @ needed>

STORAGE_ENDPOINT=https://<r2-or-s3-endpoint>
STORAGE_REGION=auto
STORAGE_BUCKET=north-media
STORAGE_USE_PATH_STYLE=false

POSTHOG_HOST=https://us.i.posthog.com

# Empty is correct: real MCP clients send no Origin. A filled list is for
# a browser you have deliberately allowed.
MCP_ALLOWED_ORIGINS=

# Loopback inside the pod. Scrape over the tailnet or a NetworkPolicy,
# do not put this on the Ingress.
METRICS_LISTEN_ADDR=127.0.0.1:9090
```

Secret:

```bash
DATABASE_URL=postgres://north:<password>@<host>:5432/north?sslmode=require

ENCRYPTION_KEY=<openssl rand -base64 32>

STORAGE_ACCESS_KEY=<key>
STORAGE_SECRET_KEY=<secret>

# At least one of these, matching AI_PROVIDER_CHAIN. NVIDIA is also
# the embedding backend, so NVIDIA_API_KEY is required for semantic search.
OPENROUTER_API_KEY=
NVIDIA_API_KEY=
GEMINI_API_KEY=
XAI_API_KEY=
HERMES_API_KEY=
HERMES_BASE_URL=                    # required for hermes; there is no public default

GOOGLE_CLIENT_ID=
GOOGLE_CLIENT_SECRET=

STRAVA_CLIENT_ID=
STRAVA_CLIENT_SECRET=

TWILIO_ACCOUNT_SID=
TWILIO_AUTH_TOKEN=
TWILIO_VERIFY_SERVICE_SID=

FACEBOOK_APP_ID=
FACEBOOK_APP_SECRET=

TELEGRAM_BOT_TOKEN=
TELEGRAM_WEBHOOK_SECRET=            # openssl rand -hex 32; selects webhook mode

POSTHOG_API_KEY=

VAPID_PUBLIC_KEY=                   # main vapid-keygen, once per deployment
VAPID_PRIVATE_KEY=
VAPID_SUBJECT=                      # mailto:… or https://…; defaults to BASE_URL

APNS_KEY_ID=                        # the .p8 key's ID
APNS_TEAM_ID=                       # the Apple Developer team ID
APNS_PRIVATE_KEY=                   # the .p8 contents; \n escapes are accepted
APNS_TOPICS=                        # bundle IDs, comma-separated: prod and .beta
```

---

## Required to boot

`config.Load()` refuses to start unless these are valid.

| Variable | Default | Notes |
|---|---|---|
| `DATABASE_URL` | none | Only variable that is strictly required **to boot**. `sslmode=require` on a real Postgres; `disable` is a laptop value |
| `ENCRYPTION_KEY` | unset | Unset is allowed by the loader. A value that is not 32 bytes of base64 **is not**. Production must set it |
| `AI_PROVIDER_CHAIN` | `gemini` via legacy `AI_PROVIDER` | The named providers must exist (`anthropic`, `gemini`, `openrouter`, `nvidia`, `xai`, `hermes`, `fake`). At least one named provider must have credentials, or `providers.Build` fails |
| `EMBEDDING_PROVIDER` + `EMBEDDING_MODEL` | unset | Either both set or both empty. Dimensions must be `1024`. Production must set both |
| `PORT`, quota ints, `SESSION_LIFETIME`, `STORAGE_USE_PATH_STYLE` | see below | A non-empty value that does not parse fails the boot |

---

## Application

| Variable | Default | Hosted |
|---|---|---|
| `GO_ENV` | `development` | `production` |
| `PORT` | `8090` | Leave it. Service/Ingress map 443 → 8090 |
| `BASE_URL` | `http://localhost:8090` | Public `https://` origin, no trailing slash, no app port |
| `LOG_LEVEL` | `info` | `info` or `warn`. `debug` is noisy in production JSON logs |
| `SESSION_LIFETIME` | `720h` | Duration string (`720h`, `168h`). Sessions live in Postgres; there is no `SESSION_SECRET` |

Password-reset email is still `auth.LogMailer`. There is no SMTP variable.
Reset links appear in pod logs until a real mailer is wired.

---

## Object storage

Same shape for MinIO, S3, and Cloudflare R2. The process builds the client
at boot; it does not create the bucket.

| Variable | Default | Hosted |
|---|---|---|
| `STORAGE_ENDPOINT` | `http://localhost:9000` | Provider endpoint (`https://<account>.r2.cloudflarestorage.com`, or the cluster MinIO Service DNS) |
| `STORAGE_REGION` | `us-east-1` | Whatever the bucket uses. R2 commonly `auto` |
| `STORAGE_BUCKET` | `north-media` | Must already exist |
| `STORAGE_ACCESS_KEY` | empty | Required for uploads to work |
| `STORAGE_SECRET_KEY` | empty | Required for uploads to work |
| `STORAGE_USE_PATH_STYLE` | `true` | `true` for MinIO, `false` for S3 and R2 |

---

## AI

Providers are tried in order. A name whose key is missing is skipped at
boot (and logged), not a crash. `fake` is always registered. A production
chain that falls through to `fake` looks like a working coach and is not
one.

| Variable | Default | Hosted |
|---|---|---|
| `AI_PROVIDER_CHAIN` | `gemini` if unset | Paid / preferred first, then fallbacks. Example: `openrouter,hermes,nvidia` |
| `AI_PROVIDER_CHAIN_FREE` | same as the main chain | Cheap / self-hosted. Example: `nvidia,hermes` |
| `AI_PROVIDER` | `gemini` | Legacy single-provider form. Ignored when `AI_PROVIDER_CHAIN` is set |
| `AI_MODEL` | empty | Leave empty so each provider uses its own model |
| `AI_FAST_MODEL` | empty | Same. Used for cheaper side work (memory extraction) |
| `AI_UPLOAD_PROVIDER` | `gemini` | Legacy form checks from builds that send video with no stills. Needs a provider with a file-upload API. Form checks are otherwise read from client-cut stills by the Anthropic client; where this provider has no key (production), a video-only upload is refused with "update the app" |
| `ANTHROPIC_API_KEY` | empty | Khepri's own Claude key, native Messages API. Unset, no client is built |
| `FIRST_WEEK_ENABLED` | `false` | `true` lets onboarding start a new person's first week (internal/firstweek). Weeks already running carry on when it is turned off |
| `PROGRESS_BODY_FAT_PHOTOS` | `false` | `true` lets progress-check photos be read for a body fat range. Tape estimates work either way |
| `ANTHROPIC_FIRST` | `false` | `true` puts `anthropic` in front of `AI_PROVIDER_CHAIN`; the chain stays behind it as the fallback. `false` is the rollback |
| `ANTHROPIC_SCOPE` | `all` | `all` also leads `AI_PROVIDER_CHAIN_FREE`; `paid` leaves free users on their chain |
| `ANTHROPIC_MODEL` | `claude-haiku-5-5` | Used whenever a caller's model is not a `claude-` name (e.g. an OpenRouter `AI_FAST_MODEL`) |
| `ANTHROPIC_EFFORT` | empty | `low`, `medium`, `high`, `xhigh`, `max`. Empty is the model default |
| `ANTHROPIC_THINKING` | `adaptive` | Or `disabled`. Off regardless when a request's `max_tokens` is under 1024 |
| `ANTHROPIC_WEB_SEARCH_MAX_USES` | `0` | `0` is off. `1` to `5` lets the coach search the web through Anthropic, at most that many times per request. The cap is per request, not per turn: a turn that runs coach tools is several requests, so a turn can search a few times the cap. Each search is billed at $0.01 on top of tokens, about ten times a normal turn. Replies that used it end with their sources. Needs web search enabled for the organisation in the Claude Console; if it is not, the coach answers without it |

Per-provider keys. A provider is on when its key (and, for Hermes, its
base URL) is set:

| Variable | Default | Notes |
|---|---|---|
| `GEMINI_API_KEY` | empty | |
| `GEMINI_MODEL` | `gemini-2.5-pro` | |
| `OPENROUTER_API_KEY` | empty | |
| `OPENROUTER_BASE_URL` | `https://openrouter.ai/api/v1` | Leave it |
| `OPENROUTER_MODEL` | `anthropic/claude-sonnet-4.5` | |
| `OPENROUTER_SITE_URL` | empty | Set to `BASE_URL` so OpenRouter ranking headers are right |
| `OPENROUTER_SITE_NAME` | `North` | |
| `NVIDIA_API_KEY` | empty | Free-tier head of `AI_PROVIDER_CHAIN_FREE` |
| `NVIDIA_BASE_URL` | `https://integrate.api.nvidia.com/v1` | Leave it |
| `NVIDIA_MODEL` | `meta/llama-3.3-70b-instruct` | |
| `XAI_API_KEY` | empty | |
| `XAI_BASE_URL` | `https://api.x.ai/v1` | Leave it |
| `XAI_MODEL` | `grok-4.5` | |
| `HERMES_API_KEY` | empty | The gateway's `API_SERVER_KEY`, not a North `nk_` token |
| `HERMES_BASE_URL` | empty | **No default.** Example `http://hermes-vps-2.<tailnet>.ts.net:8642/v1` |
| `HERMES_MODEL` | `hermes-3` | Confirm against `GET /v1/models` |

Hermes from inside k3s also needs tailnet DNS and SNAT on the node. Missing
either looks like a timeout, not a 401. See `skills/north-connect/SKILL.md`.

Users can still point **their own** Hermes gateway from Settings. The
process-wide `HERMES_*` values are only the shared fallback.

### Semantic retrieval

Required in production. Off unless both provider and model are set; the
loader accepts the empty pair so a laptop without NVIDIA still boots, but
a hosted North without embeddings is full-text only.

| Variable | Default | Production |
|---|---|---|
| `EMBEDDING_PROVIDER` | empty | `nvidia` — an OpenAI-dialect backend that serves `/embeddings`. NVIDIA NIM does; OpenRouter and xAI do not |
| `EMBEDDING_MODEL` | empty | `nvidia/nv-embedqa-e5-v5`. Must be set together with the provider |
| `EMBEDDING_DIMENSIONS` | `1024` | Leave at `1024` — that is the column width. Another width needs a migration |

`NVIDIA_API_KEY` has to be present for this pair to actually embed. Setting
the two names and leaving the key empty fails the embedder at boot.

---

## Encryption at rest

| Variable | Default | Hosted |
|---|---|---|
| `ENCRYPTION_KEY` | unset | Set it. `openssl rand -base64 32` |

Format: bare base64 (id `1`) or `id:base64`. Rotation puts the new key
first:

```bash
ENCRYPTION_KEY=2:<new>,1:<old>
```

Web and worker must share the same key material. A row sealed by one
process and unread by the other is a sync that fails on decrypt.

---

## Sign-in and passkeys

Required in production. Empty credentials hide "Continue with Google";
the binary still starts.

| Variable | Default | Production |
|---|---|---|
| `GOOGLE_CLIENT_ID` | empty | Google Cloud OAuth 2.0 client ID |
| `GOOGLE_CLIENT_SECRET` | empty | Must travel with the id |
| `WEBAUTHN_RP_ID` | host of `BASE_URL` | Hostname only (`www.duxos.ai`), never a URL. Leave empty unless it should differ from `BASE_URL` |
| `WEBAUTHN_RP_ORIGINS` | `BASE_URL` | Comma-separated origins (`https://kheprios.com`) a passkey ceremony may come from. Leave empty when the web app shares `BASE_URL`'s origin; list the web app's origin when it does not (local SvelteKit on `http://localhost:5173`) |
| `WEBAUTHN_RP_DISPLAY_NAME` | `North` | What the passkey prompt shows |

Google Cloud authorized redirect: `{BASE_URL}/auth/google/callback`.

---

## Fitness (Strava)

Required in production. Empty credentials make the integration report
itself unavailable; the rest of the app still starts.

| Variable | Default | Production |
|---|---|---|
| `STRAVA_CLIENT_ID` | empty | Strava API application ID |
| `STRAVA_CLIENT_SECRET` | empty | Must travel with the id |

Strava authorized callback: `{BASE_URL}/app/fitness/strava/callback`.
Tokens are sealed with `ENCRYPTION_KEY`.

---

## Friend finding (Twilio Verify and Facebook)

Both optional. Without their credentials the Friends page and the API
report them unconfigured and offer nothing.

| Variable | Default | Production |
|---|---|---|
| `TWILIO_ACCOUNT_SID` | empty | Account SID (`AC…`) |
| `TWILIO_AUTH_TOKEN` | empty | Auth token. A secret |
| `TWILIO_VERIFY_SERVICE_SID` | empty | Verify service SID (`VA…`); the service sets code length and expiry |
| `FACEBOOK_APP_ID` | empty | Meta app ID |
| `FACEBOOK_APP_SECRET` | empty | Meta app secret. A secret |

Texts cost money, so starts are capped at 5 per account per hour and 5 per
number per day, and 5 code checks per text, on top of Twilio's own limits.

Meta app settings:

- **Facebook Login → Valid OAuth Redirect URIs**: both
  `{BASE_URL}/app/friends/facebook/callback` (web) and
  `{BASE_URL}/api/v1/social/facebook/callback` (iOS).
- **App Domains**: the host of `BASE_URL`.
- **Permissions**: `public_profile` and `user_friends`. `user_friends` needs
  App Review before anybody outside the app's roles can grant it, and it only
  ever returns friends who also connected Khepri.

No Facebook token is stored: it reads the friend list during the callback
and is dropped. Only the link (an `auth_identities` row, provider
`facebook`) is kept, plus the Khepri accounts found, for an hour.

---

## Telegram

Required in production. Empty `TELEGRAM_BOT_TOKEN` builds no adapter and
mounts no route. Setup walkthrough is in the README.

On a public host use **webhook** mode, not polling. Polling does not scale
past one replica. Setting `TELEGRAM_WEBHOOK_SECRET` is what selects
webhook mode.

| Variable | Default | Production |
|---|---|---|
| `TELEGRAM_BOT_TOKEN` | empty | From @BotFather |
| `TELEGRAM_BOT_USERNAME` | empty | Shown in Settings so people can find the bot. With or without `@` |
| `TELEGRAM_WEBHOOK_SECRET` | empty | `openssl rand -hex 32`. Presence selects webhook mode at `{BASE_URL}/webhooks/telegram` |

Register once after deploy:

```bash
curl -X POST "https://api.telegram.org/bot$TELEGRAM_BOT_TOKEN/setWebhook" \
  -d url="$BASE_URL/webhooks/telegram" \
  -d secret_token="$TELEGRAM_WEBHOOK_SECRET"
```

---

## Web Push

Nudges — a missed check-in, a goal due this week, a training day — reach a
phone's lock screen through the browser's push service when the person has
turned it on under Settings → Notifications. Both processes need the same
keys: the web binary stores subscriptions and serves the page, the worker
raises most nudges and does the sending.

| Variable | Default | Notes |
|---|---|---|
| `VAPID_PUBLIC_KEY` | empty | Embedded in the page; every browser that subscribes stores it |
| `VAPID_PRIVATE_KEY` | empty | Signs each push request. Secret |
| `VAPID_SUBJECT` | `BASE_URL` | `mailto:` or `https://` contact the push services can reach |

Generate the pair once:

```sh
go run ./cmd/api vapid-keygen
```

and put both lines in the SealedSecret. **Do not rotate casually.** A new
public key does not fail loudly — every existing subscription simply stops
receiving, and each browser has to opt in again.

Setting one key without the other refuses to boot. Setting neither is fine:
`Enabled()` is false, the settings row and the dashboard offer are not
rendered, the subscribe endpoint answers 404, and the nudge engine carries on
with the bell and Telegram.

iOS delivers Web Push only to a PWA on the Home Screen (16.4+). The settings
row says so instead of showing a button that cannot work.

## APNs

The iOS app's notifications. Token-based: one .p8 key signs for every app on
the team, so no certificate expires every year.

| Variable | Default | Notes |
|---|---|---|
| `APNS_KEY_ID` | empty | The key's ID, shown beside it in Apple Developer → Keys |
| `APNS_TEAM_ID` | empty | The team the key belongs to |
| `APNS_PRIVATE_KEY` | empty | The whole .p8 file, PEM. Secret. A literal `\n` is read as a newline |
| `APNS_TOPICS` | empty | Bundle IDs a device may register under, e.g. `com.fernandocorreia.khepri,com.fernandocorreia.khepri.beta` |

Set all four or none; a partial set refuses to boot, and so does a key that is
not an EC PKCS#8 PEM. With none, `PUT /api/v1/devices/apns` answers 503 and
the nudge engine carries on without it.

The device says which host its token is for: `sandbox` for a build run from
Xcode, `production` for TestFlight and the App Store. Apple refuses a token on
the wrong host as `BadDeviceToken`, which the server treats as gone and
deletes; the app registers again on its next launch. Every send, skip and
refusal is logged under `apns:` with the device's topic and environment.

Both App IDs need the Push Notifications capability, or the beta's sends are
refused as `TopicDisallowed`.

## MCP (the public one)

Users create their own bearer tokens in Settings → Agent connections.
Those tokens are **not** environment variables. The snippet they copy uses
`BASE_URL`.

| Variable | Default | Hosted |
|---|---|---|
| `MCP_ALLOWED_ORIGINS` | empty | Leave empty. Empty rejects every browser `Origin`, which is correct |
| `MCP_REQUESTS_PER_MINUTE` | package default (120) | Per account, in memory, per replica |

### Do not put these on `cmd/api`

| Variable | Belongs to |
|---|---|
| `MCP_LISTEN_ADDR` | `cmd/mcp-server` only (default `127.0.0.1:8093`) |
| `MCP_API_TOKEN` | `cmd/mcp-server` only — one static token, one account |
| `MCP_USER_ID` | `cmd/mcp-server` only |

Exposing `:8093` on the Ingress is an account takeover waiting for a leaked
env. See `docs/gateways.md` and `skills/north-connect/SKILL.md`.

---

## Observability

| Variable | Default | Hosted |
|---|---|---|
| `POSTHOG_API_KEY` | empty | **Required in production and in development.** Development fails the boot without it. Production starts with a no-op client, which is how a live site ships a silent empty dashboard — set the key |
| `POSTHOG_HOST` | `https://us.i.posthog.com` | Leave unless the project is on EU cloud |
| `METRICS_LISTEN_ADDR` | `127.0.0.1:9090` | Prometheus scrape. Empty turns the listener **and** the counters off. Do not publish it on the Ingress; `/healthz` is the public probe |
| `PPROF_LISTEN_ADDR` | `127.0.0.1:6060` | Go runtime profiles. Leave on loopback and use `kubectl -n horus port-forward deploy/khepri-web 6060`, then `go tool pprof -http=:8081 'http://localhost:6060/debug/pprof/profile?seconds=30'` (View → Flame Graph). Empty turns it off. Never publish it |

---

## Email

Optional in development, required before signups open.

| Variable | Default | Notes |
|---|---|---|
| `SMTP_HOST` | — | Empty disables mail. Any provider; SMTP is the common interface. |
| `SMTP_PORT` | `587` | 587 STARTTLS, 465 implicit TLS. Neither offered = refused, not downgraded. |
| `SMTP_USERNAME` | — | Optional for an IP-authenticated relay; hosted providers want it. |
| `SMTP_PASSWORD` | — | Belongs in the sealed secret, not in values. |
| `SMTP_FROM` | — | Must be an address the provider sends for. Required with `SMTP_HOST`. |
| `SMTP_FROM_NAME` | `Rumosol` | Display name only. |

`SMTP_HOST` and `SMTP_FROM` are required together — setting one without the
other fails the boot rather than failing on the first reset request.

With no host configured, password reset **turns itself off in production**
rather than writing recovery links into the pod log. The routes 404 and the
sign-in page omits the link; passkeys and Google sign-in are unaffected. A
password-only account cannot recover until this is set.

---

## Quotas

Working defaults. Zero or a missing name means "use the default", never
"refuse everything". Per account per hour, stored in Postgres so replicas
agree.

| Variable | Default |
|---|---|
| `QUOTA_COACH_MESSAGES_PER_HOUR` | `30` |
| `QUOTA_DOCUMENT_UPLOADS_PER_HOUR` | `60` |
| `QUOTA_DOCUMENT_REINDEX_PER_HOUR` | `10` |
| `QUOTA_REPORT_GENERATIONS_PER_HOUR` | `10` |
| `QUOTA_MEDIA_ANALYSES_PER_HOUR` | `5` |
| `QUOTA_ACCOUNT_EXPORTS_PER_HOUR` | `3` |

Those are the fallback: what a free account gets, and what any tier without an
entry of its own gets. The paid ceilings are separate, and are an abuse stop
rather than a product limit.

| Variable | Default |
|---|---|
| `QUOTA_PRO_COACH_MESSAGES_PER_HOUR` | `300` |
| `QUOTA_PRO_DOCUMENT_UPLOADS_PER_HOUR` | `300` |
| `QUOTA_PRO_DOCUMENT_REINDEX_PER_HOUR` | `60` |
| `QUOTA_PRO_REPORT_GENERATIONS_PER_HOUR` | `60` |
| `QUOTA_PRO_MEDIA_ANALYSES_PER_HOUR` | `20` |
| `QUOTA_PRO_ACCOUNT_EXPORTS_PER_HOUR` | `10` |

Only the counts differ between tiers, never the window. `quota_counters` is
keyed on the window floor, so a tier with a different window length puts the
same account on a different row — a mid-window tier change would reset the count
and hand the user a fresh budget for upgrading. A window configured per tier is
ignored; the code pins it to the shared one.

Nothing sets `users.tier` yet. Until billing exists it is moved by hand:

```
main tier someone@example.com pro
```

---

## Do not set on the cluster

| Variable | Why |
|---|---|
| `TEST_DATABASE_URL` | Test suite only |
| `EVAL_PROVIDER`, `EVAL_MODEL` | `task test:live` only |
| Laptop `STORAGE_*` / `DATABASE_URL` pointing at `localhost` | The pod's localhost is the pod |
| `MCP_API_TOKEN` / `MCP_USER_ID` on the web Deployment | Wrong binary |
| `AI_PROVIDER_CHAIN=…,fake` as the production chain | Silent fake coach when the real key is missing |
| A comment on the same line as a value | Fine in Kubernetes YAML. Fatal in a godotenv file; mentioned because people copy `.env` into a Secret |

---

## After the env is in place

From outside the cluster:

```bash
curl -s -o /dev/null -w '%{http_code}\n' https://www.duxos.ai/healthz
# 200

curl -s -o /dev/null -w '%{http_code}\n' -X POST https://www.duxos.ai/mcp
# 401 — up, and not CSRF. 403 means an Origin header leaked in.
```

Then open Settings → Agent connections. The snippet URL must be
`https://www.duxos.ai/mcp`, not `http://localhost:8090/mcp`.

Production is not done until these also work:

| Feature | What to see |
|---|---|
| Google | "Continue with Google" on the sign-in page; callback is `{BASE_URL}/auth/google/callback` |
| Strava | Connect Strava on the fitness / connections page; callback is `{BASE_URL}/app/fitness/strava/callback` |
| Telegram | Bot card in Settings with the configured username; webhook registered at `{BASE_URL}/webhooks/telegram` |
| PostHog | Generations appearing in the project after one coach turn |
| Embeddings | Boot log `embeddings=true`; a reindexed document is retrievable by meaning, not only by keyword |
