/**
 * Browser tab title.
 *
 * The tab is the only place Flo is visible when the appliance sits in a
 * background tab, so it carries one bit of state: is something playing. The
 * default is just the name (the operator asked for "Flo", not "Assistente
 * Flo"), and playback appends the station or track label so a glance at the
 * tab answers "what is this".
 *
 * A pure function, because the title is also the cheapest thing to test: no
 * DOM, no hook, no effect.
 */
import type { MusicStatus } from "../audio/useMusicPlayer";

export const DEFAULT_DOCUMENT_TITLE = "Flo";

/** Statuses that mean sound is coming out of the speaker right now. */
const PLAYING: ReadonlySet<MusicStatus> = new Set<MusicStatus>(["playing"]);

export function documentTitle(status: MusicStatus, label: string): string {
  const trimmed = label.trim();
  if (!PLAYING.has(status) || trimmed === "") {
    return DEFAULT_DOCUMENT_TITLE;
  }
  return `${DEFAULT_DOCUMENT_TITLE} — ${trimmed}`;
}
