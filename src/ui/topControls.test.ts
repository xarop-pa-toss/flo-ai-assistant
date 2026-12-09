import { describe, expect, it } from "vitest";
import { topControlItems } from "./topControls";

function ids(input: { isGuest: boolean; isOwner: boolean }): string[] {
  return topControlItems(input).map((item) => item.id);
}

describe("topControlItems", () => {
  it("gives a guest sound and lock, but no music", () => {
    expect(ids({ isGuest: true, isOwner: false })).toEqual(["sound", "lock"]);
  });

  it("hides usage and settings from a guest", () => {
    const guestIds = ids({ isGuest: true, isOwner: false });
    expect(guestIds).not.toContain("usage");
    expect(guestIds).not.toContain("settings");
  });

  it("gives a non-owner member usage and lock but no settings", () => {
    const memberIds = ids({ isGuest: false, isOwner: false });
    expect(memberIds).toContain("usage");
    expect(memberIds).not.toContain("settings");
    expect(memberIds).toEqual(["sound", "music", "usage", "lock"]);
  });

  it("gives the owner usage, settings and lock in the button order", () => {
    expect(ids({ isGuest: false, isOwner: true })).toEqual([
      "sound",
      "music",
      "usage",
      "settings",
      "lock",
    ]);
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
      { id: "music", labelKey: "music", ariaKey: "musicAria" },
      { id: "usage", labelKey: "usage", ariaKey: "usageAria" },
      { id: "settings", labelKey: "settings", ariaKey: "settingsAria" },
      { id: "lock", labelKey: "lock", ariaKey: "lockAria" },
    ]);
  });
});
