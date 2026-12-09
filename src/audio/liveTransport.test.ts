import { describe, expect, it } from "vitest";
import {
  isTerminalLiveCode,
  statusAfterFrame,
  statusAfterLiveError,
} from "./liveTransport";

describe("live error classification", () => {
  it("treats a bad frame as reportable, not terminal", () => {
    expect(isTerminalLiveCode("bad_frame")).toBe(false);
    expect(isTerminalLiveCode(undefined)).toBe(false);
  });

  it("treats auth and expiry codes as terminal", () => {
    for (const code of [
      "session_expired",
      "unauthorized",
      "unauthenticated",
      "forbidden",
      "device_mismatch",
    ]) {
      expect(isTerminalLiveCode(code)).toBe(true);
    }
  });

  it("keeps a live session live after a non-terminal error", () => {
    expect(statusAfterLiveError("live", "bad_frame")).toBe("live");
    expect(statusAfterLiveError("live", "upstream_error")).toBe("live");
  });

  it("ends the session on a terminal code", () => {
    expect(statusAfterLiveError("live", "session_expired")).toBe("error");
  });

  it("recovers a non-terminal error once a frame arrives", () => {
    expect(statusAfterFrame("error")).toBe("live");
    expect(statusAfterFrame("idle")).toBe("idle");
    expect(statusAfterFrame("closed")).toBe("closed");
  });
});
