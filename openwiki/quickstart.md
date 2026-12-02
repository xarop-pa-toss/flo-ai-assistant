---
type: quickstart
title: Flo AI Assistant quickstart
description: Task-routing map to the Flo AI Assistant evidence pages for architecture, voice/chat APIs, avatar and audio behavior, configuration, and build/run operations.
tags: [quickstart, routing, overview]
verified:
  - by: openwiki/0.9.0
    at: 2026-12-02T12:57:24.062Z
sources:
  - id: openwiki-source-8037e2358a2c4f9b2c722a11
    resource: repo://AGENTS.md
  - id: openwiki-source-e34613b7394725b70872f758
    resource: repo://PROJECT-ROADMAP.md
  - id: openwiki-source-23775c3de52f3ab95a13cb8b
    resource: repo://README.md
generated: { by: "pi", at: "2026-12-02T12:57:24.062Z" }
---

# Quickstart

Flo AI Assistant is a single-process React/Express/Gemini voice-and-chat app that also serves as an operator-owned DevOps learning reference [repo://AGENTS.md#L5-L13, repo://README.md#L1-L5]. Use the table below to jump to the evidence for a specific task.

| Task | Start here |
|------|------------|
| Understand system boundaries and deliberate omissions | [Architecture overview](architecture/overview.md) |
| Trace a voice or typed message end to end | [End-to-end request flows](architecture/request-flows.md) |
| Change typed chat, models, TTS, or error responses | [Typed chat and TTS API](backend/chat-api.md) |
| Change `/live` framing, session config, or lifecycle events | [Gemini Live WebSocket relay](backend/live-websocket.md) |
| Change mic capture, PCM conversion, or playback | [Browser audio pipeline](frontend/audio-pipeline.md) |
| Change frames, animation timing, or the monochrome UI | [Flo avatar stage and animation](frontend/avatar-stage.md) |
| Add or debug environment variables and secrets | [Configuration and secrets](configuration/environment.md) |
| Build, run, lint, or decide deployment scope | [Build and run](operations/build-and-run.md) |

## Before editing

Read `AGENTS.md` for hard rules and `PROJECT-ROADMAP.md` for phase status. Do not add Dockerfiles, compose files, CI workflows, or deploy manifests; those belong to the operator [repo://PROJECT-ROADMAP.md#L50-L54]. Keep Gemini credentials server-side and preserve the six-frame monochrome avatar [repo://AGENTS.md#L24-L31].

Wiki content is supporting evidence, not authority over current source. Verify important details against the cited files before making changes.

## Related pages

- [Architecture overview](architecture/overview.md)
- [Build and run](operations/build-and-run.md)
