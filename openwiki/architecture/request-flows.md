---
type: request-flow
title: End-to-end request flows
description: Ordered browser-to-Gemini flows for Flo voice sessions and typed chat, including audio scheduling, transcript accumulation, and failure handling.
tags: [architecture, request-flow, websocket, audio, transcripts, chat]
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

# End-to-end request flows

Two paths reach Gemini: a real-time voice path over WebSocket `/live`, and a typed-chat path over `POST /api/chat`. Both converge on browser-side audio playback and the avatar state machine, but they differ in where the reply text originates.

## Voice session startup and mic streaming

1. Clicking the avatar or **Listen** calls `handleToggleMic`, which starts a session when disconnected and stops it when connected/connecting [repo://src/App.tsx#L481-L490].
2. `startLiveSession` clears the error banner and manual frame override, sets status to `connecting` and avatar mode to `thinking`, initializes the output AudioContext inside the user gesture, requests a 16 kHz mono mic stream, then opens `ws(s)://<host>/live` [repo://src/App.tsx#L326-L356].
3. The server upgrades only the `/live` pathname and calls `ai.live.connect` for `gemini-3.8-live`; its `onopen` callback sends `{ type: "connected" }`, which moves the client to `connected` / `listening` [repo://server.ts#L114-L125, repo://server.ts#L138-L156, repo://src/App.tsx#L385-L387].
4. After the socket opens, the client creates a `ScriptProcessorNode(4096, 1, 1)`, measures mic RMS for listening animation, converts each input buffer with `float32ToBase64Pcm16`, and sends `{ audio: base64Audio }` [repo://src/App.tsx#L356-L379].
5. The server waits on `liveSessionPromise`, then forwards audio as `session.sendRealtimeInput({ audio: { data, mimeType: "audio/pcm;rate=16000" } })`; typed text sent while live is active uses the same promise with `sendRealtimeInput({ text })` [repo://server.ts#L227-L252].

## Reply audio, visemes, and transcripts

- Server `modelTurn.parts` with `inlineData.data` are relayed as `{ type: "audio", audio }`; the client decodes them with `base64Pcm16ToFloat32` and calls `schedulePcm24kChunk`, which sets avatar mode to `speaking`, queues gapless 24 kHz playback, and returns to `listening` (socket open) or `idle` when the last source ends [repo://server.ts#L157-L174, repo://src/App.tsx#L388-L390, repo://src/App.tsx#L163-L194].
- While speaking, a 145 ms interval reads the output analyser RMS and steps through `talk_o` / `talk_mid` / `talk_open` / `base` frames; mic RMS drives `listening` animation when the user speaks [repo://src/App.tsx#L246-L292].
- `input_transcript` and `output_transcript` chunks are accumulated in `liveUserTranscriptRef` and `liveModelTranscriptRef`; on `finished`, the trimmed text becomes a `user` or `assistant` message and the accumulator is cleared [repo://server.ts#L175-L190, repo://src/App.tsx#L394-L432].
- On `turn_complete`, any leftover model transcript is flushed as an assistant message, and the avatar returns to `listening` if no audio sources remain. An `interrupted` event stops playback and switches the avatar to `listening` [repo://server.ts#L191-L197, repo://src/App.tsx#L391-L393, repo://src/App.tsx#L433-L452].

## Typed chat fallback

1. `handleSendTextMessage` trims input, appends the user message immediately, clears the input, and initializes output audio. If a WebSocket is already open it sends `{ text: trimmed }` and switches to `thinking`; Gemini Live then supplies audio/transcripts through the flow above [repo://src/App.tsx#L493-L521].
2. With no live socket, the client sends the full `nextMessages` array plus `withAudio: true` to `/api/chat` and sets `thinking` [repo://src/App.tsx#L525-L534].
3. The server validates the array, maps `assistant` → `model` and all other roles → `user`, calls `generateContent` on `gemini-3.8-flash` with Flo's system instruction and temperature 0.7, then attempts TTS via `interactions.create` on `gemini-3.8-flash-lite-tts` (voice Kore, `en-US`) [repo://server.ts#L42-L99].
4. The response is `{ reply, audioWavBase64 }`. The client appends the assistant message, decodes and plays the WAV if present, otherwise returns to `idle`; TTS failure alone is logged server-side and still returns text [repo://server.ts#L100-L104, repo://src/App.tsx#L538-L560].

## Failure and teardown ordering

- Server errors from Live callbacks, connection promise rejection, or missing API key are sent as `{ type: "error", message }`; Gemini close sends `{ type: "closed" }`. Client `error`, `closed`, `onerror`, and `onclose` handlers all call `stopLiveSession` after showing a banner where applicable [repo://server.ts#L199-L222, repo://src/App.tsx#L453-L471].
- `stopLiveSession` disconnects the processor, closes the input AudioContext, stops mic tracks, closes the WebSocket, stops scheduled output playback, resets mic RMS, and returns status to `disconnected` / avatar to `idle`. The same cleanup runs on unmount [repo://src/App.tsx#L296-L323, repo://src/App.tsx#L564-L568].
- `POST /api/chat` validation errors return HTTP 400 and handler errors return HTTP 500 with `error`; the client banner shows that message and restores `idle` [repo://server.ts#L45-L49, repo://server.ts#L105-L109, repo://src/App.tsx#L556-L559].

## Related pages

- [Architecture overview](overview.md)
- [Typed chat and TTS API](../backend/chat-api.md)
- [Gemini Live WebSocket relay](../backend/live-websocket.md)
- [Browser audio pipeline](../frontend/audio-pipeline.md)
