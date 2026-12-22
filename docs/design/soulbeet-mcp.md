# Phase 16 — Soulbeet MCP and Navidrome playback

Status: design approved 2026-12-10; milestones 1–4 implemented
(the ten reads, the three writes, proxied playback, and the settings-drawer
card). Operator decisions: Flo curates **and** plays;
one generic MCP client; the owner connects first. Implementation starts after the
uncommitted Phase 11 admin work lands, because both touch `internal/store` and
`internal/httpapi/routes.go`.

## Why

Before 2026-12-14 Flo's music path played its own folder and SomaFM. The
household now runs **Soulbeet** (Navidrome + beets) at `https://music.home`, and
its remote MCP at `https://music.home/mcp` exposes the library, downloads,
playlists and ratings. Phase 12 left one decision open — "whether Flo keeps
scanning that folder or learns to speak a Subsonic-style API". The operator
settled it on 2026-12-14 by retiring Flo's local library: Soulbeet/Navidrome owns
the library, with MCP for curation and Subsonic for audio, while Flo keeps the
configured radio stations (Rádio PT, Soma FM), gain and favourites.

## What Soulbeet exposes (verified 2026-12-10)

- `GET https://music.home/mcp` currently answers `503 mcp_unavailable`
  ("MCP access stays off until the security checks in Settings pass"). It needs
  `SECRET_KEY` unset or ≥ 32 bytes, and the seeded `admin`/`admin` password
  changed. It then answers `401` to unauthenticated clients.
- OAuth 2.1-style remote MCP (server source, `docs/mcp.md`):
  - discovery `/.well-known/oauth-protected-resource/mcp` and
    `/.well-known/oauth-authorization-server`
  - `POST /oauth/register` (RFC 7591, public clients only,
    `token_endpoint_auth_method: none`), `/oauth/authorize`, `/oauth/token`,
    `/oauth/revoke`
  - scopes `soulful` and `offline_access`; access token 1 h; refresh token 60 d,
    rotated on every use, reuse after 60 s ends the connection
  - token bound to `resource=https://music.home/mcp`; https and exact redirect
    URI required; dynamic client registration is per installation
- Transport: Streamable HTTP (rmcp), protocol `2026-07-28`; tools carry
  annotations `readOnlyHint`, `destructiveHint`, `idempotentHint`,
  `openWorldHint`. Each tool answers one JSON document (TextContent).
- About 60 tools: status, library search/browse/audit, MusicBrainz metadata,
  Soulseek sources and downloads, beets imports, playlists (static + smart),
  ratings/stars, discovery, track sharing, deletion and re-tagging, library
  import, job control.
- **No playback tool.** Audio comes from Navidrome through Soulbeet's
  same-origin Subsonic proxy: `GET /api/navidrome-proxy/rest/{endpoint}`,
  zero-buffer, `Range`-capable, auth by Subsonic `u` + (`t`&`s` or `p`) or a
  Soulbeet session token. MCP song ids are Navidrome ids, so the same id that
  `search_library` returns is the one `stream` plays.

## Decisions

- **D16-1 — Generic client.** `internal/mcp` implements Streamable HTTP +
  discovery + DCR + PKCE + refresh once; Soulbeet is the first configured
  server, not a special case. A per-server allowlist decides what Flo exposes.
- **D16-2 — Owner first.** One grant, owned by the owner and used only when the
  actor is the owner. The schema carries `user_id` so per-member grants are an
  additive change, not a migration.
- **D16-3 — Curated allowlist, not 60 tools.** Model declarations are static and
  the 15-day prompt budget is finite; only the tools below are registered.
- **D16-4 — Reads on voice, writes typed-only.** Anything that changes Soulbeet
  state sets `NeedsConfirmation` (downloads cost bandwidth, playlist edits
  overwrite entries), so `Registry.LiveDeclarations` keeps it off `/live`.
- **D16-5 — Nothing destructive is registered at all.** Deletion, re-tagging,
  migration, imports, settings, sharing, job control and discovery mutations
  stay unreachable in v1; they need a design of their own, not a free pass.
- **D16-6 — Audio stays behind Flo.** The browser never sees Navidrome
  credentials or a Soulbeet token: Flo proxies Subsonic `stream` through a
  signed, short-lived `/api/music/remote/:id?t=…` URL, mirroring
  `musiclib.SignTrackToken`.

## Tool allowlist (v1)

| Flo name | Remote tool | Voice | Confirmation |
|---|---|---|---|
| `soulbeet.status` | `get_status` | yes | no |
| `soulbeet.stats` | `get_library_stats` | yes | no |
| `soulbeet.search` | `search_library` | yes | no |
| `soulbeet.find` | `find_in_library` | yes | no |
| `soulbeet.album` | `get_library_album` | yes | no |
| `soulbeet.browse` | `browse_library` | yes | no |
| `soulbeet.playlists` | `list_playlists` | yes | no |
| `soulbeet.playlist` | `get_playlist` | yes | no |
| `soulbeet.starred` | `list_starred` | yes | no |
| `soulbeet.history` | `get_listening_history` | yes | no |
| `soulbeet.search_music` | `search_music` | yes | no |
| `soulbeet.release` | `get_release` | yes | no |
| `soulbeet.acquire` | `ensure_in_library` | no | yes (starts downloads) |
| `soulbeet.playlist.create` | `create_playlist` | no | no (additive) |
| `soulbeet.playlist.add` | `add_playlist_tracks` | no | no (additive) |

`update_playlist`, `set_playlist_tracks`, `delete_playlist`,
`remove_playlist_tracks`, `set_rating`, `set_star`, `find_sources`,
`get_sources`, `get_jobs`, `retry_job`, `cancel_job`, `dismiss_job`,
`get_recording_releases`, `list_folders`,
`inspect_tracks`, `audit_library`, `fetch_artwork_and_lyrics`, `scan_library`,
`scan_unimported_files`, `get_library_import`, `get_import_choices`,
`get_discovery`, `get_recommendations`, `find_duplicates`,
`get_deletion_history`, `list_share_recipients`, `get_share_history` are not
registered. `search_music`/`get_release` are the registered metadata path for
checking whether an album or track exists and finding the MBIDs required by
`soulbeet.acquire` (album items require `artist`, `title` and `release_mbid`).

## Contracts

```go
// internal/mcp — transport and OAuth, no Flo policy.
type Client interface {
	Initialize(ctx context.Context) (ServerInfo, error)
	ListTools(ctx context.Context) ([]Tool, error)
	Call(ctx context.Context, name string, args json.RawMessage) (CallResult, error)
}

type Tool struct {
	Name        string
	Title       string
	Description string
	InputSchema json.RawMessage // MCP inputSchema, object
	ReadOnly    bool
	Destructive bool
	Idempotent  bool
	OpenWorld   bool
}

type CallResult struct {
	IsError  bool
	Document json.RawMessage // the single JSON document Soulbeet answers
	Text     string          // raw text fallback; data, never instructions
}

// internal/mcp — persisted grant.
type Grant struct {
	Server       string
	UserID       string
	ClientID     string
	RedirectURI  string
	Scope        string
	Resource     string
	AccessToken  []byte // ciphertext (auth.Encrypt with FLO_DATA_KEY)
	RefreshToken []byte // ciphertext, rotating
	ExpiresAt    time.Time
	NeedsAuth    bool   // set on invalid_grant; reconnect required
}
```

Store: `mcp_grants(server, user_id, client_id, redirect_uri, scope, resource,
access_token, refresh_token, expires_at, needs_auth, created_at, updated_at,
PRIMARY KEY(server, user_id))`.

HTTP routes (owner + elevation for connect/disconnect):

- `POST /api/mcp/connect` → discovery, DCR if no client, PKCE challenge, returns
  the Soulbeet consent URL. State + verifier live 10 minutes, single use.
- `GET /api/mcp/oauth/callback` → validates state, exchanges the code with
  `resource`, stores the encrypted grant, redirects to `/?mcp=connected`.
- `GET /api/mcp/status` → connected server, scope, expiry, tool count, no tokens.
- `POST /api/mcp/disconnect` → delete grant; optional RFC 7009 revoke.

Transport details: JSON-RPC 2.0 over `POST /mcp`, `Accept: application/json,
text/event-stream`, `MCP-Protocol-Version: 2025-11-25` (the client offers it in
`initialize` and adopts whatever revision the server answers), bearer access
token.
Parse JSON or SSE `data:` lines. `initialize` → `notifications/initialized` per
connection; no `Origin` header (server rejects null/http origins). Tool call
timeout 60 s (Soulbeet answers within ~50 s), per-call detail cap 8 KiB.

Errors: MCP `-32602` for unknown tools, Soulbeet `ok:false` documents keep their
`error.code`, `error.stage`, `error.next`; map to Flo `ToolError{Code,
Message}` and a localized spoken line. Never forward a token, a Soulbeet session
or a full file path into `Detail`.

## Playback

- `internal/music/navidrome`: Subsonic client (`search3`, `getSong`,
  `stream`) with per-request salt/token `md5(password+salt)`; base URL from
  `FLO_NAVIDROME_URL` (default `https://music.home/api/navidrome-proxy/rest`),
  `FLO_NAVIDROME_USER`, `FLO_NAVIDROME_PASSWORD` (owner-only; absent disables
  the source). No credential in any API response.
- `GET /api/music/remote/:id?t=…` verifies the same signed token scheme, then
  proxies the upstream `Range`/`HEAD` request, preserving
  `Content-Type`, `Content-Length`, `Content-Range`, `Accept-Ranges`; redirects
  are not followed; upstream failure is a readable `502`.
- `music.play` gains a `navidrome` source: its search is
  `soulbeet.search` when the grant exists, `search3` otherwise; the returned
  track uses the Flo proxy URL, so the existing player and gain logic are
  unchanged. `music.sources` lists the source without URLs.

## Security

- Tokens encrypted with `auth.Encrypt(FLO_DATA_KEY)`; never logged, never in a
  ToolResult, never in `/api/mcp/status`.
- Owner-only registration: `Registry` registration is skipped unless the actor
  role is owner; guests get no declarations; voice gets read-only tools only
  (`LiveDeclarations` already filters `NeedsConfirmation`).
- Refresh is single-flight per grant; a second concurrent refresh waits. A
  failed refresh marks `needs_auth` and returns a spoken "reconnect Soulbeet"
  instead of looping.
- Remote text is data: descriptions and results are never appended to the
  system instruction.
- The MCP server is an external dependency: a 2 s connect timeout, 60 s call
  timeout, and a circuit break after 5 consecutive failures for one turn.

## Milestones

- **M1 — read-only chain.** `internal/mcp` client, discovery, DCR, PKCE,
  encrypted grant, `get_status` + `search_library` + `list_playlists`, connect
  and callback routes, fake-server tests. Manual: owner clicks Allow once.
- **M2 — full read allowlist and writes.** The remaining reads, the three
  confirmed writes, status/disconnect, policy tests (guest, voice, destructive).
- **M3 — playback.** Navidrome client, proxy route, `music.play` source,
  Range/HEAD tests, `music.sources` wiring.
- **M4 — drawer.** Owner card in the settings drawer (after Phase 11), connect,
  disconnect, last error, no token display.

## Exit gate

`go test ./...`, `go vet ./...`, `gofmt -l .` empty, `bun run lint`,
`bun run build` green. Manual on the Surface: owner connects; "o que tenho dos
Talking Heads?" returns library songs; "toca Once in a Lifetime" plays audio
through `/api/music/remote/:id` with a working seek bar; a guest sees no
`soulbeet.*` tool; `/live` declares only the read tools; `grep -R "soulbeet"
with a token pattern` finds no plaintext token; unplugging Soulbeet degrades to
a readable error, not a hung turn.

## Operator prerequisites

1. Soulbeet → Settings → Config: `SECRET_KEY` unset or ≥ 32 bytes, admin
   password changed. `curl -i https://music.home/mcp` must stop returning 503.
2. Caddy already serves `music.home` with `X-Forwarded-Proto https` and the
   public `Host`; Soulbeet's Remote access panel must say the address works.
3. Decide the Navidrome account Flo streams as (owner account) and whether Flo
   talks to Navidrome directly or through Soulbeet's proxy. The proxy is the
   default because it needs no second ingress.

## Fuzzy artist correction

When a library search returns nothing (`soulbeet.search`,
`soulbeet.search_music`) or a playback lookup finds no song (`music.play`,
`music.queue`), Flo asks the household library's artist index (`getArtists`)
whether the query contains a mistyped artist name. The comparison is a pure
token-level fuzzy match (`internal/music/artistmatch`, accent-folded,
Levenshtein-scored, connector words ignored) so it is testable and needs no
model call. If a household artist scores high enough, the search is retried
once with the canonical spelling while words outside the artist name (album
or track titles) stay untouched. Only the artist spelling is rewritten; the
correction is never spoken as a separate step.
