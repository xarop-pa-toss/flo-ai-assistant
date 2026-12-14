# Music: stations by category and a library that knows artists and albums

Status: implemented 2026-12-09. Supersedes the flat sources list in the music
drawer and the flat file library.

## Purpose

The drawer grew past one list. The household thinks in three places — Portuguese
radio, SomaFM, its own files — and its own files are organised the way an old MP3
player organised them: artist directory, album directory, tracks. Flo must be
able to answer "toca Limp Bizkit" by asking which album, not by guessing, and the
answer must work the same when spoken as when typed.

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
4. **The library is a directory tree.** `artists/<artist>/<album>/<file>`.
   Existing flat files keep working as artist `Sem artista`, album `Sem álbum`.
   No tag parsing: the directory is the metadata, which is what a file dropped
   over SMB actually has.
5. **Uploads ask for artist and album.** Two text fields plus the file. Values
   are sanitised as a single path element (no separators, no `..`, no NUL) and
   `Sem artista`/`Sem álbum` fill in when empty. Never overwrite; `song.mp3`
   then `song-2.mp3`.
6. **Ambiguity is a question, not a guess.** `music.play` with an artist that has
   several albums returns `status: "needs_choice"` with the album names and a
   pt-PT spoken summary that asks which one; the model asks, the user answers,
   and the second call carries the album. An unknown album is `ok:false` listing
   the albums that do exist. This is the voice and typed behaviour at once,
   because both paths share the same adapter.
7. **Categories are collapsible, and remember where the sound is.** The section
   holding the currently playing source opens by default; the others start
   collapsed. The "a tocar" block stays open.
8. **One search box filters both station networks (2026-12-14).** It replaces
   the earlier "the chat is the search box" stance: 51 SomaFM channels plus the
   Rádio PT list is past what a collapsible list can carry. Matching is fuzzy
   on the station label only — case- and accent-folded, every whitespace token
   either a substring or a subsequence ("renascenca", "grvsld"). While a query
   is active the library section is hidden, categories with a hit open
   regardless of earlier collapse clicks, and empty categories are dropped
   instead of rendering an empty header. The pure matcher and filter live in
   `src/components/musicPanelSections.ts` so they stay node-testable.

## Contract

`GET /api/music/sources`

```json
{"groups": [
  {"id": "radio-pt", "label": "RÁDIO PT", "sources": [{"id": "radio-pt-antena-3", "label": "Antena 3"}]},
  {"id": "somafm", "label": "SOMA FM", "sources": [{"id": "somafm-groovesalad", "label": "Groove Salad"}]},
  {"id": "library", "label": "BIBLIOTECA", "sources": []}
]}
```

`GET /api/music/library`

```json
{"total": 3, "uploadMaxBytes": 209715200, "canManage": true,
 "artists": [{"name": "Limp Bizkit", "albums": [
   {"name": "Chocolate Starfish", "tracks": [
     {"id": "…", "title": "Hot Dog", "artist": "Limp Bizkit", "album": "Chocolate Starfish", "sizeBytes": 1234}]}]}]}
```

`POST /api/music/library` — multipart: `file`, optional `artist`, optional `album`.
`DELETE /api/music/library/{id}` — unchanged; prunes an empty album/artist directory.

`music.play` arguments: `query?`, `artist?`, `album?`, `track?`, `source?`,
`favourites?`. Result detail when the answer is "which album":

```json
{"status": "needs_choice", "kind": "album", "artist": "Limp Bizkit",
 "options": ["Chocolate Starfish", "Significant Other"]}
```

## Failure modes considered

- Radio-browser down or slow: the snapshot serves, the refresh retries on the
  next tick; a station with a dead stream is the browser's problem, not ours.
- Artist or album name that tries to escape the library root: rejected as a path
  element, so a delete can never reach outside the library.
- Two albums with the same name under one artist: they collapse into one row,
  because the tree is keyed by name; the operator can rename the directory.
- A library file whose extension the browser cannot play: it still lists, and
  playing it reports the usual tool error.

## Non-goals

- No tag parsing, no cover art, no transcoding, no playlists.
- No search over the library tree, no station search by genre or country: the
  drawer box searches station labels only.
