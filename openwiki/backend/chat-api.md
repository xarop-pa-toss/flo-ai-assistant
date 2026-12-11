---
type: api-reference
title: Chat API
description: The POST /api/chat contract — body validation, per-actor provider and model resolution, tool projection with the confirmation gate, NDJSON reply/audio/done streaming, typed errors, and telemetry.
tags: [api, chat, tools, ndjson, streaming, tts, provider, telemetry]
verified:
  - by: openwiki/0.9.0
    at: 2026-12-11T01:27:05.040Z
sources:
  - id: openwiki-source-575e43324de435336c74a56a
    resource: repo://internal/httpapi/chat_tools.go
  - id: openwiki-source-726b19c9d8794b3ab514d36f
    resource: repo://internal/httpapi/chat.go
  - id: openwiki-source-345bbcb4f16b92bcb66840c5
    resource: repo://internal/httpapi/frames.go
  - id: openwiki-source-0ba4d4fa5bdfc8d9241f7d2a
    resource: repo://internal/httpapi/telemetry.go
  - id: openwiki-source-80e8ba70801073fc82bb178a
    resource: repo://internal/provider/resolver.go
generated: { by: "pi", at: "2026-12-11T01:27:05.040Z" }
---

# Chat API

`POST /api/chat` is the typed path. The browser sends the visible transcript;
the server validates it, resolves a provider and model for the actor, runs the
tool loop, and returns either one JSON body or an NDJSON stream whose reply
frame arrives before the speech exists.

## Request contract

```json
{ "messages": [{ "role": "user", "content": "Hi Flo" }], "withAudio": true }
```

- The body is capped at 1 MiB and decoded as `ChatRequest`; `withAudio` is a
  pointer, so omitting it means "spoken reply yes"
  [repo://internal/httpapi/chat.go#L34-L44,
  repo://internal/httpapi/frames.go#L66-L82].
- At most 50 messages and 8000 runes per message; roles are only `user` and
  `assistant`, and content may not be blank
  [repo://internal/httpapi/chat.go#L141-L190].
- The turn language is detected once from the last user message and carried in
  the context, so errors and tool results speak the same language as the request
  [repo://internal/httpapi/chat.go#L136-L138,
  repo://internal/httpapi/chat.go#L405-L412].

Validation failures are typed, not free text: `invalid_json`,
`empty_messages`, `invalid_role`, `empty_content`, `bad_request` (too many
messages or overlong content), and `413 body_too_large`
[repo://internal/httpapi/chat.go#L141-L190].

## Provider and model resolution

`resolveChatTurn` asks `provider.Settings.Resolve(ctx, role)` for a
`{Provider, Model, SessionSeed}`. Gemini is used when the provider setting is
`gemini`, and also when `opencode` is selected but has no key — that fallback is
recorded with reason `no_key` so the settings panel can show it
[repo://internal/provider/resolver.go#L23-L65,
repo://internal/httpapi/chat.go#L464-L512].

If the selected model vanished between catalog refresh and the call, the handler
refreshes the catalog, re-resolves, and retries the turn once; any other error is
classified instead [repo://internal/httpapi/chat.go#L211-L235,
repo://internal/httpapi/chat.go#L513-L520].

## Tool projection and confirmation

`deps.Tools.ToolSpecs(actor)` produces the model-visible tool list for that role;
`runToolChat` runs the bounded loop and returns the reply, tool results, and
usage. A tool that needs confirmation ends the loop with the pending call in the
result, and the client approves it through `POST /api/tools/confirm`
[repo://internal/httpapi/chat.go#L212-L232,
repo://internal/httpapi/chat_tools.go#L44-L115].

When no provider is injected, the handler still uses the tool loop if the chat
client implements `gemini.FunctionCaller`; otherwise it takes the plain
`GenerateReply`/`GenerateReplyWithUsage` path with no tools at all
[repo://internal/httpapi/chat.go#L233-L248].

## Response shapes

Non-streaming clients receive one `ChatResponse`:
`{reply, audioWavBase64?, requestId, model, toolResults?}`
[repo://internal/httpapi/frames.go#L83-L90].

Clients that send `Accept: application/x-ndjson` receive
`Content-Type: application/x-ndjson`, `Cache-Control: no-store`, and
`X-Accel-Buffering: no`. Frames are `reply` (with tools), then `audio` when TTS
is ready, then `done`; each is flushed immediately so a proxy cannot restore the
wait the stream exists to remove
[repo://internal/httpapi/chat.go#L354-L385].

TTS is best-effort in both shapes: a synthesis failure is logged and the turn
still succeeds without audio, because the text already reached the reader
[repo://internal/httpapi/chat.go#L292-L330,
repo://internal/httpapi/chat.go#L388-L403].

## Errors

Failures use `{"error":{code, message, requestId, spoken, retryable?}}`
[repo://internal/httpapi/chat.go#L89-L100]. Status mapping is deliberate:
`409 conversation_gone` when the stored turn disappeared between persistence and
streaming, `503 api_key_missing` when no key is configured, `502` for a generic
upstream failure, `504` for `timeout`, `429` for `rate_limited`/`quota_exceeded`,
and `503` for `model_unavailable`
[repo://internal/httpapi/chat.go#L254-L290].

The `spoken` line is user-facing and localized; the classified diagnostic (which
names env vars and models) goes only to the server log with the request id, with
configured secrets redacted [repo://internal/httpapi/chat.go#L249-L259,
repo://internal/httpapi/chat.go#L434-L446].

## Persistence and telemetry

The conversation turn is written before the first byte of the body, so recording
can never delay the reply but a vanished history still produces the retryable
`409` [repo://internal/httpapi/chat.go#L252-L290]. After the body is complete one
`chat` telemetry event carries model, token counts, latency, and the outcome code
[repo://internal/httpapi/telemetry.go#L82-L96]; each tool call records its own
event including the confirmation-gated path
[repo://internal/httpapi/telemetry.go#L98-L130].

## Related pages

- [End-to-end request flows](../architecture/request-flows.md)
- [Live voice websocket](live-websocket.md)
- [Auth, policy, and tools](auth-and-tools.md)
- [Configuration and environment](../configuration/environment.md)
