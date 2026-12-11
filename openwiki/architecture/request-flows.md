---
type: request-flows
title: Request flows
description: End-to-end traces for typed chat with tool calls and the confirmation gate, the /live voice handshake and voice tool loop, the Soulbeet MCP link, and Navidrome playback.
tags: [request-flows, chat, live, websocket, mcp, oauth, navidrome, playback]
verified:
  - by: openwiki/0.9.0
    at: 2026-12-11T01:27:05.040Z
sources:
  - id: openwiki-source-575e43324de435336c74a56a
    resource: repo://internal/httpapi/chat_tools.go
  - id: openwiki-source-726b19c9d8794b3ab514d36f
    resource: repo://internal/httpapi/chat.go
  - id: openwiki-source-86c284f95792ba821695d221
    resource: repo://internal/httpapi/live.go
  - id: openwiki-source-03689aa098d9bd4e028d66d6
    resource: repo://internal/httpapi/mcp.go
  - id: openwiki-source-890c40c6f300aa180226209a
    resource: repo://internal/httpapi/music_remote.go
  - id: openwiki-source-e7be6b021e481f36a87febe9
    resource: repo://internal/mcp/service.go
  - id: openwiki-source-7290f6fa984fcad2da97a650
    resource: repo://internal/music/remote.go
  - id: openwiki-source-a4ad804654c860cb456e796c
    resource: repo://internal/music/token.go
  - id: openwiki-source-e94df88de88e08575eeed5dd
    resource: repo://internal/tools/registry.go
  - id: openwiki-source-87dd672f8fc08c5b5823715e
    resource: repo://src/hooks/useLiveSession.ts
generated: { by: "pi", at: "2026-12-11T01:27:05.040Z" }
---

# Request flows

The typed path and the voice path share one tool registry but differ in how a
turn reaches the model and how a tool result returns. This page traces both, then
the two link-and-stream flows that connect the household music server.

## Typed chat with tools

1. The browser posts `{messages, withAudio}` to `/api/chat`; the request body is
   capped and every message is validated for role, emptiness, and rune count
   [repo://internal/httpapi/chat.go#L102-L180].
2. The turn language is detected once from the last user message, then the
   provider and model are resolved per actor (owner, member, or guest)
   [repo://internal/httpapi/chat.go#L160-L200].
3. The handler calls `runToolChat` with `registry.ToolSpecs(actor)`, so the model
   only ever sees tools that role may use [repo://internal/httpapi/chat.go#L200-L220,
   repo://internal/tools/registry.go#L184-L217].
4. `runToolChat` loop: complete → if the reply has calls, append the assistant
   turn with its native `Opaque` payload, invoke each call through the registry,
   record a telemetry event, and append `RoleTool` results before completing
   again. The loop is bounded by `maxToolRounds` and ends with one toolless
   completion [repo://internal/httpapi/chat_tools.go#L44-L120].
5. If a tool needs confirmation, `runToolChat` returns immediately with the
   prompt and the pending call; the write has not happened
   [repo://internal/httpapi/chat_tools.go#L110-L135,
   repo://internal/tools/registry.go#L254-L286]. The browser approves through
   `POST /api/tools/confirm`.
6. The conversation turn is persisted before any body is written, so a history
   that expired can still answer `409 conversation_gone`
   [repo://internal/httpapi/chat.go#L252-L290].
7. With `Accept: application/x-ndjson` the reply frame is written first, the TTS
   `audio` frame follows, and the stream ends with `done`; a non-streaming
   client receives one JSON body with `reply`, optional `audioWavBase64`, and
   `toolResults` [repo://internal/httpapi/chat.go#L292-L330,
   repo://internal/httpapi/chat.go#L388-L403].

## Voice: /live handshake and tool loop

1. The browser opens `/live` and sends an `auth` frame containing `sessionId`,
   `deviceId`, and `mode` as the first message
   [repo://src/hooks/useLiveSession.ts#L184-L203].
2. The server upgrades only `/live`, enforces an auth read deadline, rejects any
   first frame that fails validation, and never forwards validator detail to the
   browser [repo://internal/httpapi/live.go#L120-L166].
3. After authentication the bridge is opened with a freshly generated session
   id and the tool declarations for that actor
   [repo://internal/httpapi/live.go#L200-L260]. `LiveDeclarations` already
   excludes destructive tools, `TypedOnly` tools, and input-dependent
   confirmations, so the voice model cannot request a write that would need
   approval [repo://internal/tools/registry.go#L136-L181].
4. A model tool call arrives as a `LiveEventToolCall`; the bridge runs every call
   in the message through the same registry and answers with
   `SendToolResponse`, clamping forwarded detail to 2 KB
   [repo://internal/httpapi/live.go#L715-L720, repo://internal/httpapi/live.go#L785-L848].
5. Anything the voice surface cannot fully handle is simply absent from the
   declaration list; `images.generate` is excluded for the same reason even
   though it is harmless [repo://internal/tools/registry.go#L176-L181].

## Soulbeet MCP link

1. `POST /api/mcp/connect` is owner-only and elevation-gated. It starts an OAuth
   flight and returns `{authorizationUrl}`; the operator completes consent on the
   music server's own login page, so Flo never sees that password
   [repo://internal/httpapi/mcp.go#L46-L71, repo://internal/mcp/service.go#L108-L149].
2. The registered redirect URI is fixed at `/api/mcp/oauth/callback`, derived
   from the request host and HTTPS detection
   [repo://internal/httpapi/mcp.go#L129-L141].
3. The callback needs no Flo session: the single-use, PKCE-bound state binds it
   to the user who started the flight, exchanges the code, stores the encrypted
   grant, and redirects to `/?mcp=connected|error`
   [repo://internal/httpapi/mcp.go#L97-L133, repo://internal/mcp/service.go#L151-L205].
4. Tool calls go through `Service.Call`, which refreshes the access token from
   the encrypted refresh token on expiry (single-flight) and retries once on a
   401 [repo://internal/mcp/service.go#L209-L260].
5. `GET /api/mcp/status` returns link state without any token material; the
   settings card renders endpoint, scope, expiry, and last error only
   [repo://internal/httpapi/mcp.go#L23-L44].

## Navidrome playback

1. A music tool that matched a remote track returns a `/api/music/remote/:id?t=…`
   URL; the token is HMAC-signed over the track id, user id, device id, and
   expiry, so the browser holds no Navidrome credential
   [repo://internal/music/remote.go#L1-L25, repo://internal/music/token.go#L1-L30].
2. The handler verifies the token against the session before doing anything,
   parses the Navidrome song id, and forwards the client's `Range` header
   upstream [repo://internal/httpapi/music_remote.go#L27-L60].
3. Upstream `Content-Type`, `Content-Length`, `Content-Range`, `Accept-Ranges`,
   `Last-Modified`, and `ETag` are copied so seeking works; everything else,
   including cookies, stays upstream. The proxy answers with
   `Cache-Control: private, no-store` and streams the body
   [repo://internal/httpapi/music_remote.go#L12-L24,
   repo://internal/httpapi/music_remote.go#L60-L70].
4. The response middleware deliberately does not buffer track paths, so audio is
   never held in memory before it reaches the browser
   [repo://internal/httpapi/routes.go#L292-L305].

## Related pages

- [Chat API](../backend/chat-api.md)
- [Live voice websocket](../backend/live-websocket.md)
- [Music library and playback](../backend/music.md)
- [Auth, policy, and tools](../backend/auth-and-tools.md)
