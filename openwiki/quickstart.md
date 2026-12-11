---
type: guide
title: Quickstart
description: What Flo is, how the Go backend and React PWA split, what the tool registry exposes, how the household appliance is deployed, and where to read next.
tags: [overview, orientation, monolith, tools, deployment, pwa]
verified:
  - by: openwiki/0.9.0
    at: 2026-12-11T01:27:05.040Z
sources:
  - id: openwiki-source-8037e2358a2c4f9b2c722a11
    resource: repo://AGENTS.md
  - id: openwiki-source-e201e686a785f09b6d899f0b
    resource: repo://compose.yaml
  - id: openwiki-source-23775c3de52f3ab95a13cb8b
    resource: repo://README.md
generated: { by: "pi", at: "2026-12-11T01:27:05.040Z" }
---

# Quickstart

Flo is a private, self-hosted, multi-user voice-and-chat appliance wrapped around
the monochrome illustrated avatar Flo: wake her, she listens and speaks, and each
household member gets their own conversation, tools, and private history. The
same repo doubles as a small, operable teaching example — one Dockerized app on a
Proxmox LXC, GitHub Actions CI, and ingress through the home's existing Caddy
[repo://AGENTS.md#L3-L13].

## Split

- **Frontend:** React 19 + TypeScript + Vite 6 + Tailwind 4, utility-only
  monochrome, packaged as a PWA for a Surface Pro 4 and Android phones; audio is
  16 kHz mic PCM in and 24 kHz playback out [repo://AGENTS.md#L30-L36].
- **Backend:** Go with Gin for REST and static serving, `gorilla/websocket` for
  `/live`, and CGO-backed `mattn/go-sqlite3` over one SQLite file; Node/Bun exists
  only in the frontend build stage [repo://AGENTS.md#L30-L38].
- **AI:** text chat and its tool loop run behind an `internal/llm` provider
  interface, so `FLO_AI_PROVIDER=opencode` moves just that path to an
  OpenAI-compatible endpoint while voice, TTS, grounded search, maps, and images
  stay on Gemini [repo://AGENTS.md#L34-L36].

## Tools

Six built-in REST adapters — `todo`, `calendar`, `music`, `search.web`,
`maps.search`, `images.generate` — sit behind a typed `Tool[In,Out]` contract and
the confirmation gate; destructive writes need an actor-bound approval, reads and
harmless writes do not, and voice only advertises tools that never need
confirmation [repo://AGENTS.md#L15-L26]. An owner can additionally link Soulbeet
through its OAuth 2.1 remote MCP endpoint, which contributes ten read tools and
three confirmed writes; guests never see a `soulbeet.*` declaration
[repo://README.md#L10-L12].

## Deployment shape

One app container, one SQLite volume, no second Caddy: the existing home Caddy
routes `flo.home` to `FLO_LXC_IP:3000`, and the trusted-proxy setting lets
per-IP limits see real client addresses [repo://compose.yaml#L1-L18]. Secrets —
Gemini or OpenCode keys, `FLO_DATA_KEY` — come from env and are never committed;
per-user tool credentials are encrypted at rest [repo://AGENTS.md#L15-L26].

## Where to go next

- [Architecture overview](architecture/overview.md) and
  [request flows](architecture/request-flows.md)
- [Chat and TTS API](backend/chat-api.md), [Live websocket](backend/live-websocket.md),
  [Auth, tools, and confirmation](backend/auth-and-tools.md)
- [Music library and playback](backend/music.md), [Admin and settings](backend/admin.md)
- [Configuration and environment](configuration/environment.md)
- [Frontend audio pipeline](frontend/audio-pipeline.md) and
  [avatar stage](frontend/avatar-stage.md)
- [Build, run, and operate](operations/build-and-run.md)
