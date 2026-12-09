/**
 * The top bar has one entry point, so the visible actions have to be decided
 * before they are rendered. A guest may lock but not inspect the house, and
 * only the owner may open the operator settings.
 */

/** A top-bar action the single menu can offer. */
export type TopControlId = "sound" | "usage" | "settings" | "lock";

/** One menu entry, pointing at its existing caption and aria label. */
export interface TopControlItem {
  id: TopControlId;
  labelKey: "sound" | "usage" | "settings" | "lock";
  ariaKey: "soundAria" | "usageAria" | "settingsAria" | "lockAria";
}

/**
 * Resolves the entries the current user may perform, in the order the separate
 * buttons used to appear: sound, then usage, settings and lock.
 *
 * Music is deliberately absent: it is the one action the household reaches for
 * with a song already in mind, so it has its own root-level button instead of
 * hiding one level down.
 */
export function topControlItems({
  isGuest,
  isOwner,
}: {
  isGuest: boolean;
  isOwner: boolean;
}): TopControlItem[] {
  const items: TopControlItem[] = [];
  // Where this device plays sound is a device preference, so every signed-in
  // person may change it, guests included.
  items.push({ id: "sound", labelKey: "sound", ariaKey: "soundAria" });
  if (!isGuest) {
    items.push({ id: "usage", labelKey: "usage", ariaKey: "usageAria" });
  }
  if (isOwner) {
    items.push({ id: "settings", labelKey: "settings", ariaKey: "settingsAria" });
  }
  items.push({ id: "lock", labelKey: "lock", ariaKey: "lockAria" });
  return items;
}
