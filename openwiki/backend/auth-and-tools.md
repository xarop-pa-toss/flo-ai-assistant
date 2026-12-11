---
type: auth-and-tools
title: Auth, policy, and tools
description: How identity becomes authority — PIN login, device-bound sessions, owner/guest gating — and how that authority reaches one tool registry with destructive confirmation and typed-only writes.
tags: [auth, session, identity, policy, tools, registry, confirmation, mcp, grants]
verified:
  - by: openwiki/0.9.0
    at: 2026-12-11T01:27:05.040Z
sources:
  - id: openwiki-source-8bfd0d009bc6d0f01c1f78b3
    resource: repo://internal/auth/session.go
  - id: openwiki-source-dfe0109689ace33adbf37a89
    resource: repo://internal/httpapi/auth_middleware.go
  - id: openwiki-source-575e43324de435336c74a56a
    resource: repo://internal/httpapi/chat_tools.go
  - id: openwiki-source-03689aa098d9bd4e028d66d6
    resource: repo://internal/httpapi/mcp.go
  - id: openwiki-source-e7be6b021e481f36a87febe9
    resource: repo://internal/mcp/service.go
  - id: openwiki-source-c22e431478deec37f59fd75f
    resource: repo://internal/mcp/vault.go
  - id: openwiki-source-d61fb9a5a24e8bea35d5c6c3
    resource: repo://internal/store/sqlite.go
  - id: openwiki-source-f9bdba0e79e9a575029dfa4e
    resource: repo://internal/tools/adapters/soulbeet/reads.go
  - id: openwiki-source-3578ef1542f4bbb695d0a26e
    resource: repo://internal/tools/adapters/soulbeet/soulbeet.go
  - id: openwiki-source-eb2126d62e6116f96478f567
    resource: repo://internal/tools/adapters/soulbeet/writes.go
  - id: openwiki-source-1c3f5d79cf8c71cf39fede7e
    resource: repo://internal/tools/confirmation.go
  - id: openwiki-source-e94df88de88e08575eeed5dd
    resource: repo://internal/tools/registry.go
  - id: openwiki-source-69ad41c660baf0f46841917d
    resource: repo://internal/tools/tool.go
generated: { by: "pi", at: "2026-12-11T01:27:05.040Z" }
---

# Auth, policy, and tools

Flo has exactly one authorization input: a session created by PIN or phone
approval and bound to a device. Recognition is never authorization
[repo://internal/auth/session.go#L22-L45]. The household admin capability is a
separate authority laid out on [the admin console page](admin.md); this page
covers identity, tool policy, and the confirmation gate.

## Sessions and gates

`auth.AuthSession` carries the user id, role, device id, mode, session expiry,
and the private-authorization timestamp. `AllowsAt` admits only owner and wife
roles; a private action additionally needs an authorization timestamp that is
neither zero nor in the future and a session that has not expired
[repo://internal/auth/session.go#L53-L63]. `CanResume` only reuses a session when
the same recognized person addresses Flo [repo://internal/auth/session.go#L65-L72].

The HTTP chain is explicit:

1. `RequireSession` loads the cookie, refuses a mismatched device with
   `401 device_mismatch`, and attaches the session; missing or expired sessions
   get `401 unauthenticated` [repo://internal/httpapi/auth_middleware.go#L32-L55,
   repo://internal/httpapi/auth_middleware.go#L129-L174].
2. `RequireMember` rejects guests from private history
   [repo://internal/httpapi/auth_middleware.go#L57-L69].
3. `RequireOwner` rejects every non-owner role
   [repo://internal/httpapi/auth_middleware.go#L72-L87].
4. `RequireElevation` rejects an owner who has not re-entered the PIN within the
   configured TTL [repo://internal/httpapi/auth_middleware.go#L89-L107].

Guests are unrecognized people sharing the device: same wake word and chat
surface, limited tools, no private history, no credentials. Their session has an
empty user id, so confirmation binding falls back to the device id
[repo://internal/tools/confirmation.go#L261-L271].

## One tool contract

Every tool implements `Tool[I]` with input validation and returns a `ToolResult`
carrying `requestId`, `tool`, a short `spoken` summary, readable `detail`, and an
optional typed `error` or `confirmation`
[repo://internal/tools/tool.go#L11-L40]. Adapters return readable detail and a
spoken summary; the model-facing payload is trimmed separately so a card's
`playUrl` never becomes a model token
[repo://internal/httpapi/chat_tools.go#L179-L196].

A `Spec` decides who may use a tool and how:

- `OwnerOnly` — absent for wife and guest.
- `Destructive` — a write that must pass the confirmation gate.
- `NeedsConfirmation` — `Destructive`, or a read whose only useful destination is
  invalid in the current context (playback URLs).
- `TypedOnly` — never advertised on `/live`, even when harmless.

`registry.ToolSpecs(actor)` filters for the model; `LiveDeclarations(actor)`
filters again and additionally drops destructive-tool confirmations and
input-dependent confirmations, because the voice surface has no approval UI
[repo://internal/tools/registry.go#L136-L217]. The same `Invoke` runs a call for
both paths, and role gating happens there as well as in the filters
[repo://internal/tools/registry.go#L219-L286].

## Confirmation gate

`tools.Manager` is an in-memory, single-use store bound to the approving actor:
member by user id, guest by device id. Pending calls live five minutes, the
store holds at most 100, one actor can hold at most 10, the copied input is
capped at 4 KB, and the approved run has a 30-second timeout
[repo://internal/tools/confirmation.go#L18-L58,
repo://internal/tools/confirmation.go#L99-L127,
repo://internal/tools/confirmation.go#L149-L171].

`Approve` removes the call before executing it, so a double click cannot run a
`POST` twice; a missing, expired, or differently-bound request returns the same
`confirmation_not_found`, which keeps the store from leaking which case applied.
`Cancel` never runs tool code [repo://internal/tools/confirmation.go#L173-L193].
The executable closure is unexported, so nothing outside the manager can run a
pending call [repo://internal/tools/confirmation.go#L29-L31].

## Soulbeet MCP grants

The Soulbeet link is an OAuth 2.1 flow with dynamic client registration and
PKCE. The access token, refresh token, and in-flight PKCE verifier are sealed
with the deployment data key before they reach SQLite, so the store only holds
ciphertext [repo://internal/mcp/vault.go#L10-L51,
repo://internal/store/sqlite.go#L179-L205].

- `POST /api/mcp/connect` is owner-only and elevation-gated, returns the
  authorization URL, and records a single-use pending flight keyed by the
  callback state [repo://internal/httpapi/mcp.go#L46-L71,
  repo://internal/mcp/service.go#L108-L149].
- `GET /api/mcp/status` reports endpoint, scope, expiry, and the last error only;
  no token material ever leaves the server [repo://internal/mcp/service.go#L75-L90,
  repo://internal/httpapi/mcp.go#L23-L44].
- `Service.Call` serializes per user, refreshes the access token inside a
  one-minute window, and retries once on a 401
  [repo://internal/mcp/service.go#L209-L260].

## Soulbeet tool set

Eight library reads: `soulbeet.status`, `.search`, `.playlists`, `.stats`,
`.find`, `.album`, `.browse`, `.playlist`, `.starred`, `.history` — the first
three are offered to any authorized member, the library reads are owner-only
[repo://internal/tools/adapters/soulbeet/soulbeet.go#L20-L30,
repo://internal/tools/adapters/soulbeet/reads.go#L24-L32].

Three writes: `soulbeet.acquire` (destructive, so it confirms before any
download), `soulbeet.playlist.create`, and `soulbeet.playlist.add` (both
`TypedOnly`, so the voice surface never offers a playlist commit)
[repo://internal/tools/adapters/soulbeet/writes.go#L20-L75]. The playlist tools
take song ids that `soulbeet.search`, `.find`, or `.starred` returned, which is
why the voice path is not exposed for them.

## Related pages

- [Admin console](admin.md)
- [Request flows](../architecture/request-flows.md)
- [Chat API](chat-api.md)
- [Music library and playback](music.md)
