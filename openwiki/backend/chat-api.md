---
type: api-reference
title: Typed chat and TTS API
description: Contract and implementation of POST /api/chat, including message mapping, Gemini text generation, optional TTS audio, and error behavior.
tags: [api, chat, tts, express, gemini]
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

# Typed chat and TTS API

`POST /api/chat` is the non-live path for typed messages. It accepts the current chat transcript, asks Gemini for a Flo-style reply, and optionally generates spoken audio for the browser to play.

## Request contract

- Method/path: `POST /api/chat`, parsed by `express.json()` [repo://server.ts#L24-L25, repo://server.ts#L42-L44].
- Body: `{ messages: [...], withAudio?: boolean }`. `messages` must be an array; `withAudio` defaults to `true` [repo://server.ts#L44-L49].
- Each item is shaped `{ role: string, content: string }`; roles map to Gemini contents with `assistant` → `model` and every other role → `user`, with `parts: [{ text: content }]` [repo://server.ts#L51-L54].

```json
{
  "messages": [
    { "role": "user", "content": "Hi Flo" },
    { "role": "assistant", "content": "Hello! What's on your mind?" }
  ],
  "withAudio": true
}
```

The client sends the full `nextMessages` array (including the freshly appended user message) and disables its send button while awaiting the reply [repo://src/App.tsx#L493-L534].

## Text generation

The handler calls `ai.models.generateContent({ model: "gemini-3.8-flash", contents: formattedContents, config: { systemInstruction: FLO_SYSTEM_INSTRUCTION, temperature: 0.7 } })` [repo://server.ts#L56-L63]. The system instruction fixes Flo's persona and 1–3 sentence spoken default [repo://server.ts#L11-L19]. If `response.text` is empty, the server uses the fallback: `I'm here and listening. How can I help simplify things for you today?` [repo://server.ts#L65-L68].

## TTS generation and fallback

When `withAudio` is truthy, the handler calls `ai.interactions.create` with:

- model: `gemini-3.8-flash-lite-tts`;
- input: one text item whose text is the reply with `*`, `#`, `_`, backticks, and `~` stripped, plus a `speech_metadata` annotation with style `Warm, friendly, calm conversational voice`;
- `response_format: { type: "audio" }`;
- `generation_config.speech_config`: language `en-US`, voice `Kore` [repo://server.ts#L69-L98].

`output_audio.data` is returned as `audioWavBase64`. Any TTS exception is logged with `console.warn("TTS generation fallback:", ttsErr)` and leaves `audioWavBase64` as `null`; the text reply still succeeds [repo://server.ts#L97-L101].

## Response and errors

Success returns HTTP 200 with `{ reply, audioWavBase64 }`, where `audioWavBase64` is either a WAV base64 string or `null` [repo://server.ts#L104]. Invalid input returns HTTP 400 `{ error: "Missing messages array" }`; any other handler error is logged as `Error in /api/chat:` and returns HTTP 500 with `error: error.message || "Unable to reach Flo's assistant service."` [repo://server.ts#L45-L49, repo://server.ts#L105-L109].

On the client, a successful `audioWavBase64` is decoded with `ctx.decodeAudioData` and played through the analyser; without audio, avatar mode returns to `idle`. Failed requests show the server error in the banner and also return to `idle` [repo://src/App.tsx#L538-L559].

## Related pages

- [End-to-end request flows](../architecture/request-flows.md)
- [Gemini Live WebSocket relay](live-websocket.md)
- [Configuration and secrets](../configuration/environment.md)
