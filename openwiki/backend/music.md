---
type: music
title: Music library and playback
description: How Flo indexes and serves the household library, streams the Navidrome collection through a signed proxy, groups internet radio sources, and stores per-user favourites and playback gain.
tags: [music, library, navidrome, subsonic, streaming, radio, somafm, favourites, playback]
verified:
  - by: openwiki/0.9.0
    at: 2026-12-11T01:27:05.040Z
sources:
  - id: openwiki-source-dfe0109689ace33adbf37a89
    resource: repo://internal/httpapi/auth_middleware.go
  - id: openwiki-source-83f47a2236834c8ce63b6bcb
    resource: repo://internal/httpapi/music_library.go
  - id: openwiki-source-890c40c6f300aa180226209a
    resource: repo://internal/httpapi/music_remote.go
  - id: openwiki-source-1b5179f092a72e649c9d8e42
    resource: repo://internal/httpapi/music.go
  - id: openwiki-source-f0d5fbdb35e4602ac2842bf9
    resource: repo://internal/httpapi/routes.go
  - id: openwiki-source-503297a6796b1d7701470657
    resource: repo://internal/music/index.go
  - id: openwiki-source-99e95287b01b264e9f52fa80
    resource: repo://internal/music/library.go
  - id: openwiki-source-97e726037890160820943c61
    resource: repo://internal/music/navidrome/client.go
  - id: openwiki-source-7290f6fa984fcad2da97a650
    resource: repo://internal/music/remote.go
  - id: openwiki-source-a4ad804654c860cb456e796c
    resource: repo://internal/music/token.go
  - id: openwiki-source-d61fb9a5a24e8bea35d5c6c3
    resource: repo://internal/store/sqlite.go
  - id: openwiki-source-65ff9740ab7fd0004971c556
    resource: repo://internal/tools/adapters/music/music.go
generated: { by: "pi", at: "2026-12-11T01:27:05.040Z" }
---

# Music library and playback

Music is one surface over three sources: files on the LXC disk, the household
Navidrome server, and internet radio. All three reach the browser through Flo,
never as raw upstream URLs, and local audio never carries a credential.

## Local library

`music.Scan` walks `FLO_MUSIC_DIR`, derives artist and album from the folder
layout, derives each track id as `hex(sha256(relative path))[:16]`, and builds an
immutable `Library` snapshot; `music.Index` swaps the snapshot atomically on a
reload, so a request never sees a half-scanned library
[repo://internal/music/library.go#L58-L110,
repo://internal/music/index.go#L22-L62]. Search folds case and accents over
title, artist, and album [repo://internal/music/library.go#L283-L328].

Uploads and deletes are owner-only and disabled entirely when the configured cap
is zero; the multipart envelope gets 1 KB of headroom so the file-size check
remains authoritative [repo://internal/httpapi/music_library.go#L81-L95,
repo://internal/httpapi/routes.go#L136-L140].

## Signed track URLs

`GET /api/music/track/:id?t=…` is reachable from an `audio.src` URL, which cannot
carry a custom header, so it validates the `flo_session` cookie and device
instead of the usual session header
[repo://internal/httpapi/auth_middleware.go#L125-L131]. The `t` token is an HMAC
over track id, user id, device id, and expiry, so a copied URL cannot be replayed
for another track, member, or device; every mismatch returns the same error
[repo://internal/music/token.go#L49-L80].

`Library.Serve` sets `Accept-Ranges: bytes` and delegates to `http.ServeContent`,
so seeking works without buffering the file
[repo://internal/music/library.go#L329-L340].

## Navidrome (Subsonic)

`internal/music/navidrome` speaks the Subsonic API with a per-request salt and
`md5(password+salt)` token; the password itself never travels on the wire
[repo://internal/music/navidrome/client.go#L47-L80,
repo://internal/music/navidrome/client.go#L167-L178]. It exposes
`Search(query, limit)` and `Stream(id, rangeHeader)`, the latter returning the
upstream body for range forwarding
[repo://internal/music/navidrome/client.go#L86-L146].

Remote tracks are addressed as `navidrome:<songId>`, a prefix that keeps local
and remote ids unambiguous under one signed-token scheme
[repo://internal/music/remote.go#L1-L25]. `GET /api/music/remote/:id?t=…`
verifies the token against the session, forwards `Range`, copies only the
seek-relevant upstream headers, answers `private, no-store`, and streams the body
[repo://internal/httpapi/music_remote.go#L12-L70]. The response middleware does
not buffer this route, so audio is never held in memory
[repo://internal/httpapi/routes.go#L292-L305].

## Radio sources

`GET /api/music/sources` returns groups, never URLs: `radio-pt` merges the
configured `FLO_MUSIC_SOURCES` with the live Portuguese catalogue (live sources
win by id), `somafm` lists SomaFM station views, and `library` stays empty because
tracks are served by the library endpoint. When Navidrome is configured the
remote library appears as a marker with no URL
[repo://internal/httpapi/music.go#L56-L105].

Stream URLs live only inside a tool result's detail, resolved server-side at play
time, so browsing radio never hands the browser a third-party stream address
[repo://internal/tools/adapters/music/music.go#L321-L330].

## Playback state

Playback is per member. `music.play` returns either `kind:"track"` with a signed
URL or `kind:"stream"` for radio, plus the member's current gain; `music.stop`
clears it; `music.set_gain` writes the percent to `user_music_gain`, validated
rather than clamped so a bad client cannot silently become a valid volume
[repo://internal/httpapi/music.go#L110-L130,
repo://internal/tools/adapters/music/music.go#L802-L820,
repo://internal/store/sqlite.go#L161-L172].

`music.favourite`/`music.unfavourite` write `user_music_favourites` and
`music.favourites` reads them back; ids are source-qualified so a local track, a
Navidrome song, and a station never collide. `music.now_playing` fills the
SomaFM now-playing line when the active source is a SomaFM station
[repo://internal/store/sqlite.go#L161-L166,
repo://internal/tools/adapters/music/find.go#L20-L21,
repo://internal/tools/adapters/music/nowplaying.go#L18-L20].

## Related pages

- [Frontend audio pipeline](../frontend/audio-pipeline.md)
- [Request flows](../architecture/request-flows.md)
- [Auth, policy, and tools](auth-and-tools.md)
