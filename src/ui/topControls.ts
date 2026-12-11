/**
 * The top bar has one entry point, so the visible actions have to be decided
 * before they are rendered. A guest may lock but not inspect the house, and
 * only the owner may open the operator settings.
 */

/** A top-bar action the single menu can offer. */
export type TopControlId = "hub" | "sound" | "usage" | "settings" | "lock";

/** One menu entry, pointing at its existing caption and aria label. */
export interface TopControlItem {
  id: TopControlId;
  labelKey: "hub" | "sound" | "usage" | "settings" | "lock";
  ariaKey: "hubAria" | "soundAria" | "usageAria" | "settingsAria" | "lockAria";
}

/**
 * Resolves the entries the current user may perform, in menu order: the house's
 * services first (the reason most people pick up the appliance), then sound,
 * usage, settings and lock.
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
  // The service list is a map of the house. A guest is unrecognised by design,
  // so the map stays closed to them.
  if (!isGuest) {
    items.push({ id: "hub", labelKey: "hub", ariaKey: "hubAria" });
  }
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
