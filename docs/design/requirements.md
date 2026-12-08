# Flo — Requirements Workpaper (DRAFT)

Status: Phase 1 requirements baseline reached (R-01…R-27, D-001…D-029); runtime decisions updated for Go backend.
Source: operator answers in this design session, 2026-12-02.

## Mission

A private, self-hosted, multi-user voice/chat home appliance that can safely act on each household member's own tools, with a clean enough deployment story to serve as a training example.

## Functional requirements

| ID | Requirement | Acceptance criteria (draft) |
|----|-------------|-----------------------------|
| R-01 | Flo runs continuously in Docker on a Proxmox LXC. | `docker compose up` yields a healthy app; the app is one Go container; no public port required. |
| R-02 | Home-only access via LAN and existing WireGuard. | No internet-exposed Flo endpoint; remote access works only through the existing VPN. |
| R-03 | Accounts, PINs, sessions live in Flo-local SQLite. | Distinct identities for owner, wife, others; requests carry a verified identity; PINs are hashed. |
| R-04 | Voice/face recognition may identify who woke or addressed Flo. | Recognition captured on wake/address only; server-side processing acceptable; templates encrypted in Flo SQLite with explicit enroll/delete per person. |
| R-05 | Private data requires recognition + second factor (PIN or phone presence). | Wrong/spoofed recognition cannot read another person's calendar/todos; authorization explicit. |
| R-06 | Two voice-toggleable tablet modes: Dialogue and Open. | Dialogue locks to recognized user until conversation ends/pauses. Open allows owner + wife together with best-effort speaker attribution. Private data in both modes requires recognition + authorization. |
| R-07 | Speech recognition is primary; typed text always available. | Voice failures degrade to text with visible/audible failure indication. |
| R-08 | Natural-sounding speech is desirable but cost-gated. | TTS can be disabled without removing task functionality. |
| R-09 | Measure cost/latency before choosing an always-on voice budget. | Per-turn audio minutes, token usage, tool calls, latency, and outcome are instrumented in local SQLite and shown in-app; reviewed after one week. |
| R-10 | PWA targets the Surface Pro 4 (Windows 10) and both Android phones. | Mic/camera permissions work on both; UI readable at a distance; volume control is app-level gain only. |
| R-11 | Tools: web search, image display, music start/stop + gain, maps, todo/calendar CRUD via REST adapters. | Typed input/output/error contracts; per-user scoped credentials; Flo is the API client. |
| R-12 | Destructive writes require confirmation. | Delete/complete/irreversible actions ask first; reads and harmless writes proceed. |
| R-13 | Every tool call returns one typed result with spoken summary and readable detail. | Success and failure both visible and audible; errors include code, retryable flag, requestId. |
| R-14 | Strict per-account isolation. | Owner asking for wife's calendar gets an authorization failure, not data. |
| R-15 | Rolling 15-day conversation retention; all conversations in window resumable. | Daily sweep permanently deletes older conversations. |
| R-16 | GitHub Actions and Docker/CI/deploy files authorized. | Artifacts shown before commit. Supersedes earlier operator-owned-deploy rule in AGENTS.md / PROJECT-ROADMAP.md. |
| R-17 | Google ecosystem for search/maps; key limits decided after telemetry. | Keys stored as secrets, never committed; quotas/alerts added after one week of usage data. |
| R-18 | Recognition capture on wake/address only; explicit enroll/delete. | No continuous ambient capture by default. |
| R-19 | Wake word runs locally in the browser; feasibility is a spike. | Spike proves Android Chrome and Surface Edge before design depends on it. |
| R-20 | Mobile sessions are phone-bound; shared tablet always requires PIN. | Phone-bound identity cannot be replayed from another device. |
| R-21 | PIN authorization lasts 1 hour by default, configurable in settings; same-person pause/resume within the window reuses it, different recognized person requires fresh authorization. | Changing the recognized user invalidates the prior authorization; altering the TTL setting takes effect on next authorization. |
| R-22 | Guest account for unrecognized people: converse with Flo, limited tools, lower-cost LLM selectable in settings. | Guests get no private history, no per-user credentials, and cannot access other accounts' data. |
| R-23 | Full recognition consent UI: explicit enroll per person, visible capture indicator, per-person template delete, guest fallback. | No recognition capture without an enrolled, indicated session; deletion removes stored template and history reference. |
| R-24 | Frontend remains TypeScript/React/Vite; backend is implemented in Go. | Production image contains the Go binary and built static assets, with no Node runtime serving requests. |
| R-25 | Endpoint-by-endpoint migration from the existing Express prototype. | `/api/chat` and `/live` are moved to Go and proven before `server.ts` is deleted; UI behavior stays compatible. |
| R-26 | Flo speaks the language of the last user turn, European Portuguese by default, never Brazilian Portuguese when speaking Portuguese; UI captions are European Portuguese. | A Portuguese turn gets pt-PT text and speech; an English turn is mirrored; a reply never mixes languages; `FLO_TTS_LANGUAGE` matches the spoken language and the localized fallback line plays per turn. |
| R-27 | Voice turns can use Flo tools without leaving the Live audio session. | The voice model receives the actor's live-safe tool declarations (`music.*`, reads, `maps.search`); a `toolCall` is executed by the same registry the typed path uses and answered with `toolResponse` carrying the same call id; destructive tools and tools whose destructiveness depends on their input are never advertised on the voice socket (no approval surface), guests get only guest-allowed tools; `FLO_LIVE_TOOLS=false` removes every declaration; a tool error is spoken honestly and never closes the session. |

## Constraints and non-functional notes

- Low-cost home hardware; continuous operation; no public exposure.
- Starting point: Express + Vite + React + Gemini. Target: React/TS frontend + Go backend, one container, existing Caddy ingress.
- REST-first, MCP deferred: no MCP server processes to run. Typed Tool contract preserves optionality.
- Browser limits: PWA can request mic/camera and control its own playback gain, not OS/Bluetooth volume.
- Google Search/Maps are keyed services; quotas/restrictions added after telemetry.
- Go build requires CGO for `mattn/go-sqlite3`; CI and Docker build stages must provide a C toolchain.

## Decisions recorded

- D-001: Flo-local SQLite accounts/PINs/sessions. Self-contained teaching story.
- D-002: Recognition + second factor for private data. Hint, not credential.
- D-003: Dialogue locks to one speaker; Open allows owner + wife with attribution.
- D-004: Destructive writes require confirmation.
- D-005: Cost ceiling deferred; instrument first.
- D-006: App-level gain only; OS/Bluetooth volume out of scope.
- D-007: Telemetry in local SQLite + in-app view; no off-box metrics.
- D-008: REST-first, MCP deferred. No MCP server processes.
- D-009: Rolling 15-day conversation retention; all in window resumable.
- D-010: PWA targets both Surface Pro 4 and Android.
- D-011: Server-side face/voice processing; encrypted templates; explicit enroll/delete.
- D-012: Google ecosystem for search/maps; limits after telemetry.
- D-013: Recognition capture on wake/address only.
- D-014: Phone-bound mobile sessions; tablet always PIN.
- D-015: Local browser wake word; spike required before commitment.
- D-016: PIN authorization lasts 1 hour by default and is configurable; different recognized person requires fresh authorization.
- D-017: Guest account uses a configurable lower-cost model and limited tools.
- D-018: Reuse existing Caddy for `*.home` ingress; no second Caddy in the Flo LXC initially.
- D-019: Push-to-talk is the fallback if the local browser wake-word spike fails.
- D-020: In Open mode, each participant authorizes their own sensitive actions; neither can access the other's private data or credentials.
- D-021: Full recognition consent UI (enroll, indicator, per-person delete, guest fallback) is required.
- D-022: Modular monolith approved; split only from telemetry evidence.
- D-023: TypeScript/React/Vite frontend stays; Go replaces Express/Node as the backend runtime.
- D-024: Go HTTP stack is `net/http` via Gin plus `gorilla/websocket` for `/live`.
- D-025: SQLite driver is CGO-backed `mattn/go-sqlite3`; build images must include gcc.
- D-026: Gemini access uses the official Go SDK where supported, plus thin raw REST/WS code for Live/TTS gaps.
- D-027: Migration is endpoint-by-endpoint: move `/api/chat` and `/live` to Go, keep the React client unchanged, delete `server.ts` after parity.
- D-028: Per-user biometric templates and tool credentials are encrypted with AES-GCM using `FLO_DATA_KEY` (32-byte base64) held only by the Go process.
- D-029: Local development uses Vite HMR proxying `/api` and `/live` (WebSocket) to `go run ./cmd/flo` (`:3000`), while production serves built `dist/` from Go with SPA fallback.

## Open questions

1. Which Gemini Live/TTS calls still need raw REST/WS because the Go SDK does not cover them?
2. What exactly counts as parity for `/api/chat` and `/live` before `server.ts` is deleted?
3. ~~Local dev: Vite HMR on one port proxying to the Go server, or Go serving a freshly built `dist/` directory?~~ Resolved by D-029: Vite HMR proxies `/api` and `/live` to `go run ./cmd/flo` (`:3000`); production Go serves `dist/` with SPA fallback.
