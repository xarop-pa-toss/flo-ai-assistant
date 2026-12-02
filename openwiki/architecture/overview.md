---
type: architecture-overview
title: Architecture overview
description: How the Flo AI Assistant single Node process combines Express, Vite, React, and server-side Gemini APIs, and which deployment boundaries are deliberately left to the operator.
tags: [architecture, overview, express, vite, react, gemini, single-process]
verified:
  - by: openwiki/0.9.0
    at: 2026-12-02T12:57:24.062Z
sources:
  - id: openwiki-source-5f5b95b3d6a215fa02ceb945
    resource: repo://.env.example
  - id: openwiki-source-8037e2358a2c4f9b2c722a11
    resource: repo://AGENTS.md
  - id: openwiki-source-5b54a58d1b51cd490b0e7162
    resource: repo://package.json
  - id: openwiki-source-e34613b7394725b70872f758
    resource: repo://PROJECT-ROADMAP.md
  - id: openwiki-source-af559fee7f56cc7abf2bba79
    resource: repo://server.ts
  - id: openwiki-source-54631e6ebf1d3b815c4a5eed
    resource: repo://src/App.tsx
generated: { by: "pi", at: "2026-12-02T12:57:24.062Z" }
---

# Architecture overview

Flo AI Assistant is a compact web app built around a single Node process. That process owns the HTTP API, the real-time WebSocket relay, and the frontend delivery path; the browser owns microphone capture, audio playback, and the stop-motion avatar UI. Gemini credentials and all model calls stay on the server [repo://server.ts#L20-L40, repo://AGENTS.md#L28-L31].

## Runtime topology

```mermaid
graph LR
  Browser[Browser: src/App.tsx] -->|POST /api/chat| Express[Express app in server.ts]
  Browser -->|WebSocket /live| WSS[WebSocketServer on same HTTP server]
  Express -->|generateContent / interactions.create| Gemini[GoogleGenAI]
  WSS -->|live.connect| Gemini
  Express -->|dev: Vite middleware / prod: dist static| Browser
```

- `server.ts` creates one `http.Server` around one Express app, listens on `0.0.0.0:3000`, and attaches a `WebSocketServer` with `noServer: true` to the same server via an `upgrade` handler restricted to `/live` [repo://server.ts#L20-L28, repo://server.ts#L114-L125, repo://server.ts#L287-L290].
- In development the app installs Vite's middleware (`createViteServer({ server: { middlewareMode: true }, appType: "spa" })`); in production it serves `dist/` statically with an SPA fallback to `dist/index.html` [repo://server.ts#L273-L285].
- `package.json` scripts keep this shape: `dev` runs `tsx server.ts`, `build` bundles the Vite assets and `server.ts` into `dist/server.cjs`, and `start` runs that bundle [repo://package.json#L6-L11].

## Ownership boundaries

| Concern | Owner | Evidence |
|---------|-------|----------|
| Gemini text chat, TTS, Live session | `server.ts` via `@google/genai` | [repo://server.ts#L42-L112, repo://server.ts#L125-L272] |
| Mic capture, PCM conversion, scheduled playback | Browser React app | [repo://src/App.tsx#L36-L67, repo://src/App.tsx#L125-L232] |
| Avatar frame selection and monochrome UI | Browser React app | [repo://src/App.tsx#L10-L32, repo://src/App.tsx#L254-L292] |
| Secrets and runtime configuration | Server process / AI Studio | [repo://server.ts#L29-L40, repo://.env.example#L1-L9] |
| Dockerfiles, compose files, CI workflows, deploy manifests | Operator, deliberately not in this repo | [repo://AGENTS.md#L24-L34, repo://PROJECT-ROADMAP.md#L38-L45] |

The frontend reaches the server through exactly two public surfaces: `POST /api/chat` for typed messages with optional TTS audio, and `/live` for bidirectional voice streaming [repo://src/App.tsx#L493-L560, repo://src/App.tsx#L326-L390]. No database, queue, cache, or separate frontend service exists in the current architecture [repo://README.md#L55-L70].

## Persona and UI invariants

`FLO_SYSTEM_INSTRUCTION` fixes the assistant persona: warm, calm, concise, 1–3 spoken sentences by default, with no markdown clutter or robotic preambles when speaking aloud [repo://server.ts#L11-L19]. The UI keeps a pure white canvas, black-and-white pen-and-ink frames, mono captions, and only mic/chat controls; six flipbook frames (`base`, `talk_mid`, `talk_open`, `talk_o`, `listening`, `thinking`) live under `public/assets/aistudio/` [repo://src/App.tsx#L10-L32, repo://AGENTS.md#L24-L29]. These are scope-creep defenses: new visual themes, new service tiers, client-side API keys, and operator-owned deployment artifacts are out of scope for agent changes [repo://PROJECT-ROADMAP.md#L38-L60].

## Failure posture

Missing `GEMINI_API_KEY` throws `GEMINI_API_KEY is not configured in Settings > Secrets.` when a client is requested [repo://server.ts#L29-L40]. Chat handler errors return HTTP 500 with a message; TTS failure is non-fatal and logged as a fallback [repo://server.ts#L105-L112]. Live session errors, close events, WebSocket errors, and mic failures are surfaced to the browser through JSON messages or an error banner and tear down the live session [repo://server.ts#L159-L190, repo://src/App.tsx#L421-L479].

## Related pages

- [End-to-end request flows](request-flows.md)
- [Typed chat and TTS API](../backend/chat-api.md)
- [Gemini Live WebSocket relay](../backend/live-websocket.md)
- [Flo avatar stage and animation](../frontend/avatar-stage.md)
