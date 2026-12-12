# Flo AI Assistant

A minimalist personal AI assistant built around the illustrated avatar Flo. Tap the microphone for a real-time Gemini Live voice conversation, or open the text drawer to type a note and hear Flo reply with speech.

Flo is becoming a private, multi-user household appliance: recognition suggests who is speaking, but PIN/presence authorizes private tools and history. It also serves as a small, operable reference app for containerization / CI-CD learning. The frontend is TypeScript/React/Vite; the backend is Go; Docker/CI/deploy artifacts are drafted here for review before commit.

## Features

- **Voice mode:** browser mic audio → WebSocket `/live` → Gemini Live; streamed 24 kHz PCM playback with analyser-driven avatar animation, server-side `google_search` grounding for fresh answers, and a voice tool bridge that lets her call Flo's own non-destructive tools (music, reads, maps) inside the same audio turn. Live bills per second of streamed audio, silence included, so ten seconds with no speech, no model audio and no transcript closes the session on its own and returns the avatar to "toca no microfone para falar"; an unanswered confirmation pauses that watchdog, because reading is not an empty room.
- **Typed chat fallback:** `POST /api/chat` → text reply + optional TTS WAV. The browser asks for the streamed NDJSON body, so the answer appears as soon as the model turn exists while speech is still being synthesized; replies render a small safe markdown subset (bold, italics, inline/fenced code, headings, lists) built from React elements, never raw HTML.
- **Stop-motion avatar:** six monochrome flipbook frames (`base`, `talk_mid`, `talk_open`, `talk_o`, `listening`, `thinking`) with choppy viseme stepping.
- **Household music server:** an owner can link Soulbeet (Navidrome + beets) once from the settings drawer through its OAuth 2.1 remote MCP endpoint. Flo registers ten read tools (search, album, browse, playlists, starred, listening history) plus three confirmed writes (acquire, create playlist, add tracks); nothing destructive is ever registered, guests never see a `soulbeet.*` declaration, and voice only advertises the reads. A second, read-only Subsonic client lets `music.play` search the same collection and stream it through a signed proxy, so neither the Soulbeet token nor the Navidrome password reaches the browser.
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
bun run test                 # vitest unit tests (markdown renderer)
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
| `bun run test` | Run the frontend unit tests (vitest) |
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
| `FLO_AI_PROVIDER` | No | `gemini` (default) keeps every model on Gemini; `opencode` moves only text chat and its tool turns to an OpenCode Go plan — voice, TTS, grounded search, maps, and images stay on Gemini |
| `FLO_OPENCODE_BASE_URL` | No | OpenCode inference base URL, default `https://opencode.ai/inference/go` |
| `FLO_OPENCODE_PLAN` | No | Allowance tier used for the Go math: `go` (default), `go-plus`, `go-teams` |
| `FLO_OPENCODE_FALLBACK_MODEL` | No | Last-resort model id when the selected model disappears from the catalog; empty picks the cheapest featured tool-capable model |
| `FLO_OPENCODE_API_KEY` | No | Boot-time OpenCode key; a key saved in the owner settings panel always wins, and neither copy is printed by `-config-check` or written to logs |
| `FLO_ADMIN_ELEVATION_TTL` | No | How long an owner PIN unlock of the settings panel lasts, default `15m` (clamped to `1m`-`1h`) |
| `FLO_TTS_MODEL` | No | Text-to-speech model id, default `gemini-3.8-flash-lite-tts` |
| `FLO_SEARCH_MODEL` | No | Gemini-grounded search model id, default `gemini-3.5-flash-lite` |
| `FLO_IMAGE_MODEL` | No | Gemini image generation model id, default `gemini-3.1-flash-lite-image` |
| `FLO_LIVE_MODEL` | No | Native-audio Live model id, default `gemini-3.8-live` |
| `FLO_LIVE_GROUNDING` | No | Give the Live session the server-side `google_search` tool, default `true`; a model that refuses it is retried once ungrounded |
| `FLO_LIVE_TOOLS` | No | Let the voice model call Flo's non-destructive tools (`music.*`, to-do/calendar reads, `maps.search`), default `true`; destructive tools are never advertised on `/live` |
| `FLO_TTS_VOICE` | No | Prebuilt TTS voice name, default `Leda` |
| `FLO_TTS_ENABLED` | No | Disable natural TTS without removing typed functionality, default `true` |
| `FLO_RETENTION_INTERVAL` | No | How often the 15-day retention sweep runs, default `24h` (Go duration); `0` disables the ticker and the startup run, a negative or unparseable value fails startup |
| `FLO_MUSIC_DIR` | No | Directory scanned at startup for playable audio (`.mp3 .m4a .aac .ogg .oga .flac .wav`, recursive, max 5,000 tracks / 200 MB each), default `./data/music`; a missing directory is an empty library, not an error |
| `FLO_MUSIC_UPLOAD_MB` | No | Largest file the owner may upload from the browser panel, default `200`; `0` disables uploads |
| `FLO_DEFAULT_MUSIC_GAIN` | No | Default playback gain in [0,1] (percent shown is `round(gain*100)`), default `0.25`; out of range fails startup |
| `FLO_MUSIC_SOURCES` | No | JSON array of `{"id","label","url"}` radio streams, default TSF + Rádio Comercial; ids match `^[a-z0-9-]{1,32}$` and are unique, labels are 1-60 characters, URLs must be `https` unless `FLO_MUSIC_ALLOW_HTTP=true` |
| `FLO_MUSIC_ALLOW_HTTP` | No | Allow `http://` stream sources for a LAN station, default `false` |
| `FLO_MUSIC_SOMAFM_ENABLED` | No | Expose the 51 SomaFM channels as `somafm-<id>` sources, default `true`; `false` keeps SomaFM tools inert without failing startup |
| `FLO_MUSIC_SOMAFM_FORMAT` | No | SomaFM stream suffix: `mp3` (default), `aac`, `aac-64`, `aac-32`; invalid values fail startup |
| `FLO_MUSIC_SOMAFM_HOST` | No | Primary SomaFM ice host, default `ice5.somafm.com` |
| `FLO_MUSIC_SOMAFM_FALLBACK_HOST` | No | Host probed when the primary ice host is unreachable, default `ice6.somafm.com` |
| `FLO_MUSIC_SOMAFM_REFRESH` | No | Catalogue refresh interval (Go duration), default `12h`; `0` disables the repeat, negative or unparseable fails startup |
| `FLO_SOULBEET_MCP_URL` | No | MCP endpoint of the household music server, default empty (MCP off); the owner still has to authorize it once in the settings drawer. Must be an absolute `http(s)` URL |
| `FLO_NAVIDROME_URL` | No | Subsonic API root for remote playback, default `https://music.home/api/navidrome-proxy/rest`; empty or missing credentials disables the remote source without affecting MCP |
| `FLO_NAVIDROME_USER` | No | Subsonic user for the read-only playback client, default empty |
| `FLO_NAVIDROME_PASSWORD` | No | Subsonic password, used only for the server-side salt+md5 token scheme and never sent to the browser; default empty |
| `FLO_BIND_IP` | No | Host IP for the Compose port binding; set to the LXC IP for external Caddy |
| `FLO_TRUSTED_PROXIES` | No | Comma-separated IPs/CIDRs whose forwarding headers are trusted for client-IP attribution (default empty: trust no proxy). Behind the Caddy LXC set the address Caddy connects from, e.g. `172.17.0.1` (Docker bridge gateway) or `127.0.0.1,::1` when Caddy is on the same host; without it every request reports the Caddy IP and the per-IP PIN bucket is household-global, and startup logs a warning when `FLO_SECURE_COOKIES=true` |
| `FLO_ENV_FILE` | No | Path of the dotenv file loaded at startup, default `.env` in the working directory |
| `DISABLE_HMR` | No | Disable Vite HMR and file watching during agent edits |
| `FLO_BACKEND_URL` | No | Dev-proxy target for Vite, default `http://127.0.0.1:3000` |

Telemetry is local-only: each chat turn, Live turn, and tool call appends a row to `usage_events` in the same SQLite file (model, token counts, latency, tool name, error code). `GET /api/telemetry/summary?days=7` returns aggregates for the owner and only the caller's own rows for other members; guests get `403 guest_forbidden`. The retention goroutine deletes rows older than 15 days every `FLO_RETENTION_INTERVAL` and once at startup, logging one line per run. `-telemetry-report [days]` prints the same summary as a text table without starting the server, and works on a copied DB file.

A monochrome lock screen gates the app: pick a household member and enter their PIN, or continue as guest. Session ids live only in an HttpOnly `SameSite=Strict` `flo_session` cookie, are bound to the device's `X-Flo-Device` header, and expire after `FLO_AUTH_TTL`.

Per-user tool credentials and biometric templates are encrypted in SQLite, not stored in `.env`.

Owners get a settings panel (the `[ definições ]` button, after re-entering their PIN) with two tabs: **modelos** chooses the default provider, the plan tier, a provider and model for household members and for guests (independently — one audience can run on OpenCode Go while the other stays on Gemini), a model per function (household voice, guest voice, web/maps search, images, speech synthesis — each a Gemini row picked from the key's own model list), accepts a new OpenCode key (written once, never displayed again), and closes with the monthly cap, spend so far, three gauges (5-hour, weekly, monthly allowance) and a 30-day table from the provider's usage export; **música** connects or disconnects the Soulbeet MCP server and shows whether the grant is live and how many tools are registered. Both tabs are owner-only. For guests, any text-capable catalog model can be selected, and an unusable model falls back to another featured tool-capable model with a banner instead of failing. `-probe-models` checks both backends and, for OpenCode, prints the catalog, the models each role resolved to, and one live turn per model.

## Music

Flo plays two things: your own audio files on the LXC, and radio streams. Both are
resolved server-side and played by the browser — the Go backend only serves bytes
(`http.ServeContent`, so Range and `If-Modified-Since` work) and never decodes or
proxies audio.

- **Library.** `FLO_MUSIC_DIR` (default `./data/music`) is scanned once at startup,
  recursively, skipping symlinks, files over 200 MB, and anything past 5,000 tracks.
  Track ids are `sha256(relative path)[:16]`, so they survive restarts; `GET
  /api/music/track/{id}` serves them to signed-in members only.
- **Panel.** Members list the library and their favourites from the UI; the
  owner can upload a file (up to `FLO_MUSIC_UPLOAD_MB`, default 200 MB, `0`
  disables) or delete one, and the index reloads so `music.play` sees the
  change on the next turn.
- **Streams.** `FLO_MUSIC_SOURCES` is a JSON array of `{"id","label","url"}`; the
  default is TSF and Rádio Comercial. `GET /api/music/sources` returns ids and
  labels only — URLs never reach the browser until the model asks to play one.
- **SomaFM.** `FLO_MUSIC_SOMAFM_ENABLED` (default `true`) exposes all 51 SomaFM
  channels as `somafm-<id>` sources, for example `somafm-groovesalad` labelled
  "Groove Salad — SomaFM". The channel list is embedded in the binary and served
  immediately; Flo refreshes it from `somafm.com/channels.json` in the background
  every `FLO_MUSIC_SOMAFM_REFRESH` (default `12h`, `0` disables the repeat) and
  caches it as `somafm-channels.cache.json` beside the SQLite file. A failed
  refresh keeps the previous list and logs once; it never blocks startup.
  `FLO_MUSIC_SOMAFM_FORMAT` picks `mp3` (default), `aac`, `aac-64`, or `aac-32`;
  `FLO_MUSIC_SOMAFM_HOST` and `FLO_MUSIC_SOMAFM_FALLBACK_HOST` default to
  `ice5`/`ice6.somafm.com`. SomaFM rejects non-browser clients, so Flo sends a
  browser User-Agent for both the catalogue and the audio stream.
- **Matching.** `music.play {"query":"soul ou jazz"}` searches the local library,
  your configured streams, and the SomaFM catalogue together, using curated tags
  and moods distilled from each channel's description; the result carries up to
  three `alternatives` so Flo can mention them. `music.find` lists up to six
  matching stations without playing anything.
- **Favourites.** Members can save stations with `music.favourite`, list them with
  `music.favourites`, remove them with `music.unfavourite`, and play a random one
  with `music.play {"favourites":true}`. Favourites are per-user rows in SQLite
  and guests are denied.
- **Now playing.** `music.now_playing {"source":"somafm-groovesalad"}` reports the
  current track and the last five from SomaFM's public song feed (60 s cache).
  Local tracks and other radio streams return `unsupported` with an honest answer
  instead of guessing.
- **Gain.** The server owns the level per member: `user_music_gain` stores one
  percent per user, `music.play` returns both `defaultGain` (the
  `FLO_DEFAULT_MUSIC_GAIN` fallback, 25%) and `currentGain` (the member's stored
  level), and `music.set_gain` takes exactly one of `delta` (relative step; voice
  maps "aumenta o volume" to `0.10` and "um bocado" to `0.05`) or `gain`
  (absolute `0..1`). The spoken percentage is clamped to 0–100 and stored, so a
  later turn and the on-screen slider agree. Guests stay stateless and compute
  from the default. `POST /api/music/gain {"gain":0..1}` is the player UI's write
  path (member sessions only; out-of-range values are rejected, not clamped) and
  answers `{"gain":0.35,"percent":35}`. The browser applies the level and keeps
  its own jump prompt; the server never touches the audio element.
- **Remote library (Soulbeet).** When `FLO_NAVIDROME_USER` and
  `FLO_NAVIDROME_PASSWORD` are set, `music.play {"source":"navidrome",
  "query":"once in a lifetime"}` searches the household's Subsonic collection.
  One match plays directly; several matching titles return `needs_choice` with
  the options instead of guessing. The detail URL is
  `/api/music/remote/{id}?t=…`, signed for five minutes and bound to the track,
  member, and device; the handler verifies it, adds the Subsonic salt/token
  server-side, and proxies the stream with Range support so seeking works.
- **Across a lock.** Locking stops the microphone, the voice socket, and the
  chat, but not the speaker: playback continues and the lock screen carries the
  same player strip, with a volume slider that stays local because no session
  exists to persist against. A different member (or a guest) taking over the
  screen stops it.

### Soulbeet MCP

`FLO_SOULBEET_MCP_URL` (for example `https://music.home/mcp`) enables a
read-mostly MCP client. On boot Flo registers the tools already discovered for
that server from SQLite, so an unreachable Soulbeet never blocks startup. The
owner connects from **definições → música** after entering the elevation PIN:
Flo discovers the protected-resource and authorization-server metadata,
registers itself as a client (dynamic client registration), opens the consent
page with PKCE, and stores the returned grant encrypted with `FLO_DATA_KEY`.
Refresh tokens rotate; a revoked grant answers `mcp_reauth_required` and the
settings card shows the connection as needing authorization again.

Every tool is mapped through an explicit allowlist before it enters Flo's
registry — the model never sees a Soulbeet tool that Flo did not choose. Reads
(`soulbeet.status`, `stats`, `search`, `find`, `album`, `browse`, `playlists`,
`playlist`, `starred`, `history`) are guest-denied and voice-safe; writes
(`soulbeet.acquire`, `playlist.create`, `playlist.add`) are typed-only because
`/live` has no approval surface; `acquire` starts downloads and therefore also
needs the confirmation sheet, while the two additive playlist writes run
directly. Anything else — including Soulbeet's destructive tools — is never
registered. Discovery failures after a successful consent are retried on the
next turn; the grant is kept either way. Milestones 1 and 2 are implemented: all
ten reads plus the three writes; playback (`music.play`) arrives with M3.

Routes: `GET /api/mcp/status` reports `connected`, `needsAuth`, scope, and
expiry without exposing tokens; `POST /api/mcp/connect` and
`POST /api/mcp/disconnect` require an owner session and elevation;
`GET /api/mcp/oauth/callback` is the unauthenticated browser redirect whose
single-use state identifies the actor. When MCP is not configured,
every route answers `503 mcp_unavailable`.

Under Docker, `/data` is one named volume, so the library lives at `/data/music`;
set `FLO_MUSIC_DIR=/data/music` and copy files into that volume instead of adding a
second mount.

## Chat wire contract

`POST /api/chat` answers in one of two bodies, chosen by the request's `Accept` header:

- `application/json` (default): one JSON object — `reply`, optional `audioWavBase64`, `requestId`, `model`, `toolResults`. Used by older clients and by anything that does not ask to stream.
- `application/x-ndjson`: one JSON object per line, flushed as each part becomes ready.
  1. `{"type":"reply","reply":"…","requestId":"…","model":"…","toolResults":[…]}` — written before TTS runs, so the text renders immediately.
  2. `{"type":"audio","audioWavBase64":"…"}` — written once speech exists; omitted when TTS failed or was skipped.
  3. `{"type":"done"}` — closes the stream.

A stream that ends before a `reply` frame is a protocol failure the browser reports instead of rendering an empty answer. Streamed responses are exempt from the request-id buffering middleware, so the id travels inside the `reply` frame rather than in an `X-Request-Id` header.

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

One app container plus one SQLite volume on the Flo LXC; the home's existing Caddy owns ingress. `Dockerfile`, `.dockerignore`, `compose.yaml` and `.github/workflows/ci.yml` build the frontend with Bun, build the Go binary with CGO, and run a slim image with a persistent `/data` volume.

```sh
git clone <repo> flo-ai-assistant && cd flo-ai-assistant
cp .env.example .env          # FLO_DATA_KEY, GEMINI_API_KEY, bootstrap PINs
docker compose up -d --build
docker compose ps             # flo should be healthy
docker compose exec flo /app/flo -probe-models   # text + Live models, one live turn each
docker compose exec flo /app/flo -probe-models -probe-media   # also image + TTS (billable)
docker compose exec flo /app/flo -probe-live-search           # does the Live model accept google_search?
```

Set `FLO_BIND_IP` to the LXC's IP when another host (the Caddy LXC) proxies to it, and `FLO_SECURE_COOKIES=true` because the public origin is HTTPS even though Flo itself speaks plain HTTP. `FLO_TRUSTED_PROXIES` must contain the address Caddy connects from *as Flo sees it* (the Caddy LXC's IP, or the Docker bridge gateway `172.17.0.1` when the proxy is on the same host); without it every request looks like the same client and the per-IP PIN bucket becomes household-wide.

Caddy site block on the ingress host (Caddy v2 proxies WebSocket upgrades for `/live` with no extra config):

```caddyfile
flo.home {
    tls internal
    reverse_proxy FLO_LXC_IP:3000
}
```

Reload, then verify from a machine that resolves `flo.home`:

```sh
docker exec caddy caddy reload --config /etc/caddy/Caddyfile   # or: systemctl reload caddy
curl -sI https://flo.home/healthz                              # 200
```

`tls internal` signs with Caddy's local CA, so every client needs that root once: `docker exec caddy cat /data/caddy/pki/authorities/local/root.crt > caddy-root.crt` and install it on the Surface and the phones — otherwise the certificate warning also costs the microphone, because `getUserMedia` needs a trusted secure context.

Backups: `docker run --rm -v flo-ai-assistant_flo-data:/data -v "$PWD":/backup alpine tar czf /backup/flo-data-$(date +%F).tgz -C /data .` (the volume holds SQLite and the encrypted keys; `FLO_DATA_KEY` must be backed up separately — without it the stored credentials cannot be read).

## Documentation

- `AGENTS.md` — entry gate: intent, stack, conventions, hard rules.
- `PROJECT-ROADMAP.md` — living plan and scope-creep defense.
- `docs/design/requirements.md` — requirements and recorded decisions.
- `docs/design/architecture.md` — Go modular-monolith architecture proposal.
- `docs/design/DESIGN.md` — full design document: diagrams, user stories, code placement, phases.
- `openwiki/quickstart.md` — generated evidence index (optional just-in-time context; currently describes the pre-Go scope).
