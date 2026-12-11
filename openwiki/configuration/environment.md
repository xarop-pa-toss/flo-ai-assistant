---
type: configuration
title: Configuration and environment
description: Every FLO_* setting, how .env is loaded and overridden, the admin/restart/runtime policy classes that decide what the settings drawer can edit, and the -config-check and -probe-models diagnostics.
tags: [configuration, environment, dotenv, settings, policy, config-check, probe-models, secrets, app_settings]
verified:
  - by: openwiki/0.9.0
    at: 2026-12-11T01:27:05.040Z
sources:
  - id: openwiki-source-5f5b95b3d6a215fa02ceb945
    resource: repo://.env.example
  - id: openwiki-source-273266bbe8a17b686b95bc7c
    resource: repo://cmd/flo/main.go
  - id: openwiki-source-a8910515ddd14810ad43f5c1
    resource: repo://internal/config/config.go
  - id: openwiki-source-8239ac5df0173270388a1891
    resource: repo://internal/config/policy.go
  - id: openwiki-source-38a310ce1a0997713e61d5e6
    resource: repo://internal/httpapi/admin.go
  - id: openwiki-source-f0d5fbdb35e4602ac2842bf9
    resource: repo://internal/httpapi/routes.go
  - id: openwiki-source-c51f4ada04f97da8af744a93
    resource: repo://internal/store/app_settings.go
generated: { by: "pi", at: "2026-12-11T01:27:05.040Z" }
---

# Configuration and environment

Flo is configured by environment variables in four classes: **admin** values
that change process posture and are read once at startup, **restart** values that
can only move by restarting, **runtime** values backed by `app_settings` rows the
owner edits from the settings drawer, and secrets that are never printed or
returned.

## Loading order

`cmd/flo` loads `FLO_ENV_FILE` (default `./.env`) before parsing flags; `loadDotEnv`
accepts `export` prefixes and quoted values, warns on malformed lines, and skips any
key already present in the process environment, so an operator `export` always
beats the dotenv file [repo://cmd/flo/main.go#L35-L41,
repo://cmd/flo/main.go#L350-L388]. `config.Load` reads each value through
`os.Getenv` with a typed fallback, so a missing variable means the documented
default, not an empty string
[repo://internal/config/config.go#L86-L130].

## Variables

Runtime path: `FLO_ADDR` (`:3000`), `FLO_DB_PATH` (`./data/flo.sqlite`),
`FLO_WEB_DIR` (`./dist`), `FLO_ENV_FILE`, `FLO_BIND_IP`, and
`FLO_RETENTION_INTERVAL` (`24h`). Secrets: `GEMINI_API_KEY`, `FLO_DATA_KEY`
(32-byte base64 AES-GCM key), and the first-run bootstrap PINs
`FLO_BOOTSTRAP_OWNER_PIN`/`FLO_BOOTSTRAP_WIFE_PIN`, which are removed after
first start in practice.

Providers and models: `FLO_AI_PROVIDER` (`gemini` or `opencode`),
`FLO_OPENCODE_BASE_URL`, `FLO_OPENCODE_PLAN`, `FLO_OPENCODE_FALLBACK_MODEL`,
`FLO_OPENCODE_API_KEY` (a key stored from the settings drawer wins),
`FLO_CHAT_MODEL`, `FLO_GUEST_MODEL`, `FLO_LIVE_MODEL`, `FLO_GUEST_LIVE_MODEL`,
`FLO_TTS_MODEL`, `FLO_SEARCH_MODEL`, `FLO_IMAGE_MODEL`, `FLO_TTS_VOICE`,
`FLO_TTS_LANGUAGE` (`pt-PT`), `FLO_TTS_ENABLED`, `FLO_LIVE_GROUNDING`,
`FLO_LIVE_TOOLS`.

Auth and ingress: `FLO_AUTH_TTL` (`1h`), `FLO_SECURE_COOKIES`,
`FLO_ALLOWED_ORIGINS`, `FLO_TRUSTED_PROXIES`, and
`FLO_ADMIN_ELEVATION_TTL` (`15m`, clamped 1m-1h).

Music: `FLO_MUSIC_DIR` (`./data/music`), `FLO_DEFAULT_MUSIC_GAIN` (`0.25`),
`FLO_MUSIC_UPLOAD_MB` (`200`, `0` disables uploads),
`FLO_MUSIC_SOURCES` (JSON list, validated at startup),
`FLO_MUSIC_ALLOW_HTTP`, the five SomaFM variables, and the four Portuguese radio
variables (see [Music library and playback](../backend/music.md)).

Household music server: `FLO_SOULBEET_MCP_URL` (empty disables the integration
and makes `/api/mcp` answer 503), `FLO_NAVIDROME_URL`, `FLO_NAVIDROME_USER`,
`FLO_NAVIDROME_PASSWORD` (see [Auth, policy, and tools](../backend/auth-and-tools.md)).

Prototype leftovers (`NODE_ENV`, `DISABLE_HMR`, `APP_URL`,
`GOOGLE_SEARCH_API_KEY`, `TICKTICK_*`, …) are listed as unused legacy rows; they
have no consumer in the Go binary
[repo://.env.example#L196-L198,
repo://internal/config/policy.go#L595-L612].

## Policy classes

`policyDefinitions` declares every variable once with its class, default,
sensitivity, and `settingKey`
[repo://internal/config/policy.go#L573-L621]. Classes are `runtime`, `restart`,
and `admin`, with `admin` values that can never be changed from the app
[repo://internal/config/policy.go#L22-L30]. `Rows` merges the environment,
stored `app_settings` values, and the compiled default, and reports which source
won; `ValidateWrite` rejects unknown keys, out-of-range integers, and values
outside the 300-43200 s session-TTL window
[repo://internal/config/policy.go#L248-L340].

Runtime rows the settings drawer owns include `chat.model`, `chat.guest_model`,
`live.model`, `live.guest_model`, `tts.model`, `tts.voice`, `tts.enabled`,
`auth.session_ttl_seconds`, the three PIN throttling windows, the admin elevation
window, and `guest.allowed`
[repo://internal/config/policy.go#L573-L593]. A saved batch is applied
all-or-nothing inside one transaction, so a partially valid drawer submission
changes nothing [repo://internal/store/app_settings.go#L163-L169].

## Diagnostics

`-config-check` prints one `Config{…}` line built by `Config.String`, with the
Gemini key, data key, and bootstrap PINs rendered as `[REDACTED]` or `unset`; a
config error exits 1 before anything is printed
[repo://cmd/flo/main.go#L102-L110,
repo://internal/config/config.go#L480-L518]. The policy table with class, source,
used state, and unused rows reaches the settings drawer over
`GET /api/admin/config` (`AdminHandlers.Config` calling `Policy.Rows`)
[repo://internal/httpapi/admin.go#L218-L221,
repo://internal/httpapi/routes.go#L225-L228]. Posture warnings for insecure cookies
or an untrusted-proxy setup are logged at startup
[repo://cmd/flo/main.go#L133-L136,
repo://cmd/flo/main.go#L551-L557].

`-probe-models` makes one live Gemini turn per pinned model and, when the
provider is OpenCode, one turn per resolved OpenCode model; `-probe-media` adds
the image and TTS probes, where the image probe generates a billed image and is
therefore opt-in [repo://cmd/flo/main.go#L85-L100,
repo://cmd/flo/main.go#L292-L300]. A `model_retired` result means the
pinned id was withdrawn upstream and the matching `FLO_*_MODEL` needs a current
id.

## Related pages

- [Auth, policy, and tools](../backend/auth-and-tools.md)
- [Build and run](../operations/build-and-run.md)
