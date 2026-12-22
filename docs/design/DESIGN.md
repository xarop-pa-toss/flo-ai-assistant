# Flo AI Assistant — Design Document

| Field | Value |
|-------|-------|
| Status | Proposed implementation baseline |
| Last updated | 2026-12-02 |
| Source of truth | This document for behavior and code placement; `requirements.md` for R-/D- IDs; `PROJECT-ROADMAP.md` for phase order |
| Implementer audience | A human developer or an LLM picking up one phase at a time |
| Commit state | Baseline design docs, draft `go.mod`, and initial Docker/CI/deploy files committed in `4b108b6`; further Docker/CI/deploy edits must still be shown to the operator before commit |

## How to use this document

1. Read `AGENTS.md` for hard rules, then `PROJECT-ROADMAP.md` for the active phase.
2. Read this document end-to-end once.
3. When executing a phase, read **only that phase card** in §10 plus the contracts/data sections it references.
4. Touch only the files listed under **Files to touch** for that phase. If another file seems necessary, stop and record a decision in `requirements.md` before editing.
5. Run the phase's **Exit verification**. Never claim completion from file creation alone.

---

## 1. Intent

> Build a private, self-hosted, multi-user voice/chat home appliance where the monochrome illustrated Flo avatar in a TypeScript PWA listens, speaks, and safely acts on each household member's own tools through a Go backend, deployed as a small Docker/CI teaching example behind the home's existing Caddy.

Flo serves two intents simultaneously:

- **Household appliance:** recognize who wakes or addresses her, hold separate conversations and tools per person, speak and listen, keep 15 days of resumable history, and fail visibly/audibly when something goes wrong.
- **Training reference:** one Go binary in one Docker container on a Proxmox LXC, with GitHub Actions checks and ingress through the home's existing Caddy.

### Non-goals

- A colorful dashboard, theme system, or new frontend framework.
- A second Caddy, app-owned TLS, or changing the home's `*.home` routing.
- Cloud wake-word services or continuous ambient listening.
- MCP server processes or a generic plugin bus without a concrete need.
- OS/Bluetooth system volume control; the PWA controls only its own playback gain.
- Off-box telemetry or client-side Gemini keys.

---

## 2. System context

```mermaid
flowchart LR
    subgraph Devices["Living-room devices"]
        Tablet["Surface Pro 4 / Android PWA\nReact + TS avatar UI"]
        Phone["Phone\nauth / PIN approval"]
    end

    subgraph Home["Home network + WireGuard"]
        Caddy["Existing Caddy LXC\nflo.home TLS + reverse_proxy"]
        Flo["Flo LXC\nDocker Compose\nGo binary + SQLite volume"]
    end

    subgraph External["External services"]
        Gemini["Gemini API\nLive / text / TTS"]
        Tools["REST tools\nGoogle Search/Maps\nTickTick / Infomaniak"]
    end

    Tablet -->|HTTPS| Caddy
    Phone -->|WireGuard| Caddy
    Caddy -->|HTTP :3000| Flo
    Flo -->|WS + HTTPS| Gemini
    Flo -->|server-side REST| Tools

    Flo -.->|"local wake-word spike\n(no audio leaves device)"| Tablet
```

**Trust boundary:** the browser is untrusted. Recognition is a hint; authorization happens in the Go backend. Per-user credentials and biometric templates never reach browser code.

---

## 3. Deployment topology

```mermaid
flowchart TB
    Internet["WireGuard client"]
    Caddy["Existing Caddy container\n(other LXC)\nflo.home"]
    LXC["Proxmox LXC\nDocker Engine"]
    Compose["compose.yaml\nservices: flo"]
    App["flo container\n/app/flo + /app/dist"]
    Volume["flo-data volume\n/data/flo.sqlite"]

    Internet --> Caddy
    Caddy -->|reverse_proxy FLO_LXC_IP:3000| LXC
    LXC --> Compose
    Compose --> App
    App --> Volume
```

Operator-managed Caddy config ( illustrative, do **not** create in this repo):

```caddyfile
flo.home {
    reverse_proxy <FLO_LXC_IP>:3000
}
```

`compose.yaml` binds `${FLO_BIND_IP}:3000:3000` so the separate Caddy LXC can reach the app. Remote access remains WireGuard-only.

### Build pipeline

```
Bun stage        dist/  (Vite assets)
Go stage         flo    (CGO_ENABLED=1, mattn/go-sqlite3)
Runtime stage    debian:bookworm-slim + ca-certificates + /app/flo + /app/dist + /data
```

No Node runtime is present in the final image.

---

## 4. Code structure

### 4.1 Repository layout

```
flo-ai-assistant/
├─ src/                         # TypeScript PWA (existing, stays)
│  ├─ App.tsx                   # current monolith UI; split gradually from Phase 2
│  ├─ types.ts
│  ├─ main.tsx
│  ├─ index.css
│  ├─ components/               # NEW from Phase 2: AvatarStage, ChatDrawer, Controls
│  ├─ hooks/                    # NEW from Phase 3: useLiveSession, useWakeWord
│  ├─ api/                      # NEW from Phase 3: typed /api + WS client
│  ├─ auth/                     # NEW from Phase 5: session UI helpers
│  └─ audio/                    # NEW from Phase 2: pcm.ts, playback.ts
├─ cmd/
│  └─ flo/main.go               # NEW Phase 2: config, routes, graceful shutdown
├─ internal/
│  ├─ config/config.go          # NEW Phase 2: env parsing + validation
│  ├─ httpapi/                  # NEW Phase 2: Gin handlers + middleware
│  │  ├─ routes.go
│  │  ├─ chat.go
│  │  ├─ live.go
│  │  ├─ auth_middleware.go
│  │  └─ static.go
│  ├─ gemini/                   # NEW Phase 3/4: official SDK + raw REST/WS gaps
│  ├─ store/                    # NEW Phase 2/5: SQLite, schema, migrations
│  ├─ auth/                     # NEW Phase 5: PIN, sessions, device binding
│  ├─ recognition/              # NEW Phase 6: hint contracts + template storage
│  ├─ conversation/             # NEW Phase 5: 15-day history window
│  ├─ tools/                    # NEW Phase 7: typed adapters + confirmation gate
│  │  ├─ registry.go
│  │  ├─ confirmation.go
│  │  └─ adapters/{search,maps,music,todo,calendar,images}/
│  ├─ telemetry/                # NEW Phase 8: local events + retention sweep
│  ├─ music/                    # Phase 12/16: track tokens, remote proxy helpers, stations
│  └─ testutil/                 # NEW Phase 2: fixtures, fakes, test servers
├─ dist/                        # Vite output (gitignored)
├─ docs/design/                 # requirements.md, architecture.md, DESIGN.md
├─ server.ts                    # Legacy Express prototype; delete after Phase 4 parity
├─ Dockerfile / compose.yaml / .dockerignore / go.mod / .github/workflows/ci.yml
├─ AGENTS.md / PROJECT-ROADMAP.md / README.md / metadata.json / .env.example
└─ openwiki/                    # Generated evidence index; regenerate, never hand-edit
```

### 4.2 Backend package ownership

| Package | Owns | Must not own |
|---------|------|--------------|
| `cmd/flo` | Process lifecycle, config load, route assembly, graceful shutdown | Business rules |
| `internal/config` | Env parsing, defaults, fail-fast validation | Secrets in logs |
| `internal/httpapi` | HTTP/WS transport, request decode, response encode, auth middleware | Gemini/SDK calls directly |
| `internal/gemini` | Live session, text, TTS, raw gap handling | User authorization |
| `internal/store` | SQLite schema, migrations, transactions, retention primitives | Tool side effects |
| `internal/auth` | PIN hashing, sessions, device binding, guest role | Recognition decisions |
| `internal/recognition` | Hint normalization, template encryption interface | Authorization decisions |
| `internal/conversation` | 15-day window, message ordering, resume rules | Model selection |
| `internal/tools` | Tool registry, per-user credential resolver, confirmation gate | Storing plaintext credentials |
| `internal/telemetry` | Local usage events, cost view, retention sweep | Sending data off-box |
| `internal/music` | Track ids, signed stream tokens, remote proxy helpers, search ranking | Local file library, decoding audio, playback, authorization |

### 4.3 Frontend extraction order

`src/App.tsx` stays working throughout. Extract in this order:

1. `src/audio/pcm.ts` — existing `float32ToBase64Pcm16` / `base64Pcm16ToFloat32`.
2. `src/components/AvatarStage.tsx` — frame timer and viseme selection.
3. `src/api/client.ts` — typed `/api/chat` and `/live` URL construction.
4. `src/hooks/useLiveSession.ts` — mic, WS lifecycle, playback graph.
5. `src/components/ChatDrawer.tsx` — typed fallback UI and error detail.
6. `src/auth/session.ts` + `src/hooks/useWakeWord.ts` — Phase 5/6.

Keep the UI white, monochrome, and caption-driven. No color themes.

---

## 5. Contracts

Contracts are written before handlers. Both sides use the same JSON field names.

### 5.1 WebSocket auth frame (Phase 4)

```ts
type ClientFrame =
  | { type: 'auth'; sessionId: string; deviceId: string; mode: 'dialogue' | 'open' }
  | { type: 'audio'; data: string }              // base64 PCM16, 16 kHz
  | { type: 'text'; text: string }
  | { type: 'end' };

type ServerFrame =
  | { type: 'connected'; sessionId: string; mode: 'dialogue' | 'open' }
  | { type: 'audio'; data: string }              // base64 PCM16, 24 kHz
  | { type: 'input_transcript'; text: string; speakerId?: string }
  | { type: 'output_transcript'; text: string }
  | { type: 'interrupted'; requestId: string }
  | { type: 'confirmation'; requestId: string; prompt: string; tool: string }
  | { type: 'error'; requestId: string; code: string; message: string }
  | { type: 'turn_complete'; requestId: string };
```

Auth failure closes with a typed error; no Gemini session is opened.

*Migration note:* `src/App.tsx` currently speaks the legacy `server.ts` WS shape (`{ audio }`, `{ type: "audio", audio }`, `finished`, `closed`) and migrates to these canonical frames together with Go `/live` in Phase 4.

### 5.2 Auth session

```go
type AuthSession struct {
    ID          string    `json:"id"`
    UserID      string    `json:"userId"`
    Role        string    `json:"role"` // owner | wife | guest
    DeviceID    string    `json:"deviceId"`
    Mode        string    `json:"mode"` // dialogue | open
    ExpiresAt   time.Time `json:"expiresAt"`
    AuthorizedAt time.Time `json:"authorizedAt"`
}

func (s AuthSession) Allows(private bool) bool {
    return s.Role != "guest" && (!private || time.Now().Before(s.ExpiresAt))
}
```

Rules:

- Recognition never sets `AuthorizedAt`; only PIN or phone-bound approval does.
- Default TTL `1h`, configurable via `FLO_AUTH_TTL`.
- Same recognized person resuming within TTL reuses the session.
- A different recognized person invalidates it and requires fresh authorization.
- In `open` mode each participant authorizes their own private actions; no cross-account reads.

### 5.3 Recognition result (hint only)

```go
type RecognitionResult struct {
    CandidateUserID string  `json:"candidateUserId,omitempty"`
    Confidence      float64 `json:"confidence"`
    Modality        string  `json:"modality"` // voice | face | ptt | unknown
    CapturedAt      time.Time `json:"capturedAt"`
    Consented       bool    `json:"consented"`
}
```

Low confidence or no consent ⇒ `guest`. Guest uses `FLO_GUEST_MODEL` and a limited tool set.

### 5.4 Tool result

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

Every failure produces both audible and visible output. Destructive writes return `Confirmation` first and execute only after an explicit `confirm` frame.

### 5.5 Chat REST contract

```
POST /api/chat
{ "messages": [{"role":"user"|"assistant","content":"..."}], "withAudio": bool }

200
{ "reply": string, "audioWavBase64": string?, "requestId": string, "model": string }
```

The Go handler owns model selection by actor role: guest → `FLO_GUEST_MODEL`; otherwise configured default.

### 5.6 Music tools (Phase 12)

Playback happens in the browser: the Go side resolves a URL and serves bytes, never
decodes or proxies a stream. Stream URLs stay server-side except for the one URL a
`music.play` result hands back; `GET /api/music/sources` exposes id and label only.

| Tool | Confirmation | Input | Result `detail` |
|------|--------------|-------|-----------------|
| `music.set_gain` | None (stateless intent; the browser applies it) | `{"gain": 0.0–1.0}` (clamped) | `{"gain": 0.25}` |
| `music.play` | None (harmless read) | `{"source"?: string, "query"?: string, "favourites"?: bool}` | `{"kind":"stream"|"track","url":"…","label":"…","title":"…","artist":"…","defaultGain":0.25,"alternatives":[{"id","label","why"}]}` |
| `music.queue` | None (harmless read, owner only) | `{"song_id"?: string, "query"?: string}` | `{"kind":"queue","count":1,"items":[{"url","label","title","artist"}]}` |
| `music.find` | None (harmless read) | `{"query": string}` | `{"results":[{"id","label","genre","description","mood"}]}` (max 6, no playback) |
| `music.favourite` | None (harmless write, member only) | `{"source": string}` | `{"source":{"id","label"},"label","favourite":true}` |
| `music.unfavourite` | None (harmless write, member only) | `{"source": string}` | `{"source":{"id","label"},"label","favourite":false,"removed":bool}` |
| `music.favourites` | None (member only) | `{}` | `{"favourites":[{"id","label"}]}` |
| `music.now_playing` | None (harmless read) | `{"source"?: string}` | `{"source":{"id","label"},"now":{"title","artist","album"},"recent":[{"title","artist","album"}]}` or `{"source":{"id","label"},"unsupported":true}` |
| `music.stop` | None (harmless) | `{}` | `{"action":"stop"}` |

Every music `detail` names a station as an object `{"id","label"}`; a bare id
string is not a valid wire shape. `music.find`/`music.now_playing` answer
`not_found` while `FLO_MUSIC_SOMAFM_ENABLED=false`, and no lookup may reach
somafm.com in that state.

`music.play` resolution order: `favourites:true` (members only) plays a random saved
station; a `song_id` from a Soulbeet lookup plays that remote song; otherwise a
`source` id (case-insensitive) wins and returns the configured stream or the
remote library; otherwise a `query` of 2–200 runes searches the configured radio
streams and the SomaFM catalogue together and returns the best match (a stream)
plus up to three `alternatives`, skipped when the leader wins by 12+ points;
otherwise the single configured stream is used, and with several streams the tool
returns `bad_input` listing the valid ids and asks which one to play. A guest
searches only streams: private remote library titles never appear in a guest's
results or alternatives.

Remote track URLs are played by the browser through `audio.src`, which cannot send
`X-Flo-Device`, so `music.play` signs the URL instead: the token is
`base64url`-encoded fields `version.trackId.userId.deviceId.expiry` plus an
HMAC-SHA256 signature, valid for 5 minutes. The key is derived from `FLO_DATA_KEY`
with the domain-separation label `flo/music-track-token/v1` (no extra secret), the
cookie session is still required, and a wrong track, user, device, expired, or
tampered token gets the same 401 as a missing session. Album tracks and
`music.queue` items sign with the two-hour album TTL because they can start long
after the turn; `music.queue` appends its track to the browser's playing list
without interrupting current playback (or starts it when the player is idle).

Matching caps work per query: 32 tokens after folding, and 200 runes at the tool
boundary, because scoring rebuilds a token set per channel.

SomaFM contributes 51 `somafm-<id>` sources. Channel tags and a one-line mood are
curated from each description (`internal/music/somafm/tags.go`); matching folds
accents, removes stopwords, expands a small synonym table, and scores tag hits
(highest) over title, genre, and description, with a stable score → title-hit → id
tie-break. `music.now_playing` reads SomaFM's public song feed server-side (60 s
cache) and returns `unsupported` for other configured radio streams rather than
guessing. Favourites live in `user_music_favourites` with FK cascade; guests are
denied by the registry policy.

Gain rule: the server publishes only `defaultGain` (the `FLO_DEFAULT_MUSIC_GAIN`
policy value, or 0.25). `music.set_gain` is a stateless intent tool: it validates
and clamps 0–1, returns `{"gain": …}`, and persists nothing, so it never needs
confirmation and guests may call it. The client owns the applied `audio.volume`
and its own prompt, because only the browser knows whether audio is already
playing. `FLO_DEFAULT_MUSIC_GAIN` is an operator policy value (env now, admin
console later), not a per-user preference.

---

## 6. Behavior

### 6.1 Voice session

```mermaid
sequenceDiagram
    actor U as Household member
    participant UI as PWA
    participant C as Caddy
    participant G as Go /live
    participant GM as Gemini Live
    participant DB as SQLite

    U->>UI: Wake word / tap Listen
    UI->>UI: Capture local recognition hint (no cloud)
    UI->>C: WSS /live + auth frame
    C->>G: proxy
    G->>DB: validate session/device
    alt authorized
        G->>GM: open Live session (audio + transcription)
        loop while speaking
            U->>UI: speech
            UI->>G: {type:"audio", data}
            G->>GM: PCM16 16k
            GM-->>G: audio / transcripts / turn_complete
            G-->>UI: ServerFrame
            UI->>UI: play 24k PCM + move avatar frames
        end
    else guest or auth failure
        G-->>UI: error frame or guest-scoped session
    end
```

### 6.2 Typed fallback

```mermaid
sequenceDiagram
    participant UI as PWA
    participant G as Go /api/chat
    participant GM as Gemini text+TTS
    UI->>G: POST /api/chat {messages, withAudio}
    G->>G: resolve actor + model
    G->>GM: generateContent
    alt success
        GM-->>G: reply
        opt withAudio
            G->>GM: TTS WAV
        end
        G-->>UI: {reply, audioWavBase64?, requestId, model}
    else failure
        G-->>UI: typed error + fallback spoken line
        UI->>UI: show detail panel + audible error
    end
```

Fallback spoken line: `"I'm here and listening. How can I help simplify things for you today?"`

**Language rule (R-26).** Flo writes and speaks the language of the user's last
message and defaults to European Portuguese (pt-PT) when that message is
ambiguous or the conversation starts fresh. When she replies in Portuguese she
uses European Portuguese — tu-form, no `você`, no Brazilian gerund
constructions — and she never mixes languages inside one reply. The fallback
line is localized: a Portuguese turn hears
`"Estou aqui e a ouvir. Como posso simplificar o teu dia?"`, while
`"I'm here and listening. How can I help simplify things for you today?"` stays
the byte-identical English string. `FLO_TTS_LANGUAGE` (default `pt-PT`) sets
`SpeechConfig.LanguageCode` for `/api/chat` TTS and the Live session, and the
turn language travels on `context.Context` so tool results and confirmation
prompts answer in the same language as the request.

**Per-turn language directive (R-26).** The static language rule alone loses to
Portuguese data in tool results, so each `/api/chat` turn composes the effective
system instruction as the byte-identical `FloSystemInstruction` plus a directive
naming the turn's language (`Language for this reply: English. …` /
`Idioma desta resposta: português europeu. …`); the function-calling loop uses
the same composed instruction. A single deterministic repair retry backs it:
when `lingo.Detect` disagrees with the turn language — evidence-free replies
such as `Ok.` count as a match — Flo asks once more with a corrective directive
and keeps the retry only if it matches, otherwise returning the first reply. A
turn therefore costs at most two reply calls, and the "never mixed" rule no
longer depends on model obedience alone. Brazilian Portuguese counts as drift
too: `ReplyLanguageMismatch` runs `lingo.LooksBrazilianPortuguese` on a
Portuguese reply (você/vocês, "a gente", the estar + gerund construction,
Brazilian vocabulary) and sends it through the same one-shot repair. A turn
whose tool calls already answered and whose model reply is empty stays silent:
the server returns an empty reply, skips TTS, and neither history nor the
drawer stores an empty assistant line.

**Known limitation: Live pins its speech language.** A Live session fixes the
TTS language for its whole lifetime from `FLO_TTS_LANGUAGE` at handshake time,
while typed `/api/chat` turns mirror the language per turn. An English turn
inside a Live session therefore still uses the configured voice language; the
session is not re-architected for per-turn language yet.

### 6.3 Authorization state

```mermaid
stateDiagram-v2
    [*] --> Unknown
    Unknown --> Guest: wake/PTT, no consent or low confidence
    Unknown --> HintReady: recognition hint + consent
    HintReady --> Authorized: PIN / phone approval
    Authorized --> Authorized: same person resumes within TTL
    HintReady --> HintReady: different person detected, fresh auth needed
    Authorized --> Unknown: TTL expires / explicit lock / different person
    Guest --> Unknown: explicit enroll or auth
    Authorized --> Guest: user switches to guest mode
```

### 6.4 Tool invocation with confirmation

```mermaid
sequenceDiagram
    participant U as User
    participant G as Go
    participant T as Tool adapter
    participant S as External REST API
    U->>G: "Add milk to my list"
    G->>T: Run(in, actor)
    alt destructive
        T-->>G: ToolResult{confirmation}
        G-->>U: audible + visible confirmation prompt
        U->>G: confirm(requestId)
        G->>T: execute
    else read / harmless write
        G->>T: execute directly
    end
    T->>S: request with per-user credential
    S-->>T: response/error
    T-->>G: ToolResult{spoken, detail}
    G-->>U: speak summary + render detail
```

No plaintext credential enters `ToolResult`, logs, or telemetry.

### 6.5 Avatar frame selection

```
tick every 145 ms
  speaking (output RMS):
    < 0.018       -> base
    < 0.055       -> talk_o / talk_mid by tick % 3
    < 0.110       -> talk_mid / talk_open by tick % 2
    >= 0.110      -> talk_o / talk_open by tick % 4
  thinking         -> alternate by tick % 9
  listening        -> listening if mic RMS > 0.035; else blink at tick % 12
  idle             -> blink at tick % 26
```

Keep the choppy flipbook aesthetic; do not smooth transitions into a modern animated character.

### 6.6 Retention sweep

- Daily job deletes `conversations`, `messages`, `usage_events`, and `tool_audit` rows older than 15 days.
- `users`, `biometric_templates`, and encrypted tool credentials persist until explicit user deletion.
- The sweep writes one `retention_runs` row with counts; telemetry UI shows it.

---

## 7. Data model

```mermaid
erDiagram
    USERS ||--o{ SESSIONS : has
    USERS ||--o{ CONVERSATIONS : owns
    CONVERSATIONS ||--|{ MESSAGES : contains
    USERS ||--o{ BIOMETRIC_TEMPLATES : enrolls
    USERS ||--o{ CREDENTIALS : stores
    USERS ||--o{ TOOL_AUDIT : performs
    USERS ||--o{ USAGE_EVENTS : generates

    USERS {
        string id PK
        string display_name
        string role
        string pin_hash
    }
    SESSIONS {
        string id PK
        string user_id FK
        string device_id
        datetime expires_at
        string mode
    }
    CONVERSATIONS {
        string id PK
        string user_id FK
        datetime started_at
        datetime last_at
    }
    MESSAGES {
        string id PK
        string conversation_id FK
        string role
        text content
        datetime created_at
    }
    BIOMETRIC_TEMPLATES {
        string id PK
        string user_id FK
        string kind
        blob encrypted_blob
    }
    CREDENTIALS {
        string id PK
        string user_id FK
        string provider
        blob encrypted_blob
    }
    TOOL_AUDIT {
        string id PK
        string user_id FK
        string tool
        string request_id
        string status
    }
    USAGE_EVENTS {
        string id PK
        string user_id FK
        string model
        int input_tokens
        int output_tokens
        int latency_ms
    }
```

Encryption: AES-GCM using `FLO_DATA_KEY` (32-byte base64) held only by the Go process. PINs use argon2id with per-user salt.

---

## 8. User stories

### US-01 — Speak to Flo
As a household member, I say "Hey Flo, what's on my schedule?" and hear a concise spoken answer while Flo's mouth frames move with the audio.
**Acceptance:** WSS `/live` opens after auth; input transcription appears; audio plays at 24 kHz; no cross-account data appears.

### US-02 — Type when speech is impractical
As a user in a quiet room, I type a question and get a text reply plus optional speech.
**Acceptance:** `POST /api/chat` returns `reply`, `requestId`, `model`; typed drawer shows readable detail on failure.

### US-03 — Guest is useful but bounded
As an unrecognized visitor, I can wake Flo and ask general questions.
**Acceptance:** role is `guest`; `FLO_GUEST_MODEL` used; private history/tools denied; spoken/visible explanation given.

### US-04 — Owner authorizes private data
As the owner, I confirm a PIN or phone approval before Flo reads my calendar.
**Acceptance:** no private read before `AuthorizedAt`; TTL default 1h; wrong PIN fails audibly and visibly.

### US-05 — Wife's data stays separate
As the wife, my calendar and todos are invisible to the owner's session.
**Acceptance:** authorization tests assert cross-account denial; tool credential resolver keys by `user_id` only.

### US-06 — Dialogue vs Open mode
As two household members, I can switch between a locked-to-one-person dialogue and an open multi-person conversation.
**Acceptance:** `mode` travels in auth frame; Dialogue binds to waker until pause/end; Open attributes speech where possible; private actions require each person's own authorization.

### US-07 — Destructive actions confirm
As a user, when Flo is about to delete or modify a todo, I get a spoken and visible confirmation.
**Acceptance:** `ToolResult.Confirmation` precedes execution; cancel produces no external write; confirm executes once.

### US-08 — Music volume control
As a user, I ask Flo to turn music down.
**Acceptance:** PWA adjusts its own audio gain; UI explains that system/Bluetooth volume is not controlled.

### US-09 — Web and maps
As a user, I ask Flo to search the web or open a place on the map.
**Acceptance:** REST adapters return typed `detail` payloads with URL/title; errors are spoken and readable.

### US-10 — Resume recent history
As the owner, I ask "what were we talking about yesterday?"
**Acceptance:** 15-day window query returns only my conversations; older rows are absent; guest cannot query.

### US-11 — Visible/audible failure
As a user, when the API key is missing or a tool fails, I hear a short failure line and can expand readable details.
**Acceptance:** `error.code` and `error.message` rendered; requestId shown; fallback line spoken.

### US-12 — Consentful recognition
As a user, I explicitly enroll my voice/face and can delete my template.
**Acceptance:** no capture without `consented`; visible indicator while capturing; delete removes encrypted blob and invalidates hints.

### US-13 — Local cost/latency view
As the operator, I check an in-app page showing model usage and latency for the last 15 days.
**Acceptance:** data comes from local SQLite; no external telemetry; retention row visible.

### US-14 — Operable deployment
As the operator, I run `docker compose up --build -d` on the LXC and reach `flo.home` through existing Caddy.
**Acceptance:** non-root container, `/data` volume persists, healthcheck passes, CI build succeeds; no second Caddy.

---

## 9. Cross-cutting invariants

1. **One process, one image, one volume.** No service split before telemetry evidence.
2. **Recognition ≠ authorization.** Only PIN/phone-bound session authorizes private data.
3. **Per-user isolation.** Every private query includes `user_id`; guest role is deny-by-default.
4. **Typed failure.** Every tool/model failure has `requestId`, code, readable message, and spoken summary.
5. **Monochrome UI.** White canvas, black ink, mono captions; no new theme system.
6. **Secrets server-side.** Env for global keys, AES-GCM SQLite blobs for per-user credentials/templates.
7. **No generated-file edits.** `openwiki/` regenerates; no hand edits to claims/indexes.
8. **Show before commit.** Docker/CI/deploy artifacts are reviewed by the operator first.

---

## 10. Development phases

### Phase overview

| Phase | Name | Primary outcome | Exit gate |
|-------|------|-----------------|-----------|
| 0 | Harness baseline | AGENTS/ROADMAP/README/OpenWiki | Done |
| 1 | Design baseline | requirements + architecture + DESIGN.md | Done |
| 2 | Go scaffold & toolchain | Go module, config, routes, test harness, frontend extraction start | `go test ./...`, `bun run lint`, `bun run build`, Docker build |
| 3 | Chat parity | `/api/chat` in Go with text+TTS | Contract tests pass; Express endpoint still available until cutover |
| 4 | Live WS parity + auth handshake | `/live` in Go, typed frames, guest denial | WS contract tests; `server.ts` removable |
| 5 | Identity & sessions | SQLite users, PIN, TTL, guest, modes | Cross-account tests fail closed |
| 6 | Recognition spike & consent | local wake word proof, enroll/indicator/delete | Spike result recorded; fallback PTT works |
| 7 | Tool runtime & adapters | typed tools, confirmations, per-user credentials | Confirmation + isolation tests pass |
| 8 | Telemetry & retention | local usage view + 15-day sweep | Retention test deletes only old rows |
| 9 | Deployment learning | reviewed Dockerfile/compose/CI | Operator review; CI build; Caddy routes |

### Phase 2 — Go scaffold & toolchain

**Files to touch:** `go.mod`, `cmd/flo/main.go`, `internal/config/config.go`, `internal/httpapi/routes.go`, `internal/httpapi/static.go`, `internal/testutil/*`, `vite.config.ts`, `src/audio/pcm.ts`, `src/components/AvatarStage.tsx`, `.env.example` (leave already-committed `Dockerfile`, `.dockerignore`, `compose.yaml`, `.github/workflows/ci.yml` untouched unless needed; show any edits to the operator before commit).

**Work:**
- Keep `go.mod` at `go 1.24.0` (matching Dockerfile/CI `golang:1.24`, with no higher `toolchain` bump); `go mod tidy` after first files to pin Gin, gorilla/websocket, mattn/go-sqlite3, official Gemini Go SDK, argon2.
- Parse `FLO_ADDR`, `FLO_DB_PATH`, `FLO_WEB_DIR`, `FLO_DATA_KEY`; fail fast if key invalid.
- Serve `dist/` with SPA fallback in `internal/httpapi/static.go`.
- Add Vite dev proxy for `/api` and `/live` to `go run ./cmd/flo` (`:3000`, D-029).
- Extract PCM helpers and avatar frame selection from `src/App.tsx` without visual change.

**Exit verification:** `go test ./...`, `go build ./cmd/flo`, and frontend lint/build pass. When `bun` is absent locally, local dev verification uses `npm` (without committing `package-lock.json`); `bun` (`bun run lint`, `bun run build`) and `docker build -t flo-ai-assistant:ci .` are verified in CI / server host (record any exact failures).

### Phase 3 — Chat parity

**Files to touch:** `internal/gemini/client.go`, `internal/httpapi/chat.go`, `internal/testutil/gemini_fake.go`, `src/api/client.ts`, `src/components/ChatDrawer.tsx`.

**Work:** implement `POST /api/chat` contract from §5.5; model selection by role; TTS WAV; typed errors; frontend client uses Go endpoint. Keep Express path until parity proved.

**Exit verification:** contract tests for success, missing key, TTS failure, and role-based model; UI shows readable detail.

### Phase 4 — Live WS parity + auth handshake

**Files to touch:** `internal/httpapi/live.go`, `internal/gemini/live.go`, `internal/testutil/ws_fake.go`, `src/hooks/useLiveSession.ts`, `server.ts` (delete), `package.json`.

**Work:** gorilla/websocket upgrade; auth frame validation before Gemini session; forward connected/audio/transcripts/interrupted/turn_complete/error; guest-scoped denial; remove `server.ts` and legacy scripts only after parity.

**Exit verification:** WS contract tests including unauthenticated close and guest denial; mic/playback 16k/24k verified in browser; `bun run dev` no longer required.

### Phase 5 — Identity & sessions

**Files to touch:** `internal/store/schema.sql`, `internal/store/sqlite.go`, `internal/auth/*`, `internal/httpapi/auth_middleware.go`, `internal/conversation/*`, `src/auth/session.ts`.

**Work:** users, argon2id PIN hashes, sessions, device binding, modes, 1h configurable TTL, guest role, 15-day conversation store, AES-GCM credential/template helpers.

**Exit verification:** tests prove wrong-person resume fails, TTL expires, guest cannot read private history, wife's data denied to owner and vice versa.

### Phase 6 — Recognition spike & consent

**Files to touch:** `internal/recognition/*`, `src/hooks/useWakeWord.ts`, `src/components/ConsentPanel.tsx` (new), `docs/design/spikes/wake-word.md` (new).

**Work:** local browser wake-word spike on Android Chrome and Surface Edge; capture only on wake/address; visible indicator; explicit enroll/delete; PTT fallback.

**Exit verification:** spike result recorded with device/browsers; no cloud audio; delete removes template; fallback works where wake word fails.

### Phase 7 — Tool runtime & adapters

**Files to touch:** `internal/tools/registry.go`, `internal/tools/confirmation.go`, `internal/tools/adapters/**`, `internal/store/credentials.go`, `src/components/ToolDetail.tsx` (new).

**Work:** typed `Tool` interface, per-user credential resolver, confirmation gate, REST adapters for search/images/music gain/maps/todo/calendar; MCP deferred.

**Exit verification:** confirmation cancel makes zero writes; credentials absent from logs/results; error results render both spoken and readable.

### Phase 8 — Telemetry & retention

**Files to touch:** `internal/telemetry/*`, `src/components/UsagePanel.tsx` (new), `cmd/flo/main.go` (scheduler hook).

**Work:** local usage events, in-app last-15-days view, daily retention sweep, `retention_runs` audit row.

**Exit verification:** seeded old/new rows; only old private rows deleted; no network egress from telemetry package.

### Phase 9 — Deployment learning

**Files to touch:** reviewed `Dockerfile`, `.dockerignore`, `compose.yaml`, `.github/workflows/ci.yml`, `.env.example`, `README.md`.

**Work:** operator reviews drafts before commit; set `FLO_BIND_IP`; configure external Caddy; run CI; document backup/restore of `/data`.

**Exit verification:** `flo.home` reachable via existing Caddy only; healthcheck green; `/data` survives container recreation; no second Caddy introduced.

---

## 11. Verification gates

| Gate | What it proves | Command / evidence |
|------|----------------|--------------------|
| G1 Toolchain | Go and TS build | `go test ./...`, `bun run lint`, `bun run build` |
| G2 Contracts | Wire shapes match both sides | golden JSON tests for auth frame, `ToolResult`, chat response |
| G3 Isolation | no cross-account access | role/session matrix tests |
| G4 Failure | errors audible + readable | fake Gemini/tool failures asserted in UI + handler tests |
| G5 Deployment | image and ingress work | `docker build`, healthcheck, Caddy `flo.home` probe |

Never promote "file exists" to "phase complete". Preserve complete failure output in the phase record.

---

## 12. Failure modes and mitigations

| Failure | Symptom | Mitigation |
|---------|---------|------------|
| Recognition treated as auth | guest reads owner data | `AuthSession.AuthorizedAt` set only by PIN/phone |
| Shared tool bus | wife's token used by owner | credential resolver keys by `user_id`; no global token map |
| Caddy duplication | two reverse proxies / TLS conflict | external Caddy only; compose has no Caddy service |
| Node in runtime | image bloat / drift | multi-stage build; final image has Go binary only |
| Silent failure | user sees nothing | typed `error` + spoken fallback + detail panel |
| Ambient capture | privacy breach | capture only on wake/address; consent flag; visible indicator |
| Theme creep | colorful dashboard | monochrome invariant in AGENTS + code review |
| Generated-file edits | OpenWiki corruption | regenerate via documented process |
| Premature commit | unreviewed deploy artifacts | show-before-commit rule |

---

## 13. Decisions and open questions

Recorded decisions are in `docs/design/requirements.md` as D-001…D-029. Key ones:

- D-018: existing Caddy, no second proxy.
- D-021: full recognition consent UI.
- D-022: modular monolith, split only on telemetry evidence.
- D-024: Gin + gorilla/websocket.
- D-025: `mattn/go-sqlite3` with CGO.
- D-026: official Gemini Go SDK + raw REST/WS gaps.
- D-027: endpoint-by-endpoint migration.
- D-028: `FLO_DATA_KEY` (32-byte base64) encrypts per-user templates/credentials with AES-GCM.
- D-029: Local dev uses Vite HMR proxying `/api` and `/live` (WebSocket) to `go run ./cmd/flo` (`:3000`); production Go serves `dist/` with SPA fallback.

Open questions before implementation:

1. Which Gemini Live features are missing from the official Go SDK and need raw WS calls? Resolve in Phase 4 with a spike note.
2. Exact parity criteria before deleting `server.ts`: chat + live + static fallback all passing G1/G2.
3. ~~Local dev workflow: Vite proxy target port and HMR interaction with WS upgrade.~~ Resolved by D-029 (Vite HMR proxies `/api` and `/live` to Go `:3000`).
4. Exact `FLO_DATA_KEY` rotation/backup procedure for the LXC volume.

---

## 14. Handoff checklist

Before starting any phase, the implementer must be able to answer:

- What is the one-sentence intent? (§1)
- Which phase am I executing and what are its files? (§10)
- Which contract am I implementing? (§5)
- What must never happen? (§9 and §12)
- What command proves I am done? (§11)

If any answer is unclear, stop and ask the operator rather than inferring new scope.
