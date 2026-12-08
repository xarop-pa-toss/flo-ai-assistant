# Flo — Implementation Architecture

Status: Aligned implementation architecture (`R-01…R-25`, `D-001…D-029`). Canonical source of truth for wire frames, Go contracts, and code placement: `docs/design/DESIGN.md` (§4, §5, §7).
Runtime decision: TypeScript/React/Vite frontend; Go backend (Gin + gorilla/websocket + mattn/go-sqlite3 + official Gemini Go SDK with raw gaps).
The monochrome UI is unchanged.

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

Dev workflow (confirmed, D-029): Vite HMR serves `src/App.tsx` and proxies `/api` and `/live` (WebSocket) to `go run ./cmd/flo` (`:3000`); production Go serves `dist/` with SPA fallback.

## Go package layout

Aligned with `docs/design/DESIGN.md` §4.1:

```
cmd/flo/main.go                     # config load, route assembly, graceful shutdown
internal/config/config.go           # env parsing, defaults, fail-fast validation
internal/httpapi/routes.go          # Gin engine and route wiring
internal/httpapi/chat.go            # POST /api/chat parity with current Express behavior
internal/httpapi/live.go            # /live WS upgrade, auth handshake, Gemini bridge
internal/httpapi/auth_middleware.go # session validation and actor resolution
internal/httpapi/static.go          # dist/ static serving with SPA fallback
internal/gemini/                    # official SDK + raw REST/WS gap adapters
internal/store/                     # SQLite schema, migrations, transactions, retention
internal/auth/                      # argon2id PINs, sessions, device binding, TTL, guest
internal/recognition/               # wake/address hint contracts + encrypted template storage
internal/conversation/              # 15-day history window and resume rules
internal/tools/registry.go          # Tool[I any] registry, per-user credential resolver
internal/tools/confirmation.go      # destructive-write confirmation gate
internal/tools/adapters/{search,maps,music,todo,calendar,images}/
internal/telemetry/                 # local usage events, in-app view, retention sweep
internal/testutil/                  # fixtures, fakes, test servers
dist/                               # Vite build output (gitignored)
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

## Contracts (canonical source: `docs/design/DESIGN.md` §5)

1. **WS handshake.** Current `/live` has no auth. First client frame must be `auth`; auth failure closes with a typed `error` and opens no Gemini session:
   - `ClientFrame`:
     - `{ "type": "auth", "sessionId": string, "deviceId": string, "mode": "dialogue" | "open" }`
     - `{ "type": "audio", "data": string }` (base64 PCM16, 16 kHz)
     - `{ "type": "text", "text": string }`
     - `{ "type": "end" }`
   - `ServerFrame`: `connected`, `audio` (`data`, base64 PCM16 24 kHz), `input_transcript`, `output_transcript`, `interrupted`, `confirmation`, `error`, `turn_complete`.
2. **AuthSession.**
   ```go
   type AuthSession struct {
       ID           string    `json:"id"`
       UserID       string    `json:"userId"`
       Role         string    `json:"role"` // owner | wife | guest
       DeviceID     string    `json:"deviceId"`
       Mode         string    `json:"mode"` // dialogue | open
       ExpiresAt    time.Time `json:"expiresAt"`
       AuthorizedAt time.Time `json:"authorizedAt"`
   }

   func (s AuthSession) Allows(private bool) bool {
       return s.Role != "guest" && (!private || time.Now().Before(s.ExpiresAt))
   }
   ```
   Default TTL `1h`, configurable via `FLO_AUTH_TTL`. Recognition never sets `AuthorizedAt`; only PIN or phone-bound approval does. A different recognized person invalidates the prior session; same-person pause/resume inside TTL reuses it. Open mode still requires per-participant authorization for sensitive actions.
3. **RecognitionResult (hint only).**
   ```go
   type RecognitionResult struct {
       CandidateUserID string    `json:"candidateUserId,omitempty"`
       Confidence      float64   `json:"confidence"`
       Modality        string    `json:"modality"` // voice | face | ptt | unknown
       CapturedAt      time.Time `json:"capturedAt"`
       Consented       bool      `json:"consented"`
   }
   ```
   Hint only; never an authorization grant. Low confidence or no consent falls back to `guest`.
4. **Tool call/result.**
   ```go
   type ToolError struct {
       Code    string `json:"code"`
       Message string `json:"message"`
   }

   type ToolResult struct {
       RequestID    string          `json:"requestId"`
       Tool         string          `json:"tool"`
       Spoken       string          `json:"spoken"`        // 1–3 sentences
       Detail       json.RawMessage `json:"detail"`        // readable UI payload
       Error        *ToolError      `json:"error,omitempty"`
       Confirmation *Confirmation   `json:"confirmation,omitempty"`
   }

   type Tool[I any] interface {
       Name() string
       Run(ctx context.Context, in I, actor AuthSession) (ToolResult, error)
   }
   ```
   Destructive writes return `Confirmation` first and execute only after explicit confirmation. Per-user credentials are resolved server-side by `actor.UserID` and never enter `ToolResult`, logs, or telemetry.
   **Two invocation paths, one registry.** Typed chat sends `Registry.ToolSpecs(actor)` to the provider and runs the loop in `internal/llm`; the Live path sends `Registry.LiveDeclarations(actor)` in the Gemini handshake, receives `toolCall` on the socket, invokes the same `Registry.Invoke`, and answers with `SendToolResponse` carrying the call id. `LiveDeclarations` drops destructive specs and specs with `NeedsConfirmation`, because the voice socket has no approval surface; guests are filtered by the same `allowsSpec`. `FLO_LIVE_TOOLS=false` disables the bridge.
5. **Guest boundary.** Guest role maps to `FLO_GUEST_MODEL` (configurable lower-cost model) and an allowlisted tool set; no private history, no per-user credentials, no cross-account reads.

## State machines

- Authorization: `Unknown → Guest | HintReady → Authorized → Unknown | Guest`. Phone-bound mobile sessions and tablet PIN approvals both gate `AuthorizedAt`; tablet PIN has a 1h configurable same-person resume window and invalidates on a different recognized person.
- Conversation: `active → paused → resumed | deleted`. Rolling 15-day permanent deletion sweep; all conversations inside the window are resumable.
- Mode: `dialogue ↔ open` via voice/text, audibly confirmed. Dialogue locks to one identity; Open attributes turns best-effort and authorizes each participant's sensitive actions separately.

## SQLite sketch (aligned with `docs/design/DESIGN.md` §7)

`users(id, display_name, role, pin_hash)`, `sessions(id, user_id, device_id, expires_at, mode)`, `conversations(id, user_id, started_at, last_at)`, `messages(id, conversation_id, role, content, created_at)`, `biometric_templates(id, user_id, kind, encrypted_blob)`, `credentials(id, user_id, provider, encrypted_blob)`, `tool_audit(id, user_id, tool, request_id, status)`, `usage_events(id, user_id, model, input_tokens, output_tokens, latency_ms)`, `retention_runs`. Per D-028, `biometric_templates` and `credentials` are encrypted with AES-GCM using `FLO_DATA_KEY` (32-byte base64) held only by the Go process, and PINs are hashed with `argon2id` using per-user salts. Google/API keys stay in env/secrets, never in the repo.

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
- Confirmed: Vite HMR proxy to `go run ./cmd/flo` (`:3000`) for local dev, Go serving `dist/` in production (D-029).
- Committed baseline: `go.mod` and initial Docker/CI/deploy files were committed in `4b108b6`; any further Docker/CI/deploy edits still require operator review before commit.
- Pending: exact raw Gemini Live/TTS gap list (Phase 4 spike).
