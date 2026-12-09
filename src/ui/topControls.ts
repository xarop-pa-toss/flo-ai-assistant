/**
 * The top bar has one entry point, so the visible actions have to be decided
 * before they are rendered. A guest may lock but not inspect the house, and
 * only the owner may open the operator settings.
 */

/** A top-bar action the single menu can offer. */
export type TopControlId = "usage" | "settings" | "lock";

/** One menu entry, pointing at its existing caption and aria label. */
export interface TopControlItem {
  id: TopControlId;
  labelKey: "usage" | "settings" | "lock";
  ariaKey: "usageAria" | "settingsAria" | "lockAria";
}

/**
 * Resolves the entries the current user may perform, in the order the separate
 * buttons used to appear: usage, then settings, then lock.
 */
export function topControlItems({
  isGuest,
  isOwner,
}: {
  isGuest: boolean;
  isOwner: boolean;
}): TopControlItem[] {
  const items: TopControlItem[] = [];
  if (!isGuest) {
    items.push({ id: "usage", labelKey: "usage", ariaKey: "usageAria" });
  }
  if (isOwner) {
    items.push({ id: "settings", labelKey: "settings", ariaKey: "settingsAria" });
  }
  items.push({ id: "lock", labelKey: "lock", ariaKey: "lockAria" });
  return items;
}
