# Files

- [Admin console](admin.md)
- [Auth, policy, and tools](auth-and-tools.md) - How identity becomes authority — PIN login, device-bound sessions, owner/guest gating — and how that authority reaches one tool registry with destructive confirmation and typed-only writes.
- [Chat API](chat-api.md) - The POST /api/chat contract — body validation, per-actor provider and model resolution, tool projection with the confirmation gate, NDJSON reply/audio/done streaming, typed errors, and telemetry.
- [Live voice websocket](live-websocket.md) - The GET /live contract — first-frame auth handshake, Gemini Live session setup, PCM audio and transcript frames, live-safe tool declarations with the toolCall loop, keepalive and session revalidation, and shutdown ordering.
- [Music library and playback](music.md) - How Flo indexes and serves the household library, streams the Navidrome collection through a signed proxy, groups internet radio sources, and stores per-user favourites and playback gain.
