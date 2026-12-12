import { describe, expect, it } from "vitest";
import { healthMark } from "./health";

describe("healthMark", () => {
  it("marks a site that answered", () => {
    expect(healthMark({ "music.home": true }, "music.home")).toEqual({
      glyph: "●",
      label: "no ar",
    });
  });

  it("marks a site that Caddy could not reach", () => {
    expect(healthMark({ "music.home": false }, "music.home")).toEqual({
      glyph: "○",
      label: "em baixo",
    });
  });

  // Silence is "not checked yet", not "down": an unconfigured or unreachable
  // health route must leave the list exactly as it looked before checks existed.
  it("draws nothing for a host that was never checked", () => {
    expect(healthMark({}, "docs.home")).toBeNull();
  });
});
