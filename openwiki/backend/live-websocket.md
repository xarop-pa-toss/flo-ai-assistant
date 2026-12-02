---
type: integration-reference
title: Gemini Live WebSocket relay
description: How the /live WebSocket upgrade relays browser audio and text to Gemini Live and forwards voice, transcript, interruption, and lifecycle events back to the browser.
tags: [websocket, gemini-live, audio, transcripts, integration]
verified:
  - by: openwiki/0.9.0
    at: 2026-12-02T12:57:24.062Z
sources:
  - id: openwiki-source-af559fee7f56cc7abf2bba79
    resource: repo://server.ts
  - id: openwiki-source-54631e6ebf1d3b815c4a5eed
    resource: repo://src/App.tsx
generated: { by: "pi", at: "2026-12-02T12:57:24.062Z" }
---

# Gemini Live WebSocket relay

The `/live` endpoint is a thin relay between the browser and Gemini Live. Express owns the HTTP upgrade and one Gemini Live session per browser WebSocket; it does not persist audio or transcripts server-side.

## Upgrade and session setup

- A `WebSocketServer({ noServer: true })` is attached to the existing Node HTTP server. The `upgrade` handler parses the request URL and calls `handleUpgrade` only when `pathname === "/live"`; other upgrade paths are ignored [repo://server.ts#L114-L124].
- On connection, the server creates `liveSessionPromise` with `ai.live.connect({ model: "gemini-3.8-live", ... })` [repo://server.ts#L125-L138].
- Session config uses `responseModalities: [Modality.AUDIO]`, a `Kore` prebuilt voice, `inputAudioTranscription: {}`, `outputAudioTranscription: {}`, and `FLO_SYSTEM_INSTRUCTION` [repo://server.ts#L139-L153].
- `sendToClient(payload)` JSON-stringifies messages only while `!isClosed` and `clientWs.readyState === WebSocket.OPEN` [repo://server.ts#L127-L133].

## Server → client event vocabulary

| `type` | Trigger | Payload |
|--------|---------|---------|
| `connected` | Gemini Live `onopen` | none |
| `audio` | Each `serverContent.modelTurn.parts[]` item with `inlineData.data` | `audio`: base64 24 kHz PCM16 |
| `input_transcript` | `serverContent.inputTranscription.text` | `text`, `finished` |
| `output_transcript` | `serverContent.outputTranscription.text` | `text`, `finished` |
| `interrupted` | `serverContent.interrupted` | none |
| `turn_complete` | `serverContent.turnComplete` | none |
| `error` | Gemini `onerror` or failed `liveSessionPromise` | `message` |
| `closed` | Gemini `onclose` | none |

All eight event types are emitted through the same `sendToClient` helper [repo://server.ts#L154-L222]. The client's `LiveConnectionStatus` union is `disconnected | connecting | connected | error`, while avatar mode is `idle | listening | thinking | speaking` [repo://src/types.ts#L1-L16].

## Client → server messages

Incoming frames are JSON-parsed in `clientWs.on("message")`; malformed payloads are logged as `Invalid client WS payload:` and ignored [repo://server.ts#L225-L258].

- `{ audio }` is forwarded after the session promise resolves as `session.sendRealtimeInput({ audio: { data, mimeType: "audio/pcm;rate=16000" } })` [repo://server.ts#L230-L241].
- `{ text }` is forwarded as `session.sendRealtimeInput({ text })`, letting a typed message enter a live session instead of `/api/chat` [repo://server.ts#L243-L252].
- Both paths are skipped when `isClosed` is true, and promise rejections are swallowed after the connection error has already been reported [repo://server.ts#L227-L253].

## Lifecycle and teardown

- The browser handles `connected` by setting status `connected` and avatar `listening`; `audio` by decoding and scheduling playback; `interrupted` by stopping playback and returning to `listening`; transcript and `turn_complete` events by appending messages to the React transcript [repo://src/App.tsx#L385-L452].
- `error`, `closed`, socket `onerror`, and socket `onclose` all invoke `stopLiveSession`, which closes the browser WebSocket and—through the server's `clientWs.on("close")` handler—calls `session.close()` on the resolved Gemini session [repo://src/App.tsx#L453-L471, repo://server.ts#L259-L269].
- The server's `isClosed` flag suppresses any further `sendToClient` calls during teardown [repo://server.ts#L126-L133].

## Related pages

- [End-to-end request flows](../architecture/request-flows.md)
- [Typed chat and TTS API](chat-api.md)
- [Browser audio pipeline](../frontend/audio-pipeline.md)
