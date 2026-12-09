import { describe, expect, it } from "vitest";
import {
  clampPercent,
  gainToPercent,
  percentToGain,
  readServerGain,
  stepGain,
} from "./gain";

describe("readServerGain", () => {
  it("reads a stored gain inside 0..1", () => {
    expect(readServerGain({ currentGain: 0.45 })).toBe(0.45);
    expect(readServerGain({ currentGain: 0 })).toBe(0);
    expect(readServerGain({ currentGain: 1 })).toBe(1);
  });

  it("ignores a detail without currentGain", () => {
    expect(readServerGain({})).toBeNull();
    expect(readServerGain({ defaultGain: 0.25 })).toBeNull();
  });

  it("ignores a non-object detail", () => {
    expect(readServerGain(null)).toBeNull();
    expect(readServerGain(undefined)).toBeNull();
    expect(readServerGain("0.4")).toBeNull();
    expect(readServerGain(42)).toBeNull();
  });

  it("ignores a malformed or out-of-range currentGain", () => {
    expect(readServerGain({ currentGain: Number.NaN })).toBeNull();
    expect(readServerGain({ currentGain: Number.POSITIVE_INFINITY })).toBeNull();
    expect(readServerGain({ currentGain: -0.1 })).toBeNull();
    expect(readServerGain({ currentGain: 1.2 })).toBeNull();
    expect(readServerGain({ currentGain: "0.5" })).toBeNull();
  });
});

describe("clampPercent", () => {
  it("rounds to a whole percentage", () => {
    expect(clampPercent(33.4)).toBe(33);
    expect(clampPercent(33.6)).toBe(34);
  });

  it("clamps at both ends", () => {
    expect(clampPercent(-10)).toBe(0);
    expect(clampPercent(120)).toBe(100);
    expect(clampPercent(0)).toBe(0);
    expect(clampPercent(100)).toBe(100);
  });

  it("treats NaN as zero", () => {
    expect(clampPercent(Number.NaN)).toBe(0);
  });
});

describe("gain conversions", () => {
  it("round-trips every whole percentage exactly", () => {
    for (let percent = 0; percent <= 100; percent += 1) {
      expect(gainToPercent(percentToGain(percent))).toBe(percent);
    }
  });

  it("rounds a fractional gain to the nearest percentage", () => {
    expect(gainToPercent(0.254)).toBe(25);
    expect(gainToPercent(0.255)).toBe(26);
  });

  it("clamps a gain outside 0..1", () => {
    expect(gainToPercent(-0.5)).toBe(0);
    expect(gainToPercent(1.5)).toBe(100);
  });

  it("treats a non-finite gain or percentage as zero", () => {
    expect(gainToPercent(Number.NaN)).toBe(0);
    expect(percentToGain(Number.NaN)).toBe(0);
  });
});

describe("stepGain", () => {
  it("rounds each step to a whole percentage", () => {
    expect(stepGain(stepGain(0.25, 0.1), 0.1)).toBe(0.45);
    expect(stepGain(stepGain(0.33, 0.05), 0.05)).toBe(0.43);
  });

  it("clamps at both ends", () => {
    expect(stepGain(0, -0.1)).toBe(0);
    expect(stepGain(1, 0.1)).toBe(1);
    expect(stepGain(0.95, 0.05)).toBe(1);
  });

  it("keeps a zero delta in place", () => {
    expect(stepGain(0.4, 0)).toBe(0.4);
  });

  it("treats a non-finite input as no change", () => {
    expect(stepGain(Number.NaN, 0.1)).toBe(0.1);
    expect(stepGain(0.4, Number.NaN)).toBe(0.4);
  });
});
