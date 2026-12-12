import { pt } from "../ui/strings";

/**
 * What the browser knows about the house's sites right now: one entry per
 * hostname Flo managed to reach, keyed by host. A host missing from the map has
 * not been checked yet (or the check failed), and draws no mark at all.
 */
export type HubHealth = Record<string, boolean>;

export interface HealthMark {
  /** One monochrome glyph: filled for a site that answered, hollow for one that did not. */
  glyph: string;
  /** Spoken/screen-reader words for the same state. */
  label: string;
}

/**
 * Turn a host's last result into the row's mark.
 *
 * Two states, because a drawer cannot say more without lying: the probe knows
 * whether *something* answered (2xx, 3xx or 4xx) and whether Caddy answered
 * 5xx for a service that is not there. Silence is neither — it is "not checked
 * yet" — so it stays unmarked rather than claiming the site is down.
 */
export function healthMark(health: HubHealth, host: string): HealthMark | null {
  const up = health[host];
  if (up === undefined) {
    return null;
  }
  return up
    ? { glyph: "●", label: pt.hub.up }
    : { glyph: "○", label: pt.hub.down };
}
