import { describe, expect, it } from "vitest";
import {
  frameOffsetClass,
  selectAvatarFrame,
  selectHeadbangFrame,
  selectProdigyFrame,
} from "./AvatarStage";

/**
 * The idle blink and the stop-motion tilt are the two parts of Phase 15 item 4
 * that can be pinned without a browser: the blink must last long enough to
 * read, and the listening tilt must not follow the frame into idle mode.
 */

describe("selectAvatarFrame idle blink", () => {
  it("holds the closed-eye frame for two ticks", () => {
    // Tick 52 is the first blink of the cycle; the frame is 145 ms per tick.
    expect(selectAvatarFrame({ mode: "idle", tick: 52 })).toBe("listening");
    expect(selectAvatarFrame({ mode: "idle", tick: 53 })).toBe("listening");
    expect(selectAvatarFrame({ mode: "idle", tick: 54 })).toBe("base");
  });

  it("does not blink on every tick", () => {
    expect(selectAvatarFrame({ mode: "idle", tick: 51 })).toBe("base");
    expect(selectAvatarFrame({ mode: "idle", tick: 60 })).toBe("base");
  });
});

describe("frameOffsetClass", () => {
  it("tilts the listening pose only while Flo is listening", () => {
    expect(frameOffsetClass("listening", "listening")).toContain("rotate");
    expect(frameOffsetClass("listening", "idle")).toBe("translate-y-0");
    expect(frameOffsetClass("listening", "thinking")).toBe("translate-y-0");
  });

  it("keeps the speaking and thinking steps", () => {
    expect(frameOffsetClass("talk_open", "speaking")).toBe("translate-y-[-2px]");
    expect(frameOffsetClass("thinking", "thinking")).toContain("rotate-[-0.5deg]");
    expect(frameOffsetClass("base", "idle")).toBe("translate-y-0");
  });
});

describe("selectHeadbangFrame", () => {
  it("walks the five beats in order and wraps", () => {
    expect([0, 1, 2, 3, 4, 5].map(selectHeadbangFrame)).toEqual([
      "metal_1",
      "metal_2",
      "metal_3",
      "metal_4",
      "metal_5",
      "metal_1",
    ]);
  });

  it("keeps negative ticks inside the flipbook", () => {
    expect(selectHeadbangFrame(-1)).toBe("metal_5");
    expect(selectHeadbangFrame(-7)).toBe("metal_4");
  });
});

describe("selectProdigyFrame", () => {
  it("maps every automatic pose onto one of the three drawn mouths", () => {
    expect(selectProdigyFrame("base")).toBe("prodigy_base");
    expect(selectProdigyFrame("listening")).toBe("prodigy_base");
    expect(selectProdigyFrame("thinking")).toBe("prodigy_base");
    expect(selectProdigyFrame("talk_mid")).toBe("prodigy_talk_mid");
    expect(selectProdigyFrame("talk_open")).toBe("prodigy_talk_open");
    expect(selectProdigyFrame("talk_o")).toBe("prodigy_talk_open");
  });

  it("keeps the variant frames on themselves", () => {
    expect(selectProdigyFrame("prodigy_base")).toBe("prodigy_base");
    expect(selectProdigyFrame("prodigy_talk_mid")).toBe("prodigy_talk_mid");
    expect(selectProdigyFrame("prodigy_talk_open")).toBe("prodigy_talk_open");
  });

  it("falls back to the base face for the metal flipbook", () => {
    expect(selectProdigyFrame("metal_3")).toBe("prodigy_base");
  });
});
