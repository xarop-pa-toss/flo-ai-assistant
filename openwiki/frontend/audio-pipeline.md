---
type: "Reference"
title: "Frontend audio pipeline"
openwiki_generated: true
verified:
  - by: openwiki/0.9.0
    at: 2026-12-11T01:27:05.040Z
sources:
  - id: openwiki-source-54631e6ebf1d3b815c4a5eed
    resource: repo://src/App.tsx
  - id: openwiki-source-6a5e5377e20f8f3e9ff91f69
    resource: repo://src/audio/liveTransport.ts
  - id: openwiki-source-daf1b18cf8682e7ac4487f88
    resource: repo://src/audio/pcm.ts
  - id: openwiki-source-dc62b22d51303437c254e895
    resource: repo://src/components/AvatarStage.tsx
  - id: openwiki-source-87dd672f8fc08c5b5823715e
    resource: repo://src/hooks/useLiveSession.ts
generated: { by: "pi", at: "2026-12-11T01:27:05.040Z" }
---


# Frontend audio pipeline

The browser owns capture, playback, and the live socket; the server only moves
bytes and state. There is no browser wake word in the shipped code: the mic
toggle starts a `getUserMedia` capture and opening the mic is the explicit
push-to-talk gesture, while a wake-word spike stays on the roadmap.

## PCM conversion

`src/audio/pcm.ts` converts `Float32` samples to base64 16-bit PCM: each sample
is clamped to [-1, 1], negatives scale by `0x8000` and positives by `0x7fff`, and
the bytes are batched through `String.fromCharCode` in `0x8000`-sized chunks
before `btoa`
[repo://src/audio/pcm.ts#L1-L14]. The reverse path decodes through `atob`,
`Uint8Array`, `Int16Array`, and division by `32768.0`
[repo://src/audio/pcm.ts#L16-L30].

## Live socket

`useLiveSession` owns one `/live` WebSocket: on open it sends the auth frame with
device id and mode, waits for `connected`, and never auto-reconnects — a caller
must call `connect` again explicitly
[repo://src/hooks/useLiveSession.ts#L172-L215]. Sends before `connected` are
buffered up to two seconds of base64 PCM (`85_334` characters, oldest frames
dropped first) so the first syllables are not lost while the handshake is in
flight [repo://src/hooks/useLiveSession.ts#L79-L84,
repo://src/hooks/useLiveSession.ts#L351-L375]. Status transitions come from
`statusAfterFrame`/`statusAfterLiveError`, which keep a non-terminal error from
silencing the microphone [repo://src/audio/liveTransport.ts#L1-L54].

Incoming frames are dispatched by type: `audio` becomes a playback chunk,
transcripts feed the chat overlay, `interrupted` stops playback, `turn_complete`
flushes per-turn buffers, `confirmation` surfaces the request, and `error` reports `{code, message,
requestId}` [repo://src/hooks/useLiveSession.ts#L240-L310].

## Microphone capture

`startLiveSession` requires an authorized session, latches against double
starts, and requests mono 16 kHz audio with echo cancellation, noise suppression,
and automatic gain [repo://src/App.tsx#L1493-L1530]. A `ScriptProcessorNode` with
a 4096-frame buffer measures mic RMS, treats RMS ≥ `0.03` as speech for the
listening animation, and sends every buffer as base64 PCM16
[repo://src/App.tsx#L1545-L1575]. A one-second watchdog closes the session after
30 s without speech (`LIVE_IDLE_TIMEOUT_MS`), because silence is billed like
speech; a pending confirmation counts as activity
[repo://src/App.tsx#L104-L110, repo://src/App.tsx#L1577-L1605].

## Playback

`getOutputAudioSystem` lazily creates a 24 kHz `AudioContext` with an
`AnalyserNode` (`fftSize 256`, smoothing `0.2`), resumes it inside a user
gesture, and applies the household's chosen output device; when the browser
refuses, the UI asks for a tap instead of animating silently
[repo://src/App.tsx#L436-L480]. `schedulePcm24kChunk` schedules each chunk at
`max(now + 0.01, nextStartTime)`, advances the cursor by the buffer duration for
gapless playback, and returns the avatar to listening (live) or idle when the
last source ends [repo://src/App.tsx#L526-L575].

`stopOutputPlayback` stops and disconnects every tracked source and resets the
cursor; it runs on `interrupted`, before WAV playback, and during teardown so a
lock never leaves a speaker warm
[repo://src/App.tsx#L497-L510]. The typed-chat fallback decodes a complete WAV
base64 buffer through `decodeAudioData` and plays it on the same context, guarded
by the session epoch so a lock cannot be overtaken mid-decode
[repo://src/App.tsx#L577-L611].

## Avatar feed

`AvatarStage` runs a 145 ms interval that reads the output analyser's time-domain
data into an RMS, then maps it through `selectAvatarFrame` to the choppy
flipbook visemes, with checkpoints at `0.018`, `0.055`, and `0.11`; thinking,
listening, and idle modes use mic RMS instead
[repo://src/components/AvatarStage.tsx#L112-L145,
repo://src/components/AvatarStage.tsx#L275-L310].

## Related pages

- [Live WebSocket](../backend/live-websocket.md)
- [Avatar stage](avatar-stage.md)
