/**
 * Pure helpers for the drawer's category sections.
 *
 * The drawer shows three fixed categories in a fixed order — the two station
 * networks and the library — while the server owns the station list. Keeping
 * the grouping and the default expansion here means the panel only renders
 * decisions that a node test can pin, and an unexpected group from a newer
 * server still gets a section instead of being dropped.
 */

import type { MusicSourceGroup, MusicStation } from "../api/client";
import { pt } from "../ui/strings";

/** The library is not a station group; the panel renders its own body. */
export const MUSIC_LIBRARY_SECTION_ID = "library";

const RADIO_PT_GROUP_ID = "radio-pt";
const SOMAFM_GROUP_ID = "somafm";

/** One collapsible category in the drawer. */
export interface MusicSection {
  id: string;
  label: string;
  /** Playable stations; empty for the library section. */
  sources: MusicStation[];
  /** Expansion at mount, before the member clicks the header. */
  expanded: boolean;
}

function sourcesOf(
  groups: MusicSourceGroup[],
  id: string
): MusicStation[] {
  return groups.find((group) => group.id === id)?.sources ?? [];
}

function containsSource(
  sources: MusicStation[],
  playingSourceId: string | null
): boolean {
  return (
    playingSourceId !== null &&
    sources.some((station) => station.id === playingSourceId)
  );
}

/**
 * Every playable station across every group, in server order and without
 * duplicates. The strip, the favourites and the play path still work on the
 * flat list, so grouping stays a presentation concern.
 */
export function flattenSources(groups: MusicSourceGroup[]): MusicStation[] {
  const seen = new Set<string>();
  const stations: MusicStation[] = [];
  for (const group of groups) {
    for (const station of group.sources) {
      if (seen.has(station.id)) {
        continue;
      }
      seen.add(station.id);
      stations.push(station);
    }
  }
  return stations;
}

/** Case- and accent-insensitive form; "Renascença" and "renascenca" agree. */
function fold(value: string): string {
  return value
    .normalize("NFD")
    .replace(/[\u0300-\u036f]/g, "")
    .toLowerCase();
}

function isSubsequence(needle: string, haystack: string): boolean {
  let index = 0;
  for (const char of haystack) {
    if (char === needle[index]) {
      index += 1;
      if (index === needle.length) {
        return true;
      }
    }
  }
  return index === needle.length;
}

/**
 * Fuzzy match of one station against a query: every whitespace token must
 * appear either as a substring or as a subsequence, so "renascenca" finds
 * "Rádio Renascença" and "grvsld" finds "Groove Salad".
 */
export function stationMatches(station: MusicStation, query: string): boolean {
  const tokens = fold(query).split(/\s+/).filter(Boolean);
  if (tokens.length === 0) {
    return true;
  }
  const label = fold(station.label);
  return tokens.every(
    (token) => label.includes(token) || isSubsequence(token, label)
  );
}

/**
 * Filter the station sections by a query. A blank query returns the sections
 * untouched; otherwise the library disappears (it holds no stations), each
 * matching category keeps only its hits and opens, and categories with no hit
 * are dropped so the drawer never shows an empty header.
 */
export function filterStationSections(
  sections: MusicSection[],
  query: string
): MusicSection[] {
  if (query.trim() === "") {
    return sections;
  }
  const out: MusicSection[] = [];
  for (const section of sections) {
    if (section.id === MUSIC_LIBRARY_SECTION_ID) {
      continue;
    }
    const sources = section.sources.filter((station) =>
      stationMatches(station, query)
    );
    if (sources.length === 0) {
      continue;
    }
    out.push({ ...section, sources, expanded: true });
  }
  return out;
}

/**
 * The drawer sections, always in the order the household reads them: RÁDIO PT,
 * SOMA FM, BIBLIOTECA. The station categories start collapsed unless they hold
 * the source that is playing; the library starts open because it is where the
 * upload and delete controls live. Headings come from `pt`, not from the
 * server, so a renamed upstream label cannot fracture the interface.
 */
export function buildSections(
  groups: MusicSourceGroup[],
  playingSourceId: string | null
): MusicSection[] {
  const radioSources = sourcesOf(groups, RADIO_PT_GROUP_ID);
  const somafmSources = sourcesOf(groups, SOMAFM_GROUP_ID);
  const known = new Set([
    RADIO_PT_GROUP_ID,
    SOMAFM_GROUP_ID,
    MUSIC_LIBRARY_SECTION_ID,
  ]);

  const sections: MusicSection[] = [
    {
      id: RADIO_PT_GROUP_ID,
      label: pt.music.radioPtHeading,
      sources: radioSources,
      expanded: containsSource(radioSources, playingSourceId),
    },
    {
      id: SOMAFM_GROUP_ID,
      label: pt.music.somafmHeading,
      sources: somafmSources,
      expanded: containsSource(somafmSources, playingSourceId),
    },
    {
      id: MUSIC_LIBRARY_SECTION_ID,
      label: pt.music.libraryHeading,
      sources: [],
      expanded: true,
    },
  ];

  // A server that adds another network keeps a working section; the drawer
  // renders its server label rather than inventing a Portuguese one.
  for (const group of groups) {
    if (known.has(group.id)) {
      continue;
    }
    sections.push({
      id: group.id,
      label: group.label,
      sources: group.sources,
      expanded: containsSource(group.sources, playingSourceId),
    });
  }

  return sections;
}
