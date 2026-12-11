---
type: websocket
title: Live voice websocket
description: The GET /live contract — first-frame auth handshake, Gemini Live session setup, PCM audio and transcript frames, live-safe tool declarations with the toolCall loop, keepalive and session revalidation, and shutdown ordering.
tags: [websocket, live, voice, audio, gemini, tools, session]
verified:
  - by: openwiki/0.9.0
    at: 2026-12-11T01:27:05.040Z
sources:
  - id: openwiki-source-7337cce66210d4c2c4f01e68
    resource: repo://internal/gemini/live.go
  - id: openwiki-source-345bbcb4f16b92bcb66840c5
    resource: repo://internal/httpapi/frames.go
  - id: openwiki-source-86c284f95792ba821695d221
    resource: repo://internal/httpapi/live.go
generated: { by: "pi", at: "2026-12-11T01:27:05.040Z" }
---

# Live voice websocket

`GET /live` is the voice path. The browser speaks PCM, the server relays it to a
Gemini Live session, and model audio, transcripts, interruptions, and tool
results flow back as JSON frames. Typed chat and voice share one tool registry,
but the voice socket only ever receives the live-safe subset.

## Handshake

1. Only `/live` is upgraded; the first frame must be `{"type":"auth"}` with a
   non-empty `deviceId` and `mode` of `dialogue` or `open`, arriving before the
   five-second auth timeout with the read limit held at 8 KB until validation
   [repo://internal/httpapi/live.go#L89-L158,
   repo://internal/httpapi/frames.go#L17-L30].
2. A failed handshake closes the socket with a typed error and never opens a
   Gemini session; validator detail stays server-side
   [repo://internal/httpapi/live.go#L120-L166].
3. The bridge never adopts the client's `sessionId` as identity: it generates a
   fresh id for logs and the `connected` frame, and the authenticated session —
   not the frame — owns the mode [repo://internal/httpapi/live.go#L202-L232].

## Gemini Live session setup

The bridge dials with the role's model (`LiveModel`, or `GuestLiveModel`/guest
model for guests), the configured voice and speech language, audio-only
response modality, input and output transcription, optional server-side
`google_search` grounding, and the tools from `registry.LiveDeclarations(actor)`
[repo://internal/httpapi/live.go#L233-L262,
repo://internal/gemini/live.go#L191-L225].

The system instruction is the Flo persona plus a tool directive only when
declarations are actually attached, plus orientation context: who is speaking
and what was recently said, capped at eight messages of 240 runes
[repo://internal/gemini/live.go#L227-L262,
repo://internal/httpapi/live.go#L869-L900].

## Frames

Client → server [repo://internal/httpapi/live.go#L634-L683]:

| type | payload | meaning |
| --- | --- | --- |
| `audio` | base64 PCM | forwarded as `audio/pcm;rate=16000` |
| `text` | `text` | realtime text input into the ongoing turn |
| `end` | — | empty turn with `turnComplete: true` |
| `confirm` | `requestId`, `approve` | approve or cancel one pending typed call |

Server → client [repo://internal/httpapi/frames.go#L36-L60,
repo://internal/httpapi/live.go#L756-L783]:

`connected` (fresh session id and mode), `audio` (base64 output PCM),
`input_transcript`, `output_transcript`, `interrupted`, `turn_complete`, `error`
(typed `code`/`message` plus `requestId`), and `confirmation_cancelled`. The
`confirmation` frame is reserved in the contract but nothing emits it: the voice
path never prompts for a write.

## Keepalive and revalidation

Every client frame and every pong refreshes a 60-second read deadline; the
server pings every 30 seconds, so an idle but healthy socket survives and a
half-open one is reaped. A session revalidation runs every 60 seconds with a
five-second cap on the validator; once it fails the bridge sends
`error session_expired` and closes rather than keeping a logged-out socket alive
[repo://internal/httpapi/live.go#L30-L50,
repo://internal/httpapi/live.go#L301-L340,
repo://internal/httpapi/live.go#L628-L640].

## Tool calls on the voice socket

`pumpServer` handles a `toolCall` event inline — run every call, answer with
`SendToolResponse`, then read the next message — so the model never waits on a
queued response. Each call goes through `registry.Invoke` with the same actor,
role gate, and schema validation as typed chat; a tool failure is returned to
the model as an error body, never as a dead socket, and forwarded detail is
clamped to 2 KB [repo://internal/httpapi/live.go#L705-L735,
repo://internal/httpapi/live.go#L785-L850].

A `confirm` frame is processed under a single-flight guard, re-validates the
session, and then runs the pending call through the same manager; a second
confirmation is rejected while one is in flight
[repo://internal/httpapi/live.go#L578-L602].

## Shutdown

A clean Gemini `GoAway` is mapped to a normal end of session, not an error. On
shutdown the bridge refuses new confirmations, waits up to five seconds for an
in-flight confirmation so its result frame can still be delivered, then cancels
the writer, closes the Gemini session, and closes the socket after queued frames
flush [repo://internal/httpapi/live.go#L342-L420,
repo://internal/httpapi/live.go#L619-L632].

## Related pages

- [Frontend audio pipeline](../frontend/audio-pipeline.md)
- [End-to-end request flows](../architecture/request-flows.md)
- [Auth, policy, and tools](../backend/auth-and-tools.md)
