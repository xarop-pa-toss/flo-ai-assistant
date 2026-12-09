import { describe, expect, it } from "vitest";
import { DEFAULT_DOCUMENT_TITLE, documentTitle } from "./documentTitle";

describe("documentTitle", () => {
  it("is just the name when nothing plays", () => {
    expect(documentTitle("idle", "Groove Salad — SomaFM")).toBe("Flo");
    expect(documentTitle("loading", "TSF")).toBe("Flo");
    expect(documentTitle("blocked", "TSF")).toBe("Flo");
    expect(documentTitle("error", "TSF")).toBe("Flo");
  });

  it("appends the station label while playing", () => {
    expect(documentTitle("playing", "Groove Salad — SomaFM")).toBe(
      "Flo — Groove Salad — SomaFM"
    );
  });

  it("falls back to the name when a playing status has no label yet", () => {
    expect(documentTitle("playing", "")).toBe(DEFAULT_DOCUMENT_TITLE);
    expect(documentTitle("playing", "   ")).toBe(DEFAULT_DOCUMENT_TITLE);
  });

  it("trims the label", () => {
    expect(documentTitle("playing", "  TSF  ")).toBe("Flo — TSF");
  });
});
