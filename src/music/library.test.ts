import { describe, expect, it } from "vitest";
import type { MusicFavourite, MusicLibraryPage, MusicTrackRow } from "../api/client";
import {
  acceptAudioFile,
  formatBytes,
  isAudioUploadReady,
  mergeLibraryPage,
  removeTrackRow,
  toggleFavourite,
} from "./library";

function track(id: string, overrides: Partial<MusicTrackRow> = {}): MusicTrackRow {
  return {
    id,
    title: id,
    artist: "Flo",
    sizeBytes: 1_000,
    ...overrides,
  };
}

function page(tracks: MusicTrackRow[]): MusicLibraryPage {
  return {
    tracks,
    total: tracks.length,
    uploadMaxBytes: 100 * 1_000_000,
    canManage: true,
  };
}

describe("formatBytes", () => {
  it("prints whole bytes below one kilobyte", () => {
    expect(formatBytes(812)).toBe("812 B");
  });

  it("prints whole kilobytes with a comma-free number", () => {
    expect(formatBytes(132_400)).toBe("132 KB");
  });

  it("prints megabytes with a pt-PT decimal comma", () => {
    expect(formatBytes(4_200_000)).toBe("4,2 MB");
  });

  it("ignores malformed sizes", () => {
    expect(formatBytes(0)).toBe("0 B");
    expect(formatBytes(-5)).toBe("0 B");
    expect(formatBytes(Number.NaN)).toBe("0 B");
  });
});

describe("mergeLibraryPage", () => {
  it("keeps the server order", () => {
    const rows = mergeLibraryPage([], page([track("b"), track("a")]));
    expect(rows.map((row) => row.id)).toEqual(["b", "a"]);
  });

  it("replaces a row by id and drops rows the server no longer returns", () => {
    const prev = [track("a"), track("gone")];
    const rows = mergeLibraryPage(prev, page([track("a", { title: "Novo" })]));
    expect(rows).toHaveLength(1);
    expect(rows[0].title).toBe("Novo");
    expect(rows.map((row) => row.id)).toEqual(["a"]);
  });

  it("reuses an unchanged row object and collapses duplicate ids", () => {
    const old = track("a");
    const fresh = track("a");
    const rows = mergeLibraryPage([old], page([fresh, track("a")]));
    expect(rows).toHaveLength(1);
    expect(rows[0]).toBe(old);
  });

  it("returns an empty list for an empty page", () => {
    expect(mergeLibraryPage([track("a")], page([]))).toEqual([]);
  });
});

describe("removeTrackRow", () => {
  it("removes one row and leaves the rest in order", () => {
    const rows = removeTrackRow([track("a"), track("b"), track("c")], "b");
    expect(rows.map((row) => row.id)).toEqual(["a", "c"]);
  });

  it("is idempotent for an unknown id", () => {
    const rows = [track("a")];
    expect(removeTrackRow(rows, "zz")).toEqual(rows);
  });
});

describe("toggleFavourite", () => {
  const weary: MusicFavourite = {
    source: "somafm-groovesalad",
    label: "Groove Salad — SomaFM",
  };

  it("adds a missing favourite with its label", () => {
    expect(toggleFavourite([], weary)).toEqual([weary]);
  });

  it("removes an existing favourite by source", () => {
    expect(toggleFavourite([weary], weary)).toEqual([]);
  });

  it("does not mutate the previous list", () => {
    const previous: MusicFavourite[] = [];
    toggleFavourite(previous, weary);
    expect(previous).toEqual([]);
  });
});

describe("acceptAudioFile", () => {
  const limit = 200 * 1_000_000;

  it("accepts a supported file under the cap", () => {
    expect(acceptAudioFile({ name: "faixa.MP3", size: 1_000 }, limit)).toBeNull();
  });

  it("accepts a file exactly at the 200 MB boundary", () => {
    expect(acceptAudioFile({ name: "faixa.flac", size: limit }, limit)).toBeNull();
  });

  it("rejects a file one byte over the 200 MB boundary", () => {
    expect(acceptAudioFile({ name: "faixa.flac", size: limit + 1 }, limit)).toBe(
      "too_large"
    );
  });

  it("rejects an unsupported extension", () => {
    expect(acceptAudioFile({ name: "notas.txt", size: 10 }, limit)).toBe("bad_type");
    expect(acceptAudioFile({ name: "sem-extensao", size: 10 }, limit)).toBe(
      "bad_type"
    );
  });

  it("checks the type before the size", () => {
    expect(acceptAudioFile({ name: "grande.txt", size: limit + 1 }, limit)).toBe(
      "bad_type"
    );
  });

  it("rejects every supported extension when uploads are disabled", () => {
    expect(isAudioUploadReady(0)).toBe(false);
    expect(isAudioUploadReady(-1)).toBe(false);
    expect(acceptAudioFile({ name: "faixa.opus", size: 1_000 }, 0)).toBe(
      "too_large"
    );
  });
});

describe("isAudioUploadReady", () => {
  it("accepts a positive cap", () => {
    expect(isAudioUploadReady(1)).toBe(true);
    expect(isAudioUploadReady(200 * 1_000_000)).toBe(true);
  });

  it("rejects zero, negative and non-finite caps", () => {
    expect(isAudioUploadReady(0)).toBe(false);
    expect(isAudioUploadReady(-10)).toBe(false);
    expect(isAudioUploadReady(Number.NaN)).toBe(false);
    expect(isAudioUploadReady(Number.POSITIVE_INFINITY)).toBe(false);
  });
});
