# AGENTS.md — Flo AI Assistant

## Project Purpose

Flo is a private, self-hosted, multi-user voice/chat home appliance and a deployment teaching example. It serves two operator intents at once:

1. A household companion: recognize who wakes or addresses her, hold separate conversations/tools per person, speak and listen in the stark monochrome UI, and keep 15 days of resumable history.
2. A reference/training example: one Dockerized app on a Proxmox LXC, GitHub Actions CI, and ingress through the home's existing Caddy — easy to operate, back up, and explain.

**Project roadmap:** PROJECT-ROADMAP.md — the living plan that gates scope creep and guides controlled evolution.

## Intent (one sentence)

Build a private, self-hosted, multi-user voice/chat home appliance where the monochrome illustrated Flo avatar in a TypeScript PWA listens, speaks, and safely acts on each household member's own tools through a Go backend, deployed as a small Docker/CI teaching example behind the home's existing Caddy.

## Current hard rules

- Preserve the minimalist monochrome UI: white canvas, black-and-white pen-and-ink Flo frames, small mono captions, no colorful dashboard.
- Keep one app container with one SQLite volume. Modular monolith now; tools and recognition are interfaces, not processes. Split only when local telemetry justifies it.
- Reuse the existing Caddy container for `*.home` ingress. No second Caddy in the Flo LXC initially.
- Recognition is a hint, never authorization. Private data requires a PIN or phone-bound session; default auth TTL is 1 hour and is configurable.
- Guests are unrecognized users: same wake word, conversation, limited tools, configurable lower-cost model, no private history or credentials.
- In Open mode, each participant authorizes their own sensitive actions; neither can access the other's private data, history, or credentials.
- Secrets stay server-side. Gemini/Google keys come from env/secrets and are never committed; per-user tool credentials are encrypted in SQLite.
- Tool calls are live behind the confirmation gate: destructive writes need an actor-bound approval before any write, while reads and harmless writes run directly.
- Both tool paths use one registry: typed chat through `ToolSpecs`, voice through `LiveDeclarations` + `toolCall`/`SendToolResponse`. Voice never advertises a tool that can need confirmation (no approval surface on `/live`), so destructive writes stay typed-only until a voice confirmation design exists.
- Docker/CI/deploy artifacts are in scope, but show them to the operator before any commit or push.
- Do not hand-edit generated OpenWiki pages; regenerate them through the documented process.

## Stack

- Frontend: React 19 + TypeScript + Vite 6 + Tailwind CSS 4 (utility-only, monochrome), packaged as a PWA for Surface Pro 4 and Android phones.
- Backend: Go with Gin for REST/static serving, `gorilla/websocket` for `/live`, and CGO-backed `mattn/go-sqlite3` for one SQLite file. Node/Bun exists only in the frontend build stage, not in the production image.
- AI: official Google Gen AI Go SDK where supported, with thin raw REST/WS adapters for Live/TTS gaps. Text chat and its tool loop run behind the `internal/llm` provider interface, so `FLO_AI_PROVIDER=opencode` moves just that path to the operator's OpenCode Go plan (`internal/opencode`, OpenAI-compatible, `x-opencode-session` header) while voice, TTS, grounded search, maps and images stay on Gemini. Provider choice, per-role models, the plan tier and the encrypted key live in `app_settings`, edited from the owner settings drawer. Guest model id is configurable.
- Audio: browser wake-word spike with push-to-talk fallback; 16 kHz mic PCM into `/live`, 24 kHz output PCM playback; app-level gain only.
- Identity: Flo-local SQLite users, hashed PINs, sessions with device binding, encrypted biometric templates and per-user tool credentials.
- Tools: six live REST adapters (`todo`, `calendar`, `music`, `search.web`, `maps.search`, `images.generate`) behind a typed Go `Tool[In,Out]` contract and the confirmation gate; callable from typed chat and, for the non-destructive subset, from a Live voice session (server-side `google_search` grounding covers voice web search); MCP deferred, no MCP server processes now.
- Config: `cmd/flo` loads `.env` from the working directory (or `FLO_ENV_FILE`); real process environment values always win, and `-config-check` / `-probe-models` diagnose the effective config (`-probe-models` probes Gemini plus the resolved OpenCode models, one live turn each).
- Deployment: Docker on Proxmox LXC; existing Caddy routes `flo.home` to the app; GitHub Actions builds and checks frontend, backend, and image.

## Conventions

- `bun install`, `bun run lint` (tsc --noEmit), `bun run build`, `go test ./...`, and `go build ./cmd/flo` must succeed.
- Go tests live next to code (`*_test.go`); frontend tests (when added) live next to code (`*.test.ts` / `*.test.tsx`).
- Define contracts before code: WS auth handshake, `AuthSession`, `RecognitionResult`, Go `Tool[In,Out]`/`ToolResult`.
- Keep `/api/chat` and `/live` wire-compatible with `src/App.tsx`: the migration replaced the Express endpoints one by one, and `server.ts` was removed in Phase 4.
- Every tool result has a spoken summary and readable detail/error with a `requestId`.
- Destructive writes require confirmation; reads and harmless writes do not.
- Telemetry stays on-box in SQLite `usage_events`; the 15-day deletion sweep is calendar-anchored on a daily single-flight scheduler, and `-telemetry-report N` is the offline evidence command (no rule changes).
- Commit messages follow Conventional Commits: `<type>(<scope>): <description>`; body and footers separated by blank lines.
- Note: the repo has no ESLint/Prettier config; `bun run lint` is TypeScript type-checking only. Don't claim style linting.
- Show Docker/CI/deploy artifacts before committing them.

## Build / Run

Local frontend:

```sh
bun install
bun run build          # Vite static bundle -> dist/
bun run lint           # tsc --noEmit only
```

Local backend:

```sh
cp .env.example .env   # set GEMINI_API_KEY for local use
go run ./cmd/flo       # http://localhost:3000
go test ./...
```

Docker (draft):

```sh
cp .env.example .env   # set GEMINI_API_KEY and FLO_BIND_IP
docker compose up --build -d
# Existing Caddy: reverse_proxy flo.home -> FLO_LXC_IP:3000
```

In AI Studio, secrets and `APP_URL` are injected automatically; do not add a client-side key UI.

## Repo Layout

```
cmd/flo/main.go         # Go entrypoint: config, Gin router, graceful shutdown
internal/               # Go modules: httpapi, auth, store, recognition, gemini, tools, telemetry
server.ts               # deleted in Phase 4 (Express prototype, replaced endpoint-by-endpoint)
src/App.tsx             # React UI: avatar stage, chat drawer, audio lifecycle
src/types.ts            # Shared frontend types
src/main.tsx            # React entrypoint
src/index.css           # Tailwind theme + global monochrome styling
public/assets/aistudio/ # Six Flo flipbook PNG frames
src/assets/images/      # Original Flo avatar source image
docs/design/            # Approved requirements.md and architecture.md workpapers
docs/design/phase6-recognition-spike.md  # Phase 6 spike protocol + consent contract (design only)
dist/                   # Vite build output served by Go (gitignored)
Dockerfile              # Draft multi-stage Go + Vite image (show before commit)
.dockerignore           # Draft build context filter (show before commit)
compose.yaml            # Draft one-app-container runtime (show before commit)
.github/workflows/      # CI drafts (show before commit)
metadata.json           # AI Studio applet metadata
.env.example            # Environment variable documentation
PROJECT-ROADMAP.md      # Living plan / scope-creep gate
```

<!-- OPENWIKI:START -->

## OpenWiki

This repository has a generated `openwiki/` evidence index. It is optional just-in-time context, not required startup reading.

- Do not enumerate, preload, or search wikis at task start. Use retrieval when the user asks for it, when unfamiliar architecture or dependency behavior materially affects the task, or when source inspection leaves an important uncertainty. Stop once the question is grounded.
- When those conditions apply and OpenWiki retrieval tools are available, use `openwiki_search` for just-in-time context and `openwiki_read` for the relevant complete sections. If search returns `workspace_required`, ask which listed workspace to use and retry with its ID.
- Use `openwiki_list_workspaces` or `openwiki_list_wikis` when workspace membership itself needs to be discovered.
- If the retrieval tools are unavailable, read `openwiki/quickstart.md` and follow its links to the relevant pages.
- Treat source code and tests as authoritative. A brief's unknowns and review items are verification gaps, not automatic requirements.
- Prefer the narrowest quiet validation that proves the changed behavior. Preserve complete failure output.

Use the repository's documented maintenance process to refresh generated pages after source changes. Check its configuration and completed runs before relying on automatic updates. Do not hand-edit generated OpenWiki pages unless explicitly asked; prefer updating source code/docs and letting OpenWiki regenerate.

<!-- OPENWIKI:END -->
