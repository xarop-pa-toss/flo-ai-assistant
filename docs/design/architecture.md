# Flo — Proposed Architecture (DRAFT, not committed)

Status: Phase 2/3 design proposal. Requirements baseline: `docs/design/requirements.md` (R-01…R-25, D-001…D-027).
Runtime decision: TypeScript/React/Vite frontend; Go backend (Gin + gorilla/websocket + mattn/go-sqlite3 + official Gemini Go SDK with raw gaps).
This is a discussion artifact. The monochrome UI is unchanged.

## Pattern choice

**Modular monolith in one app container.** A single Go binary serves the built PWA, REST endpoints, and the `/live` WebSocket; one SQLite file is the source of truth for identity, sessions, conversations, telemetry, and encrypted templates. The existing Caddy container on the other LXC keeps owning `*.home` TLS/ingress; it routes `flo.home` to the Flo LXC. Flo gets **no second Caddy initially**.

Why: one household, low-cost continuous operation, no independent scaling need, shared data locality for auth/history/telemetry, smallest teaching surface. Tradeoff: `mattn/go-sqlite3` uses CGO, so build and runtime images need a compatible glibc toolchain; CPU-heavy recognition can still starve audio, so the Recognition interface is defined now and can become a separate service after telemetry evidence.

## Runtime and build shape

```
Build stage A (oven/bun): bun install --frozen-lockfile && bun run build  -> dist/
Build stage B (golang + gcc): CGO_ENABLED=1 go build -o /out/flo ./cmd/flo
Final image (debian:bookworm-slim + ca-certificates): /app/flo + /app/dist + /data volume
```

Node/Bun exists only in the frontend build stage. No Node process runs in production. CI checks both sides (`bun run lint`, `bun run build`, `go test ./...`, `go build`, `docker build`) before any image is committed to a registry.

Dev workflow (proposed, pending operator confirmation): Vite HMR serves `src/App.tsx` and proxies `/api` and `/live` to `go run ./cmd/flo`; production Go serves `dist/` with SPA fallback.

## Go package layout

```
cmd/flo/main.go                 # config load, router assembly, graceful shutdown, -healthcheck
internal/config/config.go       # env parsing and defaults
internal/httpapi/server.go      # Gin engine, middleware, static/web fallback
internal/httpapi/chat.go        # POST /api/chat parity with current Express behavior
internal/httpapi/live.go        # /live WS upgrade, auth handshake, Gemini bridge
internal/auth/session.go        # AuthSession, PIN/phone levels, TTL, invalidation
internal/store/sqlite.go        # SQLite schema and repositories
internal/recognition/recognition.go # wake/address hint interface only
internal/gemini/client.go       # official SDK + raw REST/WS gap adapters
internal/tools/tool.go          # Tool<In,Out> and ToolResult contracts
internal/tools/registry.go      # per-user credential resolver, confirmation gate
internal/tools/{search,maps,music,todo,calendar,images}.go
internal/telemetry/events.go    # local event recording and in-app report
internal/conversation/history.go # 15-day retention and resume
dist/                           # Vite build output (gitignored)
```

## Module boundaries

| Module | Owns | Does not own |
|--------|------|--------------|
| Identity & Authorization | users, PIN hashes, sessions, device binding, 1h configurable TTL, mode | conversation content |
| Conversation | per-user history, pause/resume, 15-day sweep | credentials |
| Recognition | wake/address capture, voice/face match, encrypted templates, guest fallback | authorization decisions |
| Audio & Gemini gateway | `/live` WS, push-to-talk, STT/TTS, typed `/api/chat` fallback | tool execution |
| Tool runtime | registry, typed results, per-user credentials, confirmation gate | identity storage |
| Telemetry | local SQLite events, in-app view | off-box export |
| Settings | auth TTL, guest model id, wake mode, TTS toggle, key refs | secret values |

## Contracts that must be explicit before code

1. **WS handshake.** Current `/live` has no auth. First client message must be
   `{ "type": "auth", "sessionId": string, "conversationId": string, "mode": "dialogue" | "open" }`; server closes on invalid/missing auth. Audio/text frames after that carry the same session id.
2. **AuthSession.** `{ sessionId, subjectId, role, deviceBinding, issuedAt, expiresAt, authLevel: "pin" | "phone", mode }`. Default TTL `3600000` ms, configurable. A different recognized person invalidates the prior session; same-person pause/resume inside TTL reuses it. Open mode still requires per-sensitive-action authorization.
3. **Recognition result.** `{ subjectId: string | "guest", confidence, method: "voice" | "face" | "both", capturedAt, consentRecordId }`. This is a hint only; never an authorization grant.
4. **Tool call/result.** Go interfaces:
   ```go
   type Tool[I any, O any] interface {
       ID() string
       RequiredScopes() []string
       RequiresConfirmation(in I) bool
       Invoke(ctx ToolContext, in I) (O, error)
   }
   ```
   `ToolContext` carries `subjectId`, `authorizationId`, `conversationId`, `requestId`, and a per-user credential resolver. Every result is
   `{ requestId, tool, action, status: "success" | "needs_confirmation" | "denied" | "error", spokenSummary, detail, error?: { code, message, retryable } }`.
5. **Guest boundary.** Guest role maps to a configurable lower-cost model and an allowlisted tool set; no private history, no per-user credentials, no cross-account reads.

## State machines

- Authorization: `unauthenticated → recognized → authorized → active → expired | invalidated`. Phone-bound mobile session and tablet PIN are different `authLevel`s; tablet PIN is per conversation with 1h same-person resume window.
- Conversation: `active → paused → resumed | deleted`. Rolling 15-day permanent deletion sweep; all conversations inside the window are resumable.
- Mode: `Dialogue ↔ Open` via voice/text, audibly confirmed. Dialogue locks to one identity; Open attributes turns best-effort and authorizes each participant's sensitive actions separately.

## SQLite sketch

`users(id, name, role, pinHash, createdAt)`, `sessions(id, userId, kind, deviceBinding, issuedAt, expiresAt)`, `conversations(id, userId, mode, status, startedAt, lastActiveAt)`, `messages(id, conversationId, role, content, createdAt)`, `biometric_templates(userId, kind, encryptedBlob, enrolledAt)`, `tool_credentials(userId, provider, encryptedToken, scopes)`, `telemetry(id, ts, event, latencyMs, audioMinutes, tokens, toolCalls, outcome)`, `settings(key, value)`. Google/API keys stay in env/secrets, never in the repo; per-user OAuth tokens are encrypted at rest.

## Failure-mode scan and mitigations

- Unverified capability (local browser wake word on Android Chrome / Surface Edge): run a spike first; if either fails, per-device push-to-talk. No cloud wake-word assumption.
- Identity crossing a boundary: session/auth on every WS message and REST request; per-user credential resolution inside the Tool context; no global tool bus.
- Shared mutable state: SQLite is the source of truth; avoid an in-memory session map as authority.
- Unproven external APIs: Google/TickTick/Infomaniak adapter shapes must be proved before implementation; do not invent endpoints.
- Speculative generality: no MCP server processes now; decoder is one Tool adapter later if needed.
- Premature SLOs: no latency/cost targets until a week of telemetry exists.
- Missing test seams: contract tests for auth, ToolResult, retention, and WS handshake are required before feature work.
- Migration risk: keep `/api/chat` and `/live` wire-compatible with `src/App.tsx`; delete `server.ts` only after both are proven in Go.

## Validation status

- Confirmed: modular monolith + one app container; no second Caddy; existing Caddy handles `flo.home` ingress.
- Confirmed: full recognition consent UI (enroll, visible indicator, per-person delete, guest fallback).
- Confirmed: Go backend with Gin, gorilla/websocket, mattn/go-sqlite3, official Gemini SDK + raw gaps, endpoint-by-endpoint migration.
- Pending: exact raw Gemini/WS gap list; dev proxy workflow confirmation; Docker/CI/deploy artifact review before commit.
