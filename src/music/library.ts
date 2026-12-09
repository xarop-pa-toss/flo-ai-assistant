/**
 * Pure helpers for the expandable music library panel.
 *
 * The server owns the library (`GET /api/music/library`), so everything here is
 * total: a malformed size, an unknown extension or an absent page degrades to a
 * quiet caption instead of throwing. Nothing in this module touches React, the
 * network or the audio element, which keeps the panel's decisions testable in
 * the node environment.
 */

import type {
  MusicAlbum,
  MusicArtist,
  MusicFavourite,
  MusicLibraryPage,
  MusicTrackRow,
} from "../api/client";

/** Upload extensions the backend accepts; `audio/*` is hinted but not trusted. */
const AUDIO_EXTENSIONS = [
  ".mp3",
  ".m4a",
  ".aac",
  ".ogg",
  ".oga",
  ".opus",
  ".flac",
  ".wav",
] as const;

const BYTES_PER_KB = 1_000;
const BYTES_PER_MB = 1_000_000;

/** European Portuguese decimals use a comma: `4,2 MB`, never `4.2 MB`. */
function withComma(value: string): string {
  return value.replace(".", ",");
}

/**
 * Human size for a row caption. Whole bytes below 1 kB, whole kB below 1 MB and
 * one decimal (comma separated) above it: `812 B`, `132 KB`, `4,2 MB`.
 */
export function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) {
    return "0 B";
  }
  if (bytes < BYTES_PER_KB) {
    return `${Math.round(bytes)} B`;
  }
  if (bytes < BYTES_PER_MB) {
    return `${Math.round(bytes / BYTES_PER_KB)} KB`;
  }
  return `${withComma((bytes / BYTES_PER_MB).toFixed(1))} MB`;
}

/**
 * Every track in the library tree, in server order. The strip renders one flat
 * list, and the panel still needs a count that matches `total` when no tree is
 * on screen yet.
 */
export function flattenLibraryTracks(
  page: MusicLibraryPage | null
): MusicTrackRow[] {
  if (!page) {
    return [];
  }
  const rows: MusicTrackRow[] = [];
  for (const artist of page.artists) {
    for (const album of artist.albums) {
      rows.push(...album.tracks);
    }
  }
  return rows;
}

function sameTrack(a: MusicTrackRow, b: MusicTrackRow): boolean {
  return (
    a.title === b.title &&
    a.artist === b.artist &&
    a.sizeBytes === b.sizeBytes
  );
}

/**
 * Fold a server page into the rows already on screen.
 *
 * The page is authoritative: its order is kept, a row repeated in the page is
 * kept once, and a row the server no longer returns disappears (important after
 * a delete). A row whose values did not change keeps its previous object so the
 * list does not re-render rows that are byte-identical.
 */
export function mergeLibraryPage(
  prev: MusicTrackRow[],
  next: MusicLibraryPage
): MusicTrackRow[] {
  const previous = new Map(prev.map((row) => [row.id, row]));
  const seen = new Set<string>();
  const rows: MusicTrackRow[] = [];
  for (const row of flattenLibraryTracks(next)) {
    if (seen.has(row.id)) {
      continue;
    }
    seen.add(row.id);
    const old = previous.get(row.id);
    rows.push(old && sameTrack(old, row) ? old : row);
  }
  return rows;
}

/** Drop one row without touching the others; order is preserved. */
export function removeTrackRow(
  rows: MusicTrackRow[],
  id: string
): MusicTrackRow[] {
  return rows.filter((row) => row.id !== id);
}

/**
 * Remove one track from the artist → album tree and recount the page. An album
 * or artist left without tracks disappears with it, so a delete cannot leave a
 * clickable empty branch behind. An unknown id returns the page unchanged.
 */
export function removeLibraryTrack(
  page: MusicLibraryPage,
  id: string
): MusicLibraryPage {
  let removed = false;

  const artists: MusicArtist[] = [];
  for (const artist of page.artists) {
    const albums: MusicAlbum[] = [];
    for (const album of artist.albums) {
      const tracks = album.tracks.filter((track) => track.id !== id);
      if (tracks.length === album.tracks.length) {
        albums.push(album);
        continue;
      }
      removed = true;
      if (tracks.length > 0) {
        albums.push({ ...album, tracks });
      }
    }
    if (albums.length > 0) {
      const unchanged =
        albums.length === artist.albums.length &&
        albums.every((album, index) => album === artist.albums[index]);
      artists.push(unchanged ? artist : { ...artist, albums });
    }
  }

  if (!removed) {
    return page;
  }
  return {
    ...page,
    artists,
    total: Math.max(0, page.total - 1),
  };
}

/**
 * Add the favourite when its source is absent, remove it when present. The
 * returned list is new so React sees the change; `fav` is the source of truth
 * for the label, because the server's label may have been refreshed.
 */
export function toggleFavourite(
  favourites: MusicFavourite[],
  fav: MusicFavourite
): MusicFavourite[] {
  const present = favourites.some((item) => item.source === fav.source);
  return present
    ? favourites.filter((item) => item.source !== fav.source)
    : [...favourites, fav];
}

function extensionOf(name: string): string {
  const trimmed = name.trim().toLowerCase();
  const dot = trimmed.lastIndexOf(".");
  return dot < 0 ? "" : trimmed.slice(dot);
}

/**
 * Gate a picked file before it is uploaded. Returns null when the file is
 * acceptable, otherwise the caption key the caller renders (`pt.music.*`).
 * The extension is checked before the size so a wrongly typed file gets the
 * more useful message even when uploads are disabled (`maxBytes` 0).
 */
export function acceptAudioFile(
  file: { name: string; size: number },
  maxBytes: number
): "bad_type" | "too_large" | null {
  const extension = extensionOf(file.name);
  if (!(AUDIO_EXTENSIONS as readonly string[]).includes(extension)) {
    return "bad_type";
  }
  if (file.size > maxBytes) {
    return "too_large";
  }
  return null;
}

/** Uploads are disabled when the server reports no positive cap. */
export function isAudioUploadReady(maxBytes: number): boolean {
  return Number.isFinite(maxBytes) && maxBytes > 0;
}
