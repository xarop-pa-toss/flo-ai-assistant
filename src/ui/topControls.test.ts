import { describe, expect, it } from "vitest";
import { topControlItems } from "./topControls";

function ids(input: { isGuest: boolean; isOwner: boolean }): string[] {
  return topControlItems(input).map((item) => item.id);
}

describe("topControlItems", () => {
  it("gives a guest sound and lock, and no household actions", () => {
    expect(ids({ isGuest: true, isOwner: false })).toEqual(["sound", "lock"]);
  });

  it("hides usage and settings from a guest", () => {
    const guestIds = ids({ isGuest: true, isOwner: false });
    expect(guestIds).not.toContain("usage");
    expect(guestIds).not.toContain("settings");
  });

  it("gives a non-owner member sound, usage and lock but no settings", () => {
    const memberIds = ids({ isGuest: false, isOwner: false });
    expect(memberIds).toContain("usage");
    expect(memberIds).not.toContain("settings");
    expect(memberIds).toEqual(["sound", "usage", "lock"]);
  });

  it("gives the owner sound, usage, settings and lock in menu order", () => {
    expect(ids({ isGuest: false, isOwner: true })).toEqual([
      "sound",
      "usage",
      "settings",
      "lock",
    ]);
  });

  // Music and the house services each have their own root-level button, so the
  // menu must not repeat them.
  it("never offers music or the hub inside the menu", () => {
    for (const input of [
      { isGuest: true, isOwner: false },
      { isGuest: false, isOwner: false },
      { isGuest: false, isOwner: true },
    ]) {
      expect(ids(input)).not.toContain("music");
      expect(ids(input)).not.toContain("hub");
    }
  });

  it("always includes lock, last", () => {
    for (const input of [
      { isGuest: true, isOwner: false },
      { isGuest: false, isOwner: false },
      { isGuest: false, isOwner: true },
    ]) {
      const entries = ids(input);
      expect(entries).toContain("lock");
      expect(entries[entries.length - 1]).toBe("lock");
    }
  });

  it("points every entry at its existing pt.controls captions", () => {
    expect(topControlItems({ isGuest: false, isOwner: true })).toEqual([
      { id: "sound", labelKey: "sound", ariaKey: "soundAria" },
      { id: "usage", labelKey: "usage", ariaKey: "usageAria" },
      { id: "settings", labelKey: "settings", ariaKey: "settingsAria" },
      { id: "lock", labelKey: "lock", ariaKey: "lockAria" },
    ]);
  });
});
