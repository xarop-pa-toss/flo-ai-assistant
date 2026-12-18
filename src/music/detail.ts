/**
 * Readers for the opaque `detail` field of the music tools.
 *
 * The server owns these shapes (`internal/tools/adapters/music`), so every
 * reader is defensive: an absent or renamed field yields an empty value
 * instead of throwing, and a component can always fall back to the spoken
 * summary. `readMusicPlayDetail` lives with the player because it is the only
 * shape the audio element needs.
 */

/**
 * Add a favourite when its source is absent, remove it when present. The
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

import type { MusicFavourite } from "../api/client";

export interface MusicListItem {
  id: string;
  label: string;
  genre?: string;
  mood?: string;
  why?: string;
}

export interface MusicPlayed {
  title: string;
  artist: string;
  album: string;
}

export interface MusicNowPlayingDetail {
  source: { id: string; label: string } | null;
  now: MusicPlayed | null;
  recent: MusicPlayed[];
  unsupported: boolean;
}

/** One compact line of a Soulbeet result; the full catalogue document stays
 *  off the transcript. */
export interface SoulbeetSummaryRow {
  label: string;
  meta?: string;
}

function asRecord(value: unknown): Record<string, unknown> | null {
  return typeof value === "object" && value !== null
    ? (value as Record<string, unknown>)
    : null;
}

function asText(value: unknown): string {
  return typeof value === "string" ? value.trim() : "";
}

function readListItem(value: unknown): MusicListItem | null {
  const record = asRecord(value);
  if (!record) {
    return null;
  }
  const id = asText(record.id);
  const label = asText(record.label);
  if (!id || !label) {
    return null;
  }
  const item: MusicListItem = { id, label };
  const genre = asText(record.genre);
  const mood = asText(record.mood);
  const why = asText(record.why);
  if (genre) {
    item.genre = genre;
  }
  if (mood) {
    item.mood = mood;
  }
  if (why) {
    item.why = why;
  }
  return item;
}

/**
 * Read the playable rows of a music result. `music.find` uses `results`,
 * `music.favourites` uses `favourites` and `music.play` uses `alternatives`.
 * Returns null when the array is absent so the caller keeps the raw detail.
 */
export function readMusicList(
  detail: unknown,
  key: "results" | "favourites" | "alternatives"
): MusicListItem[] | null {
  const record = asRecord(detail);
  const raw = record?.[key];
  if (!Array.isArray(raw)) {
    return null;
  }
  const items: MusicListItem[] = [];
  for (const entry of raw) {
    const item = readListItem(entry);
    if (item) {
      items.push(item);
    }
  }
  return items;
}

/**
 * A source reference. New servers send `{id,label}`; a bare string is kept as
 * a one-release fallback so a stale server cannot break the UI.
 */
function readSource(value: unknown): { id: string; label: string } | null {
  if (typeof value === "string") {
    const id = value.trim();
    return id ? { id, label: id } : null;
  }
  const record = asRecord(value);
  const id = asText(record?.id);
  if (!id) {
    return null;
  }
  return { id, label: asText(record?.label) || id };
}

function readPlayed(value: unknown): MusicPlayed {
  const record = asRecord(value);
  return {
    title: asText(record?.title),
    artist: asText(record?.artist),
    album: asText(record?.album),
  };
}

/** The `source` of a favourite/unfavourite result, when the server echoes it. */
export function readMusicFavouriteSource(
  detail: unknown
): { id: string; label: string } | null {
  const record = asRecord(detail);
  return readSource(record?.source);
}

/** The `gain` (fraction 0..1) of a `music.set_gain` result. */
export function readMusicGain(detail: unknown): number | null {
  const record = asRecord(detail);
  const gain = record?.gain;
  if (typeof gain !== "number" || !Number.isFinite(gain)) {
    return null;
  }
  return Math.min(1, Math.max(0, gain));
}

export function readMusicNowPlaying(
  detail: unknown
): MusicNowPlayingDetail | null {
  const record = asRecord(detail);
  if (!record) {
    return null;
  }
  if (record.unsupported === true) {
    return { source: null, now: null, recent: [], unsupported: true };
  }
  const source = readSource(record.source);
  const nowRecord = asRecord(record.now);
  const recentRaw = Array.isArray(record.recent) ? record.recent : [];
  return {
    source,
    now:
      nowRecord && (asText(nowRecord.title) || asText(nowRecord.artist))
        ? readPlayed(nowRecord)
        : null,
    recent: recentRaw.map(readPlayed),
    unsupported: false,
  };
}

function soulbeetRow(value: unknown): SoulbeetSummaryRow | null {
  const record = asRecord(value);
  if (!record) {
    return null;
  }
  const title = asText(record.title) || asText(record.name);
  const artist = asText(record.artist) || asText(record.artist_name);
  const album = asText(record.album) || asText(record.album_name);
  const label = title
    ? artist
      ? `${title} — ${artist}`
      : title
    : artist;
  if (!label) {
    return null;
  }
  const meta = album || asText(record.year) || asText(record.played_at);
  return meta ? { label, meta } : { label };
}

function collectSoulbeetRows(
  value: unknown,
  out: SoulbeetSummaryRow[],
  limit = 4
): void {
  if (!Array.isArray(value) || out.length >= limit) {
    return;
  }
  for (const entry of value) {
    if (out.length >= limit) {
      return;
    }
    const record = asRecord(entry);
    if (!record) {
      continue;
    }
    if (Array.isArray(record.matches)) {
      collectSoulbeetRows(record.matches, out, limit);
      continue;
    }
    const nested = asRecord(record.song);
    const row = soulbeetRow(nested ? { ...nested, ...record, song: undefined } : record);
    if (row) {
      out.push(row);
    }
  }
}

/**
 * Compact rows for a Soulbeet read. Returns null for non-Soulbeet tools; an
 * empty array still marks a structured result so the raw document is hidden.
 */
export function readSoulbeetSummary(
  tool: string,
  detail: unknown
): SoulbeetSummaryRow[] | null {
  if (!tool.startsWith("soulbeet.")) {
    return null;
  }
  const record = asRecord(detail);
  if (!record) {
    return [];
  }
  const rows: SoulbeetSummaryRow[] = [];
  for (const key of [
    "songs",
    "albums",
    "artists",
    "playlists",
    "entries",
    "results",
    "recent_plays",
    "top_tracks",
    "top_artists",
    "top_albums",
  ]) {
    collectSoulbeetRows(record[key], rows);
    if (rows.length >= 4) {
      break;
    }
  }
  if (rows.length === 0) {
    const playlist = soulbeetRow(record.playlist);
    const album = soulbeetRow(record.album);
    if (playlist) {
      rows.push(playlist);
    } else if (album) {
      rows.push(album);
    }
  }
  return rows;
}
