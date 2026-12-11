---
type: architecture-overview
title: Architecture overview
description: How Flo's single Go process, provider-neutral model layer, tool registry, SQLite store, and React PWA fit together, and which boundaries are deliberate.
tags: [architecture, overview, go, gin, react, sqlite, provider, tools]
verified:
  - by: openwiki/0.9.0
    at: 2026-12-11T01:27:05.040Z
sources:
  - id: openwiki-source-273266bbe8a17b686b95bc7c
    resource: repo://cmd/flo/main.go
  - id: openwiki-source-f0d5fbdb35e4602ac2842bf9
    resource: repo://internal/httpapi/routes.go
  - id: openwiki-source-552b6d83e1d1b259e32d81a4
    resource: repo://internal/llm/llm.go
  - id: openwiki-source-2d54c551aa99fd1ff1e1d49b
    resource: repo://internal/telemetry/retention.go
  - id: openwiki-source-e94df88de88e08575eeed5dd
    resource: repo://internal/tools/registry.go
  - id: openwiki-source-6ce26fe90f055e78a63e23dd
    resource: repo://src/api/client.ts
  - id: openwiki-source-54631e6ebf1d3b815c4a5eed
    resource: repo://src/App.tsx
  - id: openwiki-source-87dd672f8fc08c5b5823715e
    resource: repo://src/hooks/useLiveSession.ts
generated: { by: "pi", at: "2026-12-11T01:27:05.040Z" }
---

# Architecture overview

Flo runs as one Go process and one React frontend. `cmd/flo` loads the
configuration, opens the SQLite database, starts the telemetry recorder and the
retention scheduler, and serves one Gin engine that owns the JSON API, the
`/live` voice socket, the MCP OAuth callback, and the built SPA
[repo://cmd/flo/main.go#L34-L49, repo://cmd/flo/main.go#L222-L255,
repo://internal/httpapi/routes.go#L32-L49]. There is no second frontend
service, no queue, and no cache process: the design goal is a household
appliance that back up as one SQLite file
[repo://internal/httpapi/routes.go#L167-L186].

## Runtime topology

<!-- openwiki: mermaid parse failed and this diagram was converted to a text fence so it does not break rendering. Fix the diagram source and restore the mermaid fence. Parser error: Heuristic: an unescaped angle bracket inside a label breaks rendering; rephrase the label. -->
```text
graph LR
  Browser[React PWA<br/>src/App.tsx] -->|POST /api/chat, /api/tools| API[Gin routes<br/>internal/httpapi]
  Browser -->|WebSocket /live| Live[Live handler]
  API --> LLM[llm.Provider<br/>Gemini or OpenCode]
  Live --> Gemini[Gemini Live]
  API --> Registry[Tool registry]
  Registry --> Store[(SQLite)]
  Registry --> Navidrome[Navidrome proxy]
  Registry --> Soulbeet[Soulbeet MCP]
  Live --> Registry
```

The router is assembled by `NewRouterWithDeps` from injectable dependencies, so
tests can replace the chat client, dialer, store, and tool registry while the
production path wires the real ones
[repo://internal/httpapi/routes.go#L32-L93]. Every route that needs an identity
sits behind `RequireSession`; admin routes sit behind `RequireAdmin` and, for
mutations, an additional elevation check
[repo://internal/httpapi/routes.go#L209-L232].

## Backend modules

| Package | Responsibility | Evidence |
|---------|----------------|----------|
| `internal/httpapi` | REST routes, websocket upgrade, MCP OAuth callback, SPA fallback | [repo://internal/httpapi/routes.go#L179-L186] |
| `internal/llm` | Provider-neutral `Provider`, `Message`, `ToolSpec` shapes for typed chat | [repo://internal/llm/llm.go#L41-L79] |
| `internal/gemini` | Gemini REST/WS adapters: chat, TTS, Live, grounding | [repo://internal/gemini/live.go#L1-L20] |
| `internal/opencode` | OpenAI-compatible client for the operator's OpenCode Go plan | [repo://internal/opencode/client.go#L1-L20] |
| `internal/provider` | Per-role provider resolution and model catalog from `app_settings` | [repo://internal/provider/resolver.go#L1-L24] |
| `internal/tools` | Registry, confirmation manager, JSON-schema validation | [repo://internal/tools/registry.go#L26-L110] |
| `internal/tools/adapters` | Typed REST/tool adapters (todo, calendar, music, search, maps, images, soulbeet) | [repo://internal/tools/adapters/all.go#L1-L30] |
| `internal/mcp` | Streamable HTTP MCP client, OAuth 2.1 with DCR + PKCE, per-user grants | [repo://internal/mcp/service.go#L1-L40] |
| `internal/store` | One SQLite schema: users, sessions, conversations, settings, grants, telemetry | [repo://internal/store/sqlite.go#L1-L30] |
| `internal/auth` | PIN hashing, device-bound sessions, elevation TTL | [repo://internal/auth/session.go#L1-L30] |
| `internal/admin` | Redacting audit writer for admin actions | [repo://internal/admin/audit.go#L1-L25] |
| `internal/music` | Local library, Navidrome client, signed playback proxy, radio sources | [repo://internal/music/remote.go#L1-L25] |
| `internal/telemetry` | On-box `usage_events` recorder, sweeper, offline report | [repo://internal/telemetry/recorder.go#L1-L25] |

## One registry, two declaration paths

Tools register once with a `Spec` that carries role rules (`GuestAllowed`,
`OwnerOnly`, `TypedOnly`, `Destructive`) and a JSON Schema
[repo://internal/tools/registry.go#L26-L39, repo://internal/tools/registry.go#L93-L130].
The two consumers project the same registry differently:

- Typed chat asks `ToolSpecs` and receives every tool the actor may use as a
  provider-neutral schema [repo://internal/tools/registry.go#L184-L217].
- Voice asks `LiveDeclarations`, which additionally drops destructive tools,
  `TypedOnly` tools, and tools whose destructiveness depends on their input,
  because `/live` has no approval surface
  [repo://internal/tools/registry.go#L136-L181].

Guests never see a declaration when `GuestAllowed` is false, and an unknown role
receives none at all [repo://internal/tools/registry.go#L374-L390]. Destructive
invocations go through the confirmation manager before any write executes
[repo://internal/tools/registry.go#L254-L286].

## The model path

Typed chat depends only on `llm.Provider`; a provider turns a `Request` into a
`Reply` and hands back native turns through `Opaque`, so Gemini and OpenCode can
coexist without leaking provider types into the tool loop
[repo://internal/llm/llm.go#L1-L15, repo://internal/llm/llm.go#L76-L79].
`FLO_AI_PROVIDER` moves just this path: voice, TTS, grounded search, maps, and
images stay on Gemini. The provider choice, the plan tier, and the encrypted key
live in `app_settings`, edited from the owner settings drawer
[repo://internal/provider/resolver.go#L1-L24].

## Frontend boundary

The browser is a React 19 + TypeScript PWA. Typed chat goes through
`src/api/client.ts` [repo://src/api/client.ts#L164-L170]; the voice lifecycle is
owned by the `useLiveSession` hook, which opens the `/live` WebSocket and speaks
the frame contract shared with `internal/httpapi/live.go`
[repo://src/hooks/useLiveSession.ts#L98-L101, repo://src/hooks/useLiveSession.ts#L177-L180].
The microphone, PCM conversion, scheduled playback, and avatar animation stay in
the browser; the frontend holds no model credentials
[repo://src/App.tsx#L1492-L1493].

## Data and secrets

One SQLite file holds users, sessions, conversations/messages, tool audit rows,
`usage_events`, and the encrypted MCP grant. `FLO_DATA_KEY` is required for the
32-byte AES-GCM key that seals credentials and provider keys
[repo://internal/store/sqlite.go#L1-L30, repo://internal/store/credentials.go#L1-L25].
The 15-day retention sweep is calendar-anchored and single-flight; telemetry is
never exported, and `-telemetry-report` is the offline read path
[repo://cmd/flo/main.go#L241-L249, repo://internal/telemetry/retention.go#L1-L30].

## Failure posture

Every API error is a typed JSON envelope with a `requestId`; the response
middleware mirrors that id into `X-Request-Id` and marks JSON API responses
`no-store`, except track streaming, which keeps Range caching
[repo://internal/httpapi/routes.go#L292-L305]. `/healthz` answers `503 degraded`
when the store or tool registry is missing, so an operator can distinguish "not
configured" from "broken"
[repo://internal/httpapi/routes.go#L105-L116]. A panic is recovered into a typed
500 instead of leaking a Go stack trace
[repo://internal/httpapi/routes.go#L282-L291].

## Related pages

- [Request flows](request-flows.md)
- [Chat API](../backend/chat-api.md)
- [Live voice websocket](../backend/live-websocket.md)
- [Auth, policy, and tools](../backend/auth-and-tools.md)
