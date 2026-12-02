---
type: implementation-reference
title: Browser audio pipeline
description: Browser-side PCM conversion, 16 kHz microphone capture, 24 kHz scheduled playback, analyser-driven visemes, and interruption cleanup in Flo's voice mode.
tags: [frontend, audio, pcm, websocket, animation]
verified:
  - by: openwiki/0.9.0
    at: 2026-12-02T12:57:24.062Z
sources:
  - id: openwiki-source-54631e6ebf1d3b815c4a5eed
    resource: repo://src/App.tsx
generated: { by: "pi", at: "2026-12-02T12:57:24.062Z" }
---

# Browser audio pipeline

All audio conversion and playback happen in `src/App.tsx`; the server only relays base64 payloads. Input is 16 kHz mono PCM16 captured from the microphone, and output is 24 kHz PCM16 streamed from Gemini Live or decoded from a TTS WAV.

## Conversion helpers

- `float32ToBase64Pcm16(float32Array: Float32Array): string` clamps each sample to `[-1, 1]`, scales negatives by `0x8000` and positives by `0x7fff` into `Int16Array`, then converts the bytes to binary in `0x8000`-sized chunks with `String.fromCharCode(...)` and returns `btoa(binary)` [repo://src/App.tsx#L38-L52].
- `base64Pcm16ToFloat32(base64: string): Float32Array` reverses the path: `atob`, byte copy, `Int16Array`, then division by `32768.0` [repo://src/App.tsx#L54-L67].

## Input path

`startLiveSession` requests `getUserMedia({ audio: { echoCancellation: true, noiseSuppression: true, autoGainControl: true, channelCount: 1, sampleRate: 16000 } })` and creates an `AudioContext` at 16000 Hz [repo://src/App.tsx#L336-L352]. After the WebSocket opens, a `ScriptProcessorNode(4096, 1, 1)` computes mic RMS into `micRmsRef.current` and sends `float32ToBase64Pcm16(inputChannel)` as `{ audio: base64Audio }` to `/live` on every `onaudioprocess` [repo://src/App.tsx#L356-L379]. The server forwards it with MIME type `audio/pcm;rate=16000` [repo://server.ts#L230-L241].

## Output path

`getOutputAudioSystem()` lazily creates a 24000 Hz `AudioContext` with an `AnalyserNode` (`fftSize = 256`, `smoothingTimeConstant = 0.2`) connected to `ctx.destination`, and resumes it if suspended [repo://src/App.tsx#L125-L145].

`schedulePcm24kChunk(samples)` creates a mono `AudioBuffer` at 24000 Hz, connects a `BufferSource` through the analyser, and schedules it at `Math.max(now + 0.01, nextStartTimeRef.current)`, advancing `nextStartTimeRef` by the buffer duration for gapless playback. Each source is tracked in `activeSourcesRef`, sets avatar mode to `speaking`, and on `onended` removes itself; the last source switches the avatar back to `listening` when the WebSocket is open, otherwise `idle` [repo://src/App.tsx#L163-L194].

`playWavBase64(wavBase64)` is the typed-chat fallback: it stops current playback, decodes the WAV with `ctx.decodeAudioData`, connects a new source through the same analyser, and applies the same speaking/onended logic [repo://src/App.tsx#L198-L232].

## Viseme animation

A 145 ms interval reads `getByteTimeDomainData` from the output analyser and computes RMS [repo://src/App.tsx#L246-L255]. While `speaking`, frame selection is intentionally choppy:

| Output RMS | Frames |
|------------|--------|
| `< 0.018` | `base` |
| `< 0.055` | `talk_o` every third tick, else `talk_mid` |
| `< 0.11` | `talk_mid` / `talk_open` alternating by tick |
| `>= 0.11` | `talk_o` every fourth tick, else `talk_open` |

`thinking` alternates `thinking` with a `listening` blink every ninth tick; `listening` reacts when mic RMS exceeds `0.035` and otherwise blinks at ticks 0/1 of a 12-tick cycle; `idle` blinks at tick 26 of a 26-tick cycle [repo://src/App.tsx#L259-L290].

## Interruption and cleanup

`stopOutputPlayback()` iterates `activeSourcesRef`, calls `stop()` and `disconnect()` on each source inside `try/catch`, clears the set, and resets `nextStartTimeRef` to `outputAudioCtxRef.current.currentTime` (or `0` when no context exists) [repo://src/App.tsx#L147-L161]. It is called on Gemini `interrupted`, before WAV playback, and by `stopLiveSession`, which also disconnects the input processor, closes the input context, stops mic tracks, and closes the WebSocket [repo://src/App.tsx#L202-L203, repo://src/App.tsx#L296-L323, repo://src/App.tsx#L391-L393].

## Related pages

- [Gemini Live WebSocket relay](../backend/live-websocket.md)
- [Flo avatar stage and animation](avatar-stage.md)
- [End-to-end request flows](../architecture/request-flows.md)
