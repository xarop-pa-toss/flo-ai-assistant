# PROJECT-ROADMAP — Flo AI Assistant

## 1. Intent statement (verbatim)

Build a private, self-hosted, multi-user voice/chat home appliance where the monochrome illustrated Flo avatar in a TypeScript PWA listens, speaks, and safely acts on each household member's own tools through a Go backend, deployed as a small Docker/CI teaching example behind the home's existing Caddy.

Operator selection: primary intent is **both** the household assistant AND the DevOps/deployment training reference. Harness artifacts: AGENTS.md, PROJECT-ROADMAP.md, OpenWiki index (`openwiki/`), README.md, plus `docs/design/` workpapers. Original hard rules were monochrome UI, single-server architecture, and operator-owned deployment. **Superseded by explicit operator grant**: agent may draft Docker/CI/deploy artifacts, but must show them before any commit or push. Confirmed topology reuses the existing Caddy; no second Caddy in the Flo LXC initially. Backend language is Go; frontend stays TypeScript/React/Vite.

## 2. Current state

- Go backend (current): `cmd/flo/` serves the Vite bundle plus `POST /api/chat`, `POST /api/tools`, `POST /api/tools/confirm`, and `/live`. `/live` is a `gorilla/websocket` bridge with an auth-first frame, Gemini Live relay (audio, input/output transcription, text, end-turn, interruption, typed `confirm` frame, clean close) and 14 WS tests in `internal/httpapi/live_test.go`. `/live` and `/api/chat` now require a cookie-bound, device-bound session; PIN or guest entry happens on a monochrome lock screen, and the Phase 4 placeholder authenticator was deleted. The Express prototype (`server.ts`) was deleted after parity. Phase 7 added a typed tool registry, a 5-minute actor-bound confirmation gate, per-user encrypted credentials, guest denials, and six adapters; `cmd/flo` now loads `.env` (real env wins) and supports `-config-check` / `-probe-models`.
- Frontend (`src/App.tsx`): six-frame stop-motion Flo avatar, mic button, text drawer, live transcript, 16 kHz mic streaming and 24 kHz playback. This stays; no frontend rewrite.
- Harness baseline: AGENTS.md, this roadmap, README.md, generated OpenWiki index. OpenWiki pages describe the pre-design Express scope and must be regenerated after source changes; do not hand-edit them.
- Design & deployment baseline committed in `4b108b6`: `docs/design/requirements.md` (R-01…R-25, D-001…D-029), `docs/design/architecture.md`, `docs/design/DESIGN.md` (canonical §5 contracts), draft `go.mod`, and baseline Docker/CI/deploy files (`Dockerfile`, `.dockerignore`, `compose.yaml`, `.github/workflows/ci.yml`). Further Docker/CI/deploy edits still require operator review before commit.
- Go scaffold & contract baseline: `cmd/flo/` and `internal/` (`config`, `httpapi`, `auth`, `recognition`, `tools`, `store`, `testutil`) are implemented with contract tests, symlink/traversal-safe SPA serving, Vite `/api` + `/live` proxy (D-029), and extracted `src/audio/pcm.ts` and `src/components/AvatarStage.tsx`. `bun run lint` is `tsc --noEmit` only; no ESLint/Prettier config.
- Telemetry (Phase 8): `usage_events` in the same SQLite file records every chat, Live, and tool call with model, token counts, latency, tool name, outcome, and error code; the monochrome `[ usage ]` drawer and `GET /api/telemetry/summary?days=1|7|15` read aggregates locally, and `-telemetry-report N` prints the same table offline. Nothing leaves the box.
- Voice path (Phase 14): `/live` carries server-side `google_search` grounding plus the actor's live-safe tool declarations; `toolCall` frames are executed through `Registry.Invoke` and answered with `SendToolResponse`. Destructive writes remain typed-only until voice confirmation is designed. Blink rate in `selectAvatarFrame` is half the original cadence.
- Now: Phase 6 — Recognition spike and consent UI. The operator unblocked it on 2026-12-09 (Surface Pro 4 plus their own phone is enough), so the protocol in `docs/design/phase6-recognition-spike.md` is ready to run; it is the only phase waiting on hands-on bench time rather than code. Phase 12 is code-complete apart from the operator's own library files, and Phase 11 (admin console) is partially built: the foundation landed in `7c3a0e3` (admin audit, config policy, admin HTTP surfaces, elevated sessions), while the remaining admin drawer surfaces are still unbuilt. Phase 15 landed in `774337f` and `950496b`. Phase 16 (Soulbeet MCP and Navidrome playback) is code-complete in `52e4b67`, `87ae08c`, `617312a`, and `ccaefcf`; only the operator's live acceptance (below) is open. Phase 17 (service hub) was added on 2026-12-11 at the operator's request; M1 is implemented (static list plus hub drawer) and only the operator's own service rows are outstanding; M2 (routes harvested from Caddy's own JSON, with liveness dots and a refresh control) shipped in `c1bb277` and `8fa6f73`. Models are now chosen per function rather than per audience: chat and guest follow `ai.provider`, while voice, streaming voice, web/maps search, images and TTS each keep a Gemini-only row fed by the live `Models.List` catalog.
- Closed on operator decision: Phase 9 — the `/data` restore drill is replaced by the operator's nightly Proxmox backups of the LXC; the manual volume dump stays documented in `README.md:255`, including the `FLO_DATA_KEY` caveat that makes the credentials unreadable without it.

## 3. Planned phases

### Phase 0 — Harness baseline (DONE)
Goal: AGENTS.md, PROJECT-ROADMAP.md, README.md, OpenWiki index exist. Success: all present.

### Phase 1 — Design baseline (DONE)
Goal: requirements workpaper + `docs/design/DESIGN.md` + aligned contract-first Go architecture. Success: R-01…R-25 and D-001…D-029 recorded; `DESIGN.md` §5 canonical contracts synced; monolith approved; split trigger is telemetry evidence.

### Phase 2 — Go scaffold & toolchain (DONE)
Goal: implement Go scaffold (`cmd/flo/main.go`, `internal/config`, `internal/httpapi/{routes,static}.go` with `dist/` SPA fallback), add contract tests for WS auth handshake, `AuthSession`, `RecognitionResult`, `ToolResult`, and 15-day retention (`internal/testutil/`), configure Vite HMR proxy for `/api` and `/live` to Go `:3000` (D-029), and start frontend extraction (`src/audio/pcm.ts`, `src/components/AvatarStage.tsx`) without visual change. Keep `go.mod` at `go 1.24.0`. Success: `go test ./...` / `go build ./cmd/flo` (with CGO/gcc) and frontend lint/build pass (using `npm` without committing `package-lock.json` when `bun` is absent locally; `bun` and `docker build` verified in CI / server host); contract seams have named tests.

### Phase 3 — Chat endpoint parity in Go (DONE)
Goal: implement `cmd/flo`, Gin engine, `internal/httpapi/chat.go`, `internal/gemini/client.go`; move `POST /api/chat` from Express to Go with identical request/response shape including `audioWavBase64`. Success: `src/App.tsx` typed fallback works unchanged against Go.
Evidence: Go `POST /api/chat` returns the same `reply`/`audioWavBase64`/`requestId`/`model` shape; the typed fallback in `src/App.tsx` ran unchanged against Go, and `server.ts` was deleted after Phase 4 parity.

### Phase 4 — Live WebSocket parity + auth handshake (DONE)
Goal: implement `/live` with `gorilla/websocket`, first-message auth handshake, Gemini Live bridge, input/output transcription, audio/text frames, and error/closed events. Success: existing mic UI works unchanged; missing/invalid auth closes the socket; delete `server.ts` after parity.
Evidence: Go `/live` bridge with auth-first frame; 14 WS tests in `internal/httpapi/live_test.go`; `server.ts` deleted; Vite `/api` + `/live` proxy unchanged (D-029). The same-origin + device-fingerprint placeholder this phase used was replaced by real PIN/session identity in Phase 5.

### Phase 5 — Identity and session slice (DONE)
Goal: SQLite users, hashed PINs, phone-bound vs tablet sessions, 1h configurable TTL, same-person resume, different-person invalidation, guest role. Success: wrong-person access fails; guest cannot read private history or use private tools.
Evidence: SQLite users/sessions/conversations/messages/credentials/biometric_templates/tool_audit tables; argon2id PINs; HttpOnly `SameSite=Strict` cookie sessions whose ids never appear in JSON, rotated on re-login; device binding via `X-Flo-Device`; `FLO_AUTH_TTL` (default 1h); guest role with no history and no persistence; `GET /api/history` 15-day window; AES-256-GCM vault under `FLO_DATA_KEY`; per-user and per-IP PIN rate limiting (5/10min); bootstrap users from `FLO_BOOTSTRAP_OWNER_PIN` / `FLO_BOOTSTRAP_WIFE_PIN` (+ optional `*_NAME`); `/live` validates sessions instead of the Phase 4 fingerprint placeholder; `internal/conversation` orchestrates history. Tests and runtime probes prove cross-account denial both directions, TTL expiry, device mismatch on `/api/history` and `/live`, guest history denial, 429 after 5 failed PINs, rotated ids on re-login, and guest login not killing other sessions. Security review found one blocking issue (session id returned in JSON) and nine hardening findings, all fixed before commit: `4d56e27`, `e811fba`, `7c105d8`.

### Phase 6 — Recognition spike and consent UI (READY)
Goal: prove local browser wake word on Android Chrome and Surface Edge; push-to-talk fallback where it fails; explicit enroll, visible capture indicator, per-person template delete. Success: spike result recorded; recognition returns hints only and never grants authorization. Unblocked 2026-12-09: the operator has the Surface Pro 4 (Windows 10) running and their own Android phone, which the operator confirmed is enough to measure the hint quality; the second phone is optional and the fleet in the protocol is now two devices. Spike protocol and consent contract written: `docs/design/phase6-recognition-spike.md` — device matrix, 14-step runnable protocol with fixed pass criteria, worst-device decision gates, consent UI contract, and data/privacy rules; no recognition code and no dependencies added.

### Phase 7 — Tool runtime and adapters (DONE)
Goal: typed Go `Tool[In,Out]`, per-user credential resolver, confirmation gate, spoken+readable results; REST adapters for web search, images, music gain, maps, todo/calendar CRUD. Success: errors and confirmations are visible and audible; no cross-account credential leakage; guest lower-cost model honored.
Evidence: `internal/tools/{registry,confirmation,credentials,schema}.go` plus adapters `todo`, `calendar`, `music`, `search` (`search.web`), `maps` (`maps.search`), and `images` (`images.generate`); `POST /api/tools`, `POST /api/tools/confirm`, chat function calling with additive `toolResults`, the `/live` `confirm` frame, and `ToolDetail.tsx` + `ConfirmationSheet.tsx`. Real-key end-to-end proof: text chat 200 in 0.64s; chat+TTS 200 with 254,828 base64 chars of WAV; `search.web` answered "The capital of Portugal is Lisbon."; `images.generate` returned a 1.13 MB base64 image; "Add milk to my todo list" executed `todo.add` and returned `toolResults`; `/live` on `gemini-3.8-live` produced `connected`, 9 `audio` frames (84,484 base64 chars), transcripts "Live "/"works.", and `turn_complete`.

### Phase 8 — Telemetry and retention (DONE)
Goal: local SQLite events and in-app cost/latency view; daily 15-day deletion sweep; decide recognition extraction from evidence. Success: a week of local data exists; no off-box metrics; extraction decision recorded, not guessed.
Evidence: local `usage_events` rows carry real token counts (verified live: `inputTokens:792`, `outputTokens:11`); a calendar-anchored 15-day sweep runs on a daily single-flight scheduler (`FLO_RETENTION_INTERVAL`, `0` disables it); `GET /api/telemetry/summary?days=1|7|15` serves aggregates and returns `403 guest_forbidden` to guests; `-telemetry-report N` prints the same table offline from a copied DB; the monochrome `[ usage ]` drawer shares one slot with chat so a pending confirmation can never be painted over. Recording is queued and best-effort: a slow disk drops events instead of delaying a spoken reply.
**Extraction decision: PENDING DATA, not guessed.** The modular monolith stands until on-box telemetry clears one of these recorded tests, and "no evidence" is a valid answer that keeps the monolith:

1. chat p95 latency exceeds 2.5 s for 3 consecutive days while CPU is below 50%;
2. measured RSS exceeds 80% of the LXC memory limit for 3 days; or
3. a single tool adapter accounts for >60% of p95 tool latency for a week.

Only then does module extraction get designed, and the specific criterion that fired selects which module moves first.

### Phase 9 — Deployment learning material (DONE)
Goal: reviewed Dockerfile, `.dockerignore`, `compose.yaml`, and GitHub Actions workflow using existing Caddy ingress. Success: operator reviews artifacts before commit; CI checks frontend, Go backend, and image build; `flo.home` resolves through the existing Caddy; WireGuard remains the only remote path.
Evidence so far (`906584a`): deployment artifacts are hardened and committed — bun pinned to 1.2.23 so `--frozen-lockfile` cannot drift, `go vet` and `gofmt -l` are required CI gates, container logs are bounded (`json-file`, 10m × 3), and `stop_grace_period: 20s` gives HTTP shutdown and the telemetry queue time to drain. **Verified:** `flo.home` resolves through the existing Caddy on its own LXC (`192.168.10.x` → `FLO_LXC_IP:3000`), with `FLO_BIND_IP`, `FLO_SECURE_COOKIES=true`, and `FLO_TRUSTED_PROXIES` naming the Caddy LXC plus `172.17.0.1` so the real client IP and the per-IP PIN limiter behave. **Closed 2026-12-09 on the operator's decision:** the `/data` restore drill is replaced by the nightly Proxmox backups of the LXC, which the operator already runs; the manual dump command and its `FLO_DATA_KEY` caveat remain documented in `README.md:255` so the drill can still be run by hand. No restore was executed against a scratch container, and that is the accepted risk behind this closure rather than an oversight.

### Phase 10 — Portuguese household (IN PROGRESS)
Goal: Flo speaks and writes the language the household addresses her in — European Portuguese (pt-PT) by default, mirroring the language of the last user turn, never Brazilian Portuguese when speaking Portuguese. Success: a Portuguese turn gets pt-PT text and audio, an English turn is mirrored, no reply mixes languages, and the wake phrases are `olá flo` (primary) and `hey flo` (fallback). Both accepted. Evidence: `internal/lingo` (deterministic detector plus context-carried turn language), bilingual `FloSystemInstruction` rules, localized fallback line and error speech, pt-PT strings in every tool adapter and confirmation prompt, `FLO_TTS_LANGUAGE` (default `pt-PT`) wired into `/api/chat` TTS and the Live session, and R-26 recorded in `docs/design/requirements.md`. Commit: `feat(i18n): default to pt-PT and mirror the user's language` (landed in the Phase 10 work; the pt-PT strings are exercised by the tool and HTTP tests, and `internal/lingo` carries the detector tests).

### Phase 11 — Admin console (PARTIAL — FOUNDATION LANDED)
Goal: one monochrome admin drawer (settings, users, PINs, credentials, sessions, recognition templates) so household changes no longer require SQLite surgery; config stays in one place with DB > env > compiled-default precedence, and admin is a capability on the owner with a separate admin PIN and a 10-minute elevation window. Status: foundation implemented in `7c3a0e3` — `internal/admin/audit.go`, `internal/config/policy.go` (DB-over-env resolution with shadowed values), `internal/httpapi/admin.go`, `internal/store/{admin_audit,app_settings}.go`, `sessions.admin_elevated_at` and the admin migration tests; the remaining admin drawer surfaces (users, PINs, credentials, sessions, recognition templates) are unbuilt. Design: `docs/design/admin-console.md` (operator decisions recorded 2026-12-03). Success: settings resolve with the shadowed env value shown and a per-key reset; every destructive admin action is confirmed and audited in `admin_audit`; no PIN or secret is ever returned or logged; nothing admin is reachable from `/live` or the chat tool path; `go test ./...`, `bun run lint` and `bun run build` stay green per phase.

### Phase 12 — Music playback (IN PROGRESS)

> Phase 16 changed one Phase 12 premise: the household library may now live in Soulbeet/Navidrome instead of only `FLO_MUSIC_DIR`. Flo keeps its local library and adds the remote one; the decision Phase 12 left open is settled there.
Goal: Flo plays both the operator's own files on the LXC and configured radio streams, with a 25% default gain that the operator can change in config now and in the admin console later. Library files are scanned once at startup and served by Go with Range support; streams play directly in the browser, so the server never proxies or decodes audio. Scope also includes SomaFM: all 51 public channels as `somafm-<id>` sources from an embedded snapshot refreshed in the background (never blocking startup, previous data kept on failure, cache beside SQLite), description-derived tags/mood used by `music.find` and fuzzy `music.play` with alternatives, per-user favourites (`music.favourite`/`music.unfavourite`/`music.favourites`, random via `music.play {"favourites":true}`, guests denied), and `music.now_playing` from SomaFM's song feed with an honest `unsupported` answer elsewhere. Success: `music.play` and `music.stop` are live tools with no confirmation, `music.set_gain` keeps its large-jump gate, a member with a stored gain hears it back as `currentGain` and playback starts at it (Phase 15 item 1 moved gain ownership to the server, so the old "offer 25% after 5 seconds" prompt is gone), a spoken change moves the level by 0.10 or 0.05 and clamps at 0-100, guests stay stateless on the default and never read the library, `GET /api/music/sources` exposes ids and labels but no URLs, the SomaFM catalogue and now-playing lookups survive an offline refresh without failing startup, and `go test ./...`, `go vet ./...`, `gofmt -l`, `bun run lint` and `bun run build` stay green.

**UI CRUD (requested 2026-12-09, done).** The music strip expands into a panel so the household stops needing SSH for the library: `GET /api/music/library` lists tracks (id, title, artist, size) with `total`, `uploadMaxBytes` and `canManage`; the owner can `POST /api/music/library` (multipart, 200 MB default cap via `FLO_MUSIC_UPLOAD_MB`, extension allowlist, never overwrites — `song-2.mp3` instead) and `DELETE /api/music/library/{id}` (id resolved through the index, never a path from the request, and an inline `apagar?` confirm in the row); favourites get direct endpoints (`GET/POST /api/music/favourites`, `DELETE /api/music/favourites/{source}`) so starring a station does not spend a model turn. Acceptance: an upload is playable on the next turn without a restart (the library is an `Index` with atomic reload, not a startup snapshot), guests get 403 on every music endpoint, members list and star but cannot upload or delete, and a deleted file 404s immediately.

**Stations by category and an artist/album library (requested 2026-12-09, in progress).** Design: `docs/design/music-library.md`. RÁDIO PT is a curated allowlist (Antena 3, M80, Rádio Radar, Antena 1, Renascença, Mega Hits; Comercial and RFM excluded) resolved from the keyless `radio-browser.info` catalogue and cached like SomaFM; SOMA FM keeps its own section; BIBLIOTECA is the house library, now `artists/<artist>/<album>/<file>` with upload fields for artist and album and flat files folded into `Sem artista`/`Sem álbum`. The drawer sections collapse (the one with the current sound starts open). `music.play` stops guessing: an artist with several albums returns `needs_choice` and a pt-PT question naming them, and the follow-up call plays the chosen album. Success: the three sections read as three places, a nested library survives a restart, upload never escapes the library root, and "toca Limp Bizkit" asks which album before any audio starts — without breaking SomaFM, favourites, gain or the live voice path.

**Avatar variants (2026-12-09).** A second likeness for the easter egg the operator asked for: while a Prodigy track from the library plays, Flo appears with the curly hair gone, a shaved dome, two long bright green side mohawks, heavy blotched black eyeshadow, and KEITH on the nametag. It is the one colour in an otherwise monochrome avatar, and the only place the nametag does not say FLO. `src/audio/musicProdigy.ts` gates it on `kind === "track"` plus the artist or title tag, so a radio stream that happens to play them keeps the normal face; `selectProdigyFrame` maps every automatic pose onto the three drawn mouths (smirk, mid-word, shout) so her likeness never flickers back mid-sentence. The art comes from `scripts/prodigy_frames.py`: the model renders the base from `flo_body.png` as reference, each mouth pose is diffed against that base and only the changed face region is composited over it — chained re-renders drift by a few pixels, which at 7 fps reads as the whole body jittering — and the levels pass whitens paper and crushes ink without clipping a saturated channel, which is what keeps the mohawks green. Commits `13d7407` and `b4b8675`.

**Navidrome (dependency, 2026-12-09).** The operator intends to install Navidrome before the library work continues, so nothing is built against it yet: Flo still owns `FLO_MUSIC_DIR`, the `artists/<artist>/<album>/<file>` layout and its own index. Whether Flo keeps scanning that folder or learns to speak a Subsonic-style API is an open decision, and it is the next thing to settle when the server exists.

**Drawers (2026-12-09).** The strip keeps playing and stays the always-visible control; it now wraps the title to two lines with the artist beneath, and `[ música ]` opens a drawer with room to read the whole title, the stations (favourites first, `[ ouvir ]` and a star each), the library with owner-only upload and inline delete, and the favourites — all through the same player, so there is one audio element and one gain. `[ som ]` opens a device drawer that lists `audiooutput` devices and applies the choice with `setSinkId` where the browser supports it (`src/audio/outputDevice.ts`, stored per device, re-applied on every new audio context); unsupported browsers get an honest caption instead of a dead control. Guests get the sound drawer (a device preference) but not music.

### Phase 13 — OpenCode Go text provider and model settings (DONE)
Goal: run Flo's text chat and tool loop on the operator's OpenCode Go subscription while voice, TTS, grounded search, maps and images stay on Gemini, and give the owner a settings drawer that picks the model, holds the key, and shows allowance and spend. Status: implemented against the probed provider contract — `docs/design/opencode-go-provider.md` (probed 2026-12-08). Success: the chat turn goes through a provider-neutral loop (`internal/llm`) with Gemini and OpenCode adapters, the key is stored AES-GCM-encrypted in `app_settings` and never echoed or logged, a model removed from Go degrades to the configured fallback instead of failing the turn and is reported in the panel, the settings drawer is owner-only behind a PIN elevation window, the usage view shows 5-hour/weekly/monthly allowance plus CSV spend, and `go test ./...`, `go vet ./...`, `gofmt -l`, `bun run lint` and `bun run build` stay green.
Evidence (`b8d110a`): provider-neutral `internal/llm` loop with Gemini and OpenCode adapters; `internal/opencode` client probed live against the Go plan (30 chat models in the catalog, two-leg tool turn returning a spoken summary, `usage.opencode.list_cost`/`allowance` on every completion); allowance math from measured `list_cost × A / monthly_usage` (A = 60) rather than comparing list prices to the plan price; `internal/provider` catalog cache, per-role selection, provider switch and `provider.fallback` state, with the automatic fallback skipping free models so the household is never silently downgraded; key AES-GCM-encrypted in `app_settings` (a stored key wins over `FLO_OPENCODE_API_KEY`, neither is echoed or logged); owner-only `/api/settings/{elevate,provider,provider/key,usage}` behind `sessions.admin_elevated_at` + `FLO_ADMIN_ELEVATION_TTL`; drawer `[ definições ]` with `modelo` and `utilização` tabs, three allowance gauges and the 30-day CSV table; `-probe-models` covers both backends and printed a live OpenCode turn ("ok", allowance recorded). End-to-end proof in `internal/httpapi/chat_opencode_test.go`: a fake Go provider drives a real `todo.add` tool turn, the todo lands in SQLite, both legs carry the same `x-opencode-session`, and both allowance rows are stored.

### Phase 14 — Voice tool bridge and Live grounding (DONE)
Goal: the voice session stops being conversation-only — spoken turns can search the web and drive Flo's own tools without giving up the low-latency audio path the household already likes. Success: the Live handshake carries server-side `google_search` grounding and the actor's live-safe tool declarations; the model's `toolCall` is executed by the same registry the typed path uses and answered with `toolResponse` under the same call id; no tool that can require confirmation is ever advertised on `/live` (a voice socket has no approval surface, so destructive writes stay typed-only); a tool failure is spoken honestly and never closes the session; `FLO_LIVE_GROUNDING`/`FLO_LIVE_TOOLS=false` each remove their part; `go test ./...`, `go vet ./...`, `gofmt -l`, `bun run lint` and `bun run build` stay green.
Evidence (`5b83364`, voice tools in the same commit range): `LiveConnectConfig.Grounding`/`Tools` with `liveSessionConfig` declaring `{GoogleSearch}` plus `{FunctionDeclarations}`, a one-shot ungrounded retry when the model refuses the tool, `gemini.ProbeLiveGrounding` behind `-probe-live-search`, `LiveEventToolCall` normalization with id/name/args preserved, `Session.SendToolResponse`, `Registry.LiveDeclarations` filtering destructive and `NeedsConfirmation` specs, `liveBridge.runToolCalls` reusing `Registry.Invoke` with role scoping and telemetry (`kind=tool`, `tool=<name>`), and `LiveToolDirective` appended to the persona only when declarations exist. Tests: `TestLiveDeclarationsExcludeGatedTools`, `TestLiveEventsFromToolCall`, `TestLiveInstructionMentionsToolsOnlyWhenPresent`, `TestLiveSessionConfigCarriesToolDeclarations`, `TestLiveToolCallIsExecutedAndAnswered`, `TestLiveToolCallsStayOffWhenDisabled`. Open by design: voice approval for destructive tools exists only as a reserved `confirmation` frame, not as a flow. Cost guard: Live bills per second of streamed audio, silence included, so `LIVE_IDLE_TIMEOUT_MS = 10_000` closes the session after ten seconds with no speech, model audio or transcript (`LIVE_SPEECH_RMS = 0.03` on mic RMS), pauses while a confirmation is pending, and leaves a `pt.live.idleClosed` notice plus the idle "toca no microfone para falar" caption.

### Phase 15 — Household polish pass (DONE)
Requested by the operator after a hands-on session on 2026-12-09. Seven items, in the operator's order; each is a real defect or a decided preference, not a "while I'm here" idea.

1. **Music player with a real volume state.** ✅ Done — `src/components/MusicPlayer.tsx` is a minimal strip with a 0–100 slider while something plays; the server stores one percent per member (`user_music_gain`), `music.play` publishes `currentGain` beside `defaultGain`, and `music.set_gain` takes `delta` (voice maps "aumenta o volume"/"baixa o volume" to ±0.10 and "um bocado"/"um bocadinho" to ±0.05) or an absolute `gain`, clamping to 0–100 and persisting it. `POST /api/music/gain` is the slider write path; the browser adopts the confirmed level, so a voice change moves the slider without a reload. Guests stay stateless on the default.
2. **Reply text arrives only after speech.** ✅ Done — `POST /api/chat` now offers an NDJSON body (`Accept: application/x-ndjson`) that writes the `reply` frame before TTS runs; `src/api/client.ts` reads it and `src/App.tsx` renders the text while speech is still synthesizing. The JSON body stays for clients that do not ask to stream. Found while testing: `apiResponseHeaders` buffered every API response, which would have silently defeated streaming in production too; streamed chat is now exempt.
3. **Markdown and JSON shown as raw text.** ✅ Done — `src/ui/markdown.tsx` renders a small subset (bold, italics, inline/fenced code, headings, lists) from React elements only (no `dangerouslySetInnerHTML`), covered by `src/ui/markdown.test.tsx` under the new `bun run test` (vitest). Tool results already render as readable fields through `ToolDetail`; nothing regressed there.
4. **Blink frame reads as a jolt.** ✅ Done — the idle blink now holds two 145 ms ticks (290 ms) instead of one, and the 0.5° stop-motion tilt is applied only while Flo is actually listening; the closed-eye frame reused for the idle blink no longer rotates the whole drawing. Both pinned by `src/components/avatarFrames.test.ts`.
5. **One menu, entries that follow the session.** ✅ Done — one `[ ações ]` menu (`src/components/TopControlsMenu.tsx`) lists exactly the actions the session allows (guest: sound + lock; member: sound, music, usage + lock; owner: all of those plus settings), keeps the open drawer marked, and closes on Escape/outside click with focus returned. The gating is a pure function (`src/ui/topControls.ts`) with tests.
6. **Usage panel refresh button placement.** ✅ Done — the single success-state refresh button now sits in the daily-spend header row above the table; the failure-state refresh is unchanged.
7. **Music must survive the lock.** ✅ Done — `handleLock` and the session-expiry path no longer stop the player or reset its gain memory, and `LockScreen` renders the same `MusicPlayer` strip with a local-only slider (no session, no POST). The lock still owns identity, chat, microphone and voice teardown; a different member or a guest taking over the screen still stops the previous member's playback.

### Phase 16 — Soulbeet MCP and Navidrome playback (IMPLEMENTED; LIVE ACCEPTANCE PENDING)
Requested by the operator on 2026-12-10 after installing Soulbeet at `https://music.home`. The household library lives in Navidrome behind Soulbeet; Flo should curate it and play it. Design: `docs/design/soulbeet-mcp.md`.

Decisions: one generic MCP client in `internal/mcp` (Streamable HTTP, discovery, dynamic client registration, PKCE, rotating refresh tokens), Soulbeet as the first allowlisted server; owner-only grant first, schema carries `user_id` for later per-member grants; 13 registered tools, reads on voice, confirmed writes typed-only, nothing destructive registered in v1; audio stays behind a signed `/api/music/remote/:id` proxy so no Navidrome credential or Soulbeet token reaches the browser.

Success: the owner connects Soulbeet from Flo with one consent screen; "o que tenho dos Talking Heads?" answers from `soulbeet.search`; "toca Once in a Lifetime" streams through the existing player with a working seek bar; guests get no `soulbeet.*` declaration and `/live` declares only the read tools; a down Soulbeet degrades to a readable error; no token appears in a log, a `ToolResult` or `/api/mcp/status`; `go test ./...`, `go vet ./...`, `gofmt -l`, `bun run lint`, `bun run build` stay green.

Milestones: M1 read-only chain (client, OAuth, encrypted grant, three read tools) ✅ `52e4b67` → M2 full read allowlist plus the three confirmed writes and policy tests ✅ `87ae08c` → M3 Navidrome client, Range-capable proxy, `music.play` source ✅ `617312a` → M4 owner card in the settings drawer ✅ `ccaefcf`.

**Operator todo (scheduled 2026-12-11, deferred to 2026-12-12):** the code gates are
green but the live exit gate has not been run. Steps, in order:

1. Soulbeet → Settings → Config: unset `SECRET_KEY` or set ≥ 32 bytes, and change the
   seeded `admin`/`admin` password. `curl -i https://music.home/mcp` must stop returning
   `503 mcp_unavailable`.
2. Decide the Navidrome account Flo streams as; put it in Flo's `.env` (or the compose
   `.env` consumed by `env_file`): `FLO_SOULBEET_MCP_URL=https://music.home/mcp`,
   `FLO_NAVIDROME_USER`, `FLO_NAVIDROME_PASSWORD` (`FLO_NAVIDROME_URL` already defaults to
   `https://music.home/api/navidrome-proxy/rest`). Restart the Flo container.
3. Owner settings drawer → `[ música ]` → **ligar**; finish consent on music.home; the card
   must read `ligado` after **atualizar** (the consent tab returns to `/?mcp=connected`).
4. Manual acceptance on the Surface: "o que tenho dos Talking Heads?" returns
   `soulbeet.search` songs; "toca Once in a Lifetime" plays through
   `/api/music/remote/:id` with a working seek bar; a guest sees no `soulbeet.*` tool;
   `/live` declares only the reads; stop Soulbeet and confirm a readable error, not a hung
   turn; no token appears in a log, a `ToolResult`, or `/api/mcp/status`.
5. Record the result here and, if it passes, drop "(IMPLEMENTED; LIVE ACCEPTANCE PENDING)"
   from this heading.

### Phase 17 — Service hub (M1 IMPLEMENTED — list is operator-owned)
Requested by the operator on 2026-12-11: Flo as a hub for the self-hosted `*.home` services, with links that open a new browser tab. Narrowed in the same conversation to **links only**, and to the smallest thing that delivers it — no chat tool, no voice surface, no sync service.

Decisions:

- **The list is a file in the repo** (host, caption, optional tags; ~20 rows). Changing it is a commit — the same effort as editing the Caddyfile, with the captions kept next to the names.
- **Discovery is optional and one-way.** When `FLO_HUB_SERVICES_URL` names a flat JSON array of hostnames, Flo caches it beside SQLite, checks it every 6 hours in the background, and the drawer appends hosts the file does not know about (captioned `descoberto no caddy`). The file still supplies every name, caption and tag: a hostname cannot be captioned, and Caddy must never be able to inject a row, so the merge is frontend-only (`mergeServices`) and the endpoints only read from Caddy. `POST /api/hub/refresh` refetches on demand (the drawer's `[ atualizar ]` button, shown only when discovery is configured); the background check runs four times a day. An unreachable exporter leaves the previous list, then the hand-written one, in charge.
- **Bootstrap once, by hand — then let the Caddy box publish.** `docker exec caddy grep -oE '[a-z0-9-]+\.home' /etc/caddy/Caddyfile | sort -u` on the Caddy LXC (Caddy runs in a container there), paste the result into the file, write the captions. No SSH key, no bind mounts and no parser: a daily cron job on the Caddy box writes `/srv/hub/services.json` and the same Caddy serves it with `file_server` (the snippet lives in `.env.example`).
- **No SCP and no Caddyfile parser.** Flo cannot copy the Caddyfile here without an SSH key, and no JSON→Caddyfile direction exists anyway (the adapter is JSON→native), so a file pushed *from* the Caddy box is the only shape that stays one-way and key-free. Confirmed with the operator on 2026-12-11 (Caddy is on 10.10.10.10).
- **The Caddy admin API stays untouched.** `:2019` is unauthenticated *and* writable — `POST /load` replaces the whole ingress config — so reading it would mean publishing a full-reconfig endpoint on the LAN, and it returns the running JSON config rather than the Caddyfile anyway. Revisited on 2026-12-11: the operator preferred a cron-published `services.json`, which keeps `:2019` closed and Flo read-only.
- **No SQLite table in v1.** A static list needs no schema, no import endpoint and no missing-row bookkeeping. Revisit only if it starts changing weekly.
- **Links are `<a target="_blank" rel="noopener noreferrer">`.** An installed PWA hands external `*.home` origins to the system browser, which is the wanted behaviour.
- **Liveness is on-demand and two-state.** Added 2026-12-12 at the operator's request: each row carries a filled dot when the site answered and a hollow one when it did not. `POST /api/hub/health` probes the hosts the drawer is about to draw, because the display list exists only in the browser (captions in `src/hub/services.ts`, discovered hosts added after the fetch), so a server-side list would duplicate it. A probe is a GET of the site root with redirects disabled and a two-second timeout; Caddy answers 502/503/504 itself when the service behind it is gone, so 5xx means down and 2xx/3xx/4xx means the site is there. TLS verification is skipped on purpose — these sites sit behind the house Caddy with an internal CA, so verifying would report every one of them down, and a liveness probe reads no body and sends nothing. The browser's list is untrusted input, so every entry is revalidated as a bare hostname and IP literals are rejected (no SSRF helper), the round is capped at 32 hosts across 8 workers, and guests cannot call it. No background probing and no new config: the check runs when the drawer opens or `[ atualizar ]` is pressed.
- **No guest visibility in v1.** One static list, owner-visible surface only; per-entry visibility waits for SQLite.

UI: a fourth monochrome surface beside chat and history — text rows, hairline rules, mono captions, `/` to filter, Enter opens. No tiles, icons or colour.

Milestones: M1 ✅ the list file (`src/hub/services.ts`, seeded with `flo.home` and `music.home`), `src/components/HubPanel.tsx` in the shared drawer slot, `[ serviços ]` at the top of the `[ ações ]` menu for members and the owner, pure filter/href logic in `src/hub/services.ts` with `src/hub/services.test.ts` and `src/components/hubPanel.test.tsx`, plus `GET /api/hub/services`, `POST /api/hub/refresh`, `POST /api/hub/health` (liveness dots, `src/hub/health.ts`) and `internal/hub` for the optional published list → M2 tags and filter polish, after the operator has filled in the real list.

Success: every `*.home` service is one click away and opens in a new tab; `bun run lint`, `bun run test`, `bun run build`, `go test ./...` stay green; no new table, endpoint, container or credential.

Operator step: paste the hosts from `grep -oE '[a-z0-9-]+\.home' /etc/caddy/Caddyfile | sort -u` into `src/hub/services.ts` with a caption each, and — if the daily cron and the `handle /hub/services.json` snippet from `.env.example` are in place — set `FLO_HUB_SERVICES_URL` and restart Flo. Until then the drawer shows the two known rows.

## 4. Scope-creep defenses

### In scope
- Minimalist monochrome UI and six-frame flipbook avatar; TypeScript frontend stays.
- Go backend in one container / one SQLite volume; modular boundaries in Go packages.
- Multi-user accounts, PIN/phone-bound authorization, guest role, 1h configurable TTL.
- Recognition on wake/address only with full consent UI; server-side models with encrypted templates.
- Voice-first with typed fallback, push-to-talk fallback, local telemetry, 15-day resumable history.
- REST tool adapters with typed results, per-user credentials, and destructive confirmation.
- Docker/CI/deploy drafts shown before commit; existing Caddy owns ingress.

### Out of scope — do NOT build without new operator decision
- Second Caddy inside the Flo LXC, app-owned TLS, or changing the home's `*.home` routing.
- MCP **server** processes (Phase 16 adds a client only), generic plugin buses, or speculative tool adapters without a concrete API.
- Cloud wake-word service or continuous ambient recognition without consent.
- OS/Bluetooth system volume control; PWA can only set its own playback gain.
- Off-box telemetry, colorful UI/theme systems, client-side Gemini keys, or new frontend frameworks.
- Returning the backend to Node/Express after Go parity, or running Node as a production sidecar.
- Service split (recognition/tool/telemetry containers) before telemetry evidence.

### Adding scope
A new phase or feature is added only if the operator explicitly requests it or a discovered requirement blocks a Phase success criterion. "While I'm here" ideas go into Note for later.

### Note for later (deferred ideas)
- ~~MCP adapter behind the existing Go `Tool` contract if a vendor server becomes worth running.~~ Activated as Phase 16 on 2026-12-10; the vendor server is Soulbeet.
- Separate recognition container if telemetry shows CPU/latency/availability impact.
- Face recognition models after the browser wake-word spike and consent UI exist.
- `hub.list` typed tool if chat ever needs to answer "what's on the hub for films?"; Phase 17 deliberately ships links only.
- ~~Caddy-driven sync of the hub list (cron + sftp push, adapted-JSON extraction, SQLite table) if hand-editing the file starts to annoy.~~ **Partly adopted 2026-12-11**: the cron-published `services.json` is read (`FLO_HUB_SERVICES_URL`), but there is still no sftp push, no SQLite table and no `hub.list` tool.
- Additional languages/voices while preserving the warm, concise persona.

## 5. Controlled-evolution path

- Trigger new phase: previous phase success criteria met + operator confirms.
- Trigger re-orientation: drift signal or operator says "that's not what I wanted"; stop and re-read intent.
- Phase transition = scope unchanged; re-orientation = scope changed, so update design docs first.
- Note-for-later reactivation: operator explicitly asks or it blocks a Phase success criterion.

## 6. Drift-check checkpoints

- Before starting each phase: re-read intent + this roadmap + `docs/design/architecture.md`.
- Every ~10 tool actions: run the drift signals (can I state intent? am I realizing intent? would operator recognize this? asked operator recently? optimizing outside gap? output growing while intent stalls?).
- After each phase: verify success criteria and update Current state.
- If a subagent's output doesn't match intent: reject and re-dispatch with clearer instructions.

## 7. Failure modes to watch

- Don't turn the monochrome avatar into a dashboard or add theme systems.
- Don't add a second Caddy or move TLS into Node; existing Caddy owns ingress.
- Don't keep Express/Node in production after Go parity; the target is one Go binary plus `web/`.
- Don't claim PIN/presence authorizes private data; it does not.
- Don't let a guest or another account reach private history, credentials, or tool scopes.
- Don't create MCP server processes or invent Google/TickTick/Infomaniak endpoints.
- Don't add a client-side API key or config UI; secrets stay server-side/encrypted.
- Don't hand-edit generated OpenWiki pages; regenerate via the documented process.
- Don't commit or push Docker/CI/deploy artifacts before the operator has seen them.
