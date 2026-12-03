# Flo AI Assistant

A minimalist personal AI assistant built around the illustrated avatar Flo. Tap the microphone for a real-time Gemini Live voice conversation, or open the text drawer to type a note and hear Flo reply with speech.

Flo is becoming a private, multi-user household appliance: recognition suggests who is speaking, but PIN/presence authorizes private tools and history. It also serves as a small, operable reference app for containerization / CI-CD learning. The frontend is TypeScript/React/Vite; the backend is Go; Docker/CI/deploy artifacts are drafted here for review before commit.

## Features

- **Voice mode:** browser mic audio → WebSocket `/live` → Gemini Live; streamed 24 kHz PCM playback with analyser-driven avatar animation.
- **Typed chat fallback:** `POST /api/chat` → text reply + optional TTS WAV.
- **Stop-motion avatar:** six monochrome flipbook frames (`base`, `talk_mid`, `talk_open`, `talk_o`, `listening`, `thinking`) with choppy viseme stepping.
- **Minimal UI:** pure white canvas, black-and-white pen-and-ink art, small mono captions, mic + chat controls.
- **Server-side secrets:** Gemini API key never enters the browser bundle.
- **Identity:** monochrome PIN lock screen with per-person sessions, guest mode (no private history, nothing persisted), cookie- and device-bound sessions with a configurable TTL, and 15-day resumable history.
- **Planned:** local SQLite telemetry and REST tool adapters.

## Requirements

- Bun (frontend package manager / scripts)
- Go 1.24+ with a C toolchain (for CGO-backed `mattn/go-sqlite3`)
- Docker + Docker Compose (for the containerized deployment)
- A Gemini API key with access to the configured Live and text/TTS models

## Setup

Frontend:

```sh
bun install
cp .env.example .env          # set GEMINI_API_KEY for local use
go run ./cmd/flo -probe-models   # verify the pinned Gemini models still exist
bun run build                # Vite bundle -> dist/
bun run lint                 # tsc --noEmit
```

Backend:

```sh
go run ./cmd/flo             # http://localhost:3000
go run ./cmd/flo -probe-models   # probe every configured Gemini model
go run ./cmd/flo -config-check   # print effective config with secrets redacted
go run ./cmd/flo -telemetry-report 1   # print the local 1-day telemetry table and exit
go run ./cmd/flo -healthcheck    # probe the running server's /healthz
go test ./...
```

The backend loads `.env` automatically at startup (from the working directory, or from `FLO_ENV_FILE` if set), so `cp .env.example .env` is enough for local runs. Variables already present in the process environment are never overwritten, so real container/shell env always wins. A missing `.env` is not an error. `-config-check` loads and validates the same config the server will use, prints it with secrets shown as `[REDACTED]`, and exits 0 (or 1 with the config error), which proves `GEMINI_API_KEY`/`FLO_DATA_KEY` were picked up without starting the server.

Immediately after setting `GEMINI_API_KEY`, run `-probe-models`. It loads the same config and probes `FLO_CHAT_MODEL`, `FLO_GUEST_MODEL`, and `FLO_SEARCH_MODEL` with a text call, `FLO_IMAGE_MODEL` with an image call, `FLO_TTS_MODEL` with a TTS call, and `FLO_LIVE_MODEL` with a Live handshake, printing `name model OK (412ms)` or `FAIL <code>: <message>` per row and exiting non-zero if any probe fails. A `model_retired` error means the pinned model id was withdrawn upstream; update the matching `FLO_*_MODEL` variable.

`bun run dev` starts the Vite dev server and proxies `/api` and `/live` to the Go backend (default `http://127.0.0.1:3000`, override with `FLO_BACKEND_URL`). Run `go run ./cmd/flo` in a second terminal.

Open http://localhost:3000. Click the avatar or the **Listen** button to start voice mode; use the chat button for typed messages and expression-frame preview.

In AI Studio, `GEMINI_API_KEY` and `APP_URL` are injected automatically from Secrets/runtime; the local `.env` is only for development.

## Scripts

| Command | What it does |
|---------|--------------|
| `bun run lint` | `tsc --noEmit` (TypeScript check only; no ESLint/Prettier) |
| `bun run build` | Build Vite static assets into `dist/` |
| `bun run dev` | Vite dev server; proxies `/api` + `/live` to the Go backend |
| `go run ./cmd/flo` | Run the Go backend |
| `go run ./cmd/flo -config-check` | Validate config, print it with secrets redacted, exit 0/1 |
| `go run ./cmd/flo -probe-models` | Probe every configured Gemini model, exit 0/1 |
| `go run ./cmd/flo -telemetry-report [days]` | Print local usage/latency aggregates for the last 15 days (or N days) from the SQLite file and exit |
| `go test ./...` | Run Go tests |
| `go build ./cmd/flo` | Build the Go binary |
| `docker compose up --build -d` | Build/start the containerized app (draft) |

## Configuration

| Variable | Required | Purpose |
|----------|----------|---------|
| `GEMINI_API_KEY` | Yes | Server-side Gemini API key (text, TTS, Live) |
| `APP_URL` | In AI Studio | Public URL for self-referential links / callbacks |
| `FLO_DATA_KEY` | Yes | 32-byte base64 AES-GCM key for encrypted SQLite blobs; generate with `head -c32 /dev/urandom \| base64` (or `openssl rand -base64 32`) and back it up with `/data` |
| `FLO_ADDR` | No | Listen address, default `:3000` |
| `FLO_DB_PATH` | No | SQLite file path, default `./data/flo.sqlite` |
| `FLO_WEB_DIR` | No | Built frontend directory, default `./dist` |
| `FLO_AUTH_TTL` | No | Session lifetime for the `flo_session` cookie, default `1h` |
| `FLO_SECURE_COOKIES` | No | Mark `flo_session` Secure even without direct TLS (default false; auto for TLS / `X-Forwarded-Proto: https`) |
| `FLO_BOOTSTRAP_OWNER_PIN` | First run | 4-12 digit owner PIN, hashed with argon2id; used only while `users` is empty |
| `FLO_BOOTSTRAP_OWNER_NAME` | No | Display name for the bootstrapped owner, default `Owner` |
| `FLO_BOOTSTRAP_WIFE_PIN` | First run | 4-12 digit wife PIN, hashed with argon2id; used only while `users` is empty |
| `FLO_BOOTSTRAP_WIFE_NAME` | No | Display name for the bootstrapped wife, default `Wife` |
| `FLO_CHAT_MODEL` | No | Model id for signed-in household members, default `gemini-3.5-flash-lite` |
| `FLO_GUEST_MODEL` | No | Lower-cost model id for guests, default `gemini-3.5-flash-lite` |
| `FLO_TTS_MODEL` | No | Text-to-speech model id, default `gemini-3.8-flash-lite-tts` |
| `FLO_SEARCH_MODEL` | No | Gemini-grounded search model id, default `gemini-3.5-flash-lite` |
| `FLO_IMAGE_MODEL` | No | Gemini image generation model id, default `gemini-3.1-flash-lite-image` |
| `FLO_LIVE_MODEL` | No | Native-audio Live model id, default `gemini-3.8-live` |
| `FLO_TTS_VOICE` | No | Prebuilt TTS voice name, default `Kore` |
| `FLO_TTS_ENABLED` | No | Disable natural TTS without removing typed functionality, default `true` |
| `FLO_RETENTION_INTERVAL` | No | How often the 15-day retention sweep runs, default `24h` (Go duration); `0` disables the ticker and the startup run, a negative or unparseable value fails startup |
| `FLO_BIND_IP` | No | Host IP for the Compose port binding; set to the LXC IP for external Caddy |
| `FLO_TRUSTED_PROXIES` | No | Comma-separated IPs/CIDRs whose forwarding headers are trusted for client-IP attribution (default empty: trust no proxy). Behind the Caddy LXC set the address Caddy connects from, e.g. `172.17.0.1` (Docker bridge gateway) or `127.0.0.1,::1` when Caddy is on the same host; without it every request reports the Caddy IP and the per-IP PIN bucket is household-global, and startup logs a warning when `FLO_SECURE_COOKIES=true` |
| `FLO_ENV_FILE` | No | Path of the dotenv file loaded at startup, default `.env` in the working directory |
| `DISABLE_HMR` | No | Disable Vite HMR and file watching during agent edits |
| `FLO_BACKEND_URL` | No | Dev-proxy target for Vite, default `http://127.0.0.1:3000` |

Telemetry is local-only: each chat turn, Live turn, and tool call appends a row to `usage_events` in the same SQLite file (model, token counts, latency, tool name, error code). `GET /api/telemetry/summary?days=7` returns aggregates for the owner and only the caller's own rows for other members; guests get `403 guest_forbidden`. The retention goroutine deletes rows older than 15 days every `FLO_RETENTION_INTERVAL` and once at startup, logging one line per run. `-telemetry-report [days]` prints the same summary as a text table without starting the server, and works on a copied DB file.

A monochrome lock screen gates the app: pick a household member and enter their PIN, or continue as guest. Session ids live only in an HttpOnly `SameSite=Strict` `flo_session` cookie, are bound to the device's `X-Flo-Device` header, and expire after `FLO_AUTH_TTL`.

Per-user tool credentials and biometric templates are encrypted in SQLite, not stored in `.env`.

## Architecture

```
Browser (src/App.tsx, TypeScript)
   ├─ getUserMedia → PCM16/base64 → WebSocket /live ─┐
   ├─ /api/chat (typed text + WAV TTS fallback)      ├─→ Go (Gin + gorilla/websocket)
   └─ six-frame avatar + analyser loop               │      ├─ Gemini SDK + raw REST/WS gaps
                                                     │      └─ SQLite (identity, history, telemetry)
                                                     └─→ Gemini Live API
```

- Vite builds `dist/`; the Go binary serves it with SPA fallback in production.
- One container, one SQLite volume, one Go process. No Node runtime in the final image.
- Existing Caddy on another LXC owns `*.home` TLS/ingress and proxies `flo.home` to the Flo LXC IP.

## Deployment

Draft artifacts (`Dockerfile`, `.dockerignore`, `compose.yaml`, `.github/workflows/ci.yml`) are being prepared for operator review before commit. They build the frontend with Bun, build the Go binary with CGO, and run a slim image with a persistent `/data` volume. Do not commit or push them until the operator has seen them.

## Documentation

- `AGENTS.md` — entry gate: intent, stack, conventions, hard rules.
- `PROJECT-ROADMAP.md` — living plan and scope-creep defense.
- `docs/design/requirements.md` — requirements and recorded decisions.
- `docs/design/architecture.md` — Go modular-monolith architecture proposal.
- `docs/design/DESIGN.md` — full design document: diagrams, user stories, code placement, phases.
- `openwiki/quickstart.md` — generated evidence index (optional just-in-time context; currently describes the pre-Go scope).
