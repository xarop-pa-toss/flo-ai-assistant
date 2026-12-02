---
type: configuration-reference
title: Configuration and secrets
description: Environment variables, AI Studio secret injection, and server-side key handling for Flo AI Assistant.
tags: [configuration, environment, secrets, gemini, ai-studio]
verified:
  - by: openwiki/0.9.0
    at: 2026-12-02T12:57:24.062Z
sources:
  - id: openwiki-source-5f5b95b3d6a215fa02ceb945
    resource: repo://.env.example
  - id: openwiki-source-8037e2358a2c4f9b2c722a11
    resource: repo://AGENTS.md
  - id: openwiki-source-001a022da8cc098df7fd3649
    resource: repo://metadata.json
  - id: openwiki-source-5b54a58d1b51cd490b0e7162
    resource: repo://package.json
  - id: openwiki-source-af559fee7f56cc7abf2bba79
    resource: repo://server.ts
  - id: openwiki-source-5e1b077422a94ae165e88e4e
    resource: repo://vite.config.ts
generated: { by: "pi", at: "2026-12-02T12:57:24.062Z" }
---

# Configuration and secrets

Configuration is entirely environment-based. `server.ts` loads `.env` through `dotenv.config()` at startup, and AI Studio injects secrets and runtime URLs so no client-side settings UI exists [repo://server.ts#L1-L9, repo://AGENTS.md#L22-L45].

## Variables

| Variable | Required | Consumer | Effect |
|----------|----------|----------|--------|
| `GEMINI_API_KEY` | Yes | `server.ts` | Server-side Gemini key for text, TTS, and Live calls |
| `APP_URL` | In AI Studio | Runtime host | Public applet URL for self-referential links and callbacks |
| `DISABLE_HMR` | No | `vite.config.ts` | `true` disables HMR and file watching |
| `NODE_ENV` | No | `server.ts` | `production` serves `dist/`; otherwise Vite middleware serves the app |

`.env.example` documents `GEMINI_API_KEY` and `APP_URL` with placeholder values and notes that AI Studio injects both at runtime [repo://.env.example#L1-L9, repo://README.md#L44-L52].

## GEMINI_API_KEY

`getAiClient()` reads `process.env.GEMINI_API_KEY`. When it is missing it throws exactly:

```text
GEMINI_API_KEY is not configured in Settings > Secrets.
```

The client is constructed with an `httpOptions.headers["User-Agent"]` value of `aistudio-build` [repo://server.ts#L26-L40]. The key is never sent to the browser: the Applets metadata declares `MAJOR_CAPABILITY_SERVER_SIDE_GEMINI_API`, AGENTS.md forbids client-side exposure, and the UI has no key entry control [repo://metadata.json#L5, repo://AGENTS.md#L28-L31, repo://AGENTS.md#L45-L45].

## AI Studio vs local development

- **AI Studio:** secrets are configured in the Secrets panel and injected as `GEMINI_API_KEY`; `APP_URL` is injected with the Cloud Run service URL [repo://.env.example#L1-L9].
- **Local:** copy `.env.example` to `.env`, set `GEMINI_API_KEY` (and `APP_URL` when self-hosting), then run `bun run dev` [repo://README.md#L22-L32].

## Dev-mode switches

`vite.config.ts` sets `hmr: process.env.DISABLE_HMR !== "true"` and `watch: process.env.DISABLE_HMR === "true" ? null : {}`. This avoids file-watcher flicker and CPU cost while agents edit files in AI Studio [repo://vite.config.ts#L13-L21].

`server.ts` chooses serving mode with `if (process.env.NODE_ENV !== "production")`: Vite middleware in development, `express.static(distPath)` plus SPA fallback in production. `bun run start` sets `NODE_ENV=production` [repo://server.ts#L273-L285, repo://package.json#L6-L11].

## Related pages

- [Build and run](../operations/build-and-run.md)
- [Typed chat and TTS API](../backend/chat-api.md)
- [Architecture overview](../architecture/overview.md)
