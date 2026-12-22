# Music: stations by category and the hosted household library

Status: implemented 2026-12-09; revised 2026-12-14 — Flo's local filesystem
library was retired, and Soulbeet/Navidrome owns the household library.

## Purpose

The drawer once grew past one list, so the household thinks in three places —
Portuguese radio, SomaFM, its own files. The operator retired the local files
on 2026-12-14: the library now lives in Soulbeet/Navidrome, curated over MCP and
streamed through Flo's signed `/api/music/remote/:id` proxy. The drawer presents
the two station networks, RÁDIO PT and SOMA FM, and Flo must still be able to
answer "toca ..." the same way when spoken as when typed.

## Decisions

1. **RÁDIO PT is a curated allowlist, not a country dump.** The catalogue comes
   from `radio-browser.info` (`countrycode=PT`, `hidebroken=true`), but only the
   stations named in `FLO_RADIO_PT_STATIONS` are shown. Default list: Antena 3,
   M80, Rádio Radar, Antena 1, Renascença, Mega Hits. Rádio Comercial and RFM are
   deliberately excluded by the operator. Resolution is case- and accent-
   insensitive name matching; a name that is not in the catalogue simply does not
   appear, and that is not an error.
2. **The catalogue is a cached snapshot, like SomaFM.** Background refresh
   (`FLO_RADIO_PT_REFRESH`, default 12h), the last good snapshot is always
   served, a failed refresh never fails startup, and the cache lives beside
   SQLite.
3. **Stream URLs never leave the server.** `/api/music/sources` returns ids,
   labels and groups only, exactly as before.
4. **No local library.** Flo no longer scans, indexes, uploads, or deletes local
   audio files, and has no local scan, upload, delete or endpoint surface.
   Soulbeet/Navidrome is the library: curation runs through the allowlisted
   `soulbeet.*` MCP tools and playback streams through the signed
   `/api/music/remote/:id` proxy. When remote credentials are configured,
   `/api/music/sources` also reports the library as
   `{"remote":{"id":"navidrome","label":"BIBLIOTECA DE CASA"}}` and
   `music.play` accepts `{"source":"navidrome"}` or a `song_id` from a Soulbeet
   lookup.
5. **Categories are collapsible, and remember where the sound is.** The section
   holding the currently playing station opens by default; the other starts
   collapsed. The "a tocar" block stays open.
6. **One search box filters both station networks (2026-12-14).** It replaces
   the earlier "the chat is the search box" stance: 51 SomaFM channels plus the
   Rádio PT list is past what a collapsible list can carry. Matching is fuzzy
   on the station label only — case- and accent-folded, every whitespace token
   either a substring or a subsequence ("renascenca", "grvsld"). While a query
   is active, categories with a hit open regardless of earlier collapse clicks,
   and empty categories are dropped instead of rendering an empty header. The
   pure matcher and filter live in `src/components/musicPanelSections.ts` so
   they stay node-testable.

## Contract

`GET /api/music/sources`

```json
{"remote": {"id": "navidrome", "label": "BIBLIOTECA DE CASA"},
 "groups": [
  {"id": "radio-pt", "label": "RÁDIO PT", "sources": [{"id": "radio-pt-antena-3", "label": "Antena 3"}]},
  {"id": "somafm", "label": "SOMA FM", "sources": [{"id": "somafm-groovesalad", "label": "Groove Salad"}]}
]}
```

`remote` is `null` when Navidrome credentials are not configured.

`music.play` arguments: `query?`, `source?`, `favourites?`, `song_id?`, `album_id?`;
`music.queue` takes `song_id?` or `query?` and appends one track to the browser
queue without interrupting playback. Remote titles that match several songs in
`music.play` return `needs_choice` with the options:

```json
{"status": "needs_choice", "kind": "track", "options": ["Once in a Lifetime — Talking Heads"]}
```

## Failure modes considered

- Radio-browser down or slow: the snapshot serves, the refresh retries on the
  next tick; a station with a dead stream is the browser's problem, not ours.
- Soulbeet/Navidrome down or unconfigured: `music.play` reports
  `remote_unavailable` or `remote_error` instead of pretending the track is
  missing; stations keep working.
- A remote track the browser cannot stream: the signed proxy returns the usual
  error and playback reports it.

## Non-goals

- No local file scanning, upload, delete, tag parsing, cover art, transcoding,
  or playlists in Flo; Soulbeet/Navidrome owns those concerns.
- No station search by genre or country: the drawer box searches station labels
  only.
