import { describe, expect, it } from "vitest";
import { HEADBANG_MS, isMetalSource } from "./musicMetal";

/**
 * The easter egg must fire for metal and for nothing else: a false positive
 * headbangs over the opera channel, which the operator would notice.
 */
describe("isMetalSource", () => {
  it("recognises the SomaFM metal channel", () => {
    expect(isMetalSource("somafm-metal")).toBe(true);
  });

  it("recognises a metal station label", () => {
    expect(isMetalSource("radio-pt-x", "Rádio Metal")).toBe(true);
    expect(isMetalSource(null, "METAL em todas as formas")).toBe(true);
  });

  it("ignores everything else", () => {
    expect(isMetalSource("somafm-indiepop", "Indie Pop")).toBe(false);
    expect(isMetalSource("somafm-rock", "Rock")).toBe(false);
    expect(isMetalSource(null, null)).toBe(false);
    expect(isMetalSource(undefined, undefined)).toBe(false);
    // A remote library track has no station id: its caption is the track title.
    expect(isMetalSource(null, "Chocolate Starfish")).toBe(false);
  });

  it("keeps the clip short enough not to hold the reply", () => {
    expect(HEADBANG_MS).toBeGreaterThan(1000);
    expect(HEADBANG_MS).toBeLessThan(4000);
  });
});
