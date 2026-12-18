import { describe, expect, it } from "vitest";
import type { MusicFavourite } from "../api/client";
import { readSoulbeetSummary, toggleFavourite } from "./detail";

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

describe("readSoulbeetSummary", () => {
  it("returns compact song rows from a large search document", () => {
    const rows = readSoulbeetSummary("soulbeet.search", {
      ok: true,
      songs: Array.from({ length: 10 }, (_, index) => ({
        song_id: `song-${index}`,
        title: `Track ${index}`,
        artist: "Artist",
        album: "Album",
        lyrics: "long raw field",
      })),
    });
    expect(rows).toHaveLength(4);
    expect(rows?.[0]).toEqual({
      label: "Track 0 — Artist",
      meta: "Album",
    });
  });

  it("flattens find matches and returns null for other tools", () => {
    const rows = readSoulbeetSummary("soulbeet.find", {
      results: [
        {
          query: "zeca",
          matches: [{ song_id: "song-7", title: "O Menino", artist: "Zeca" }],
        },
      ],
    });
    expect(rows).toEqual([{ label: "O Menino — Zeca" }]);
    expect(readSoulbeetSummary("music.find", {})).toBeNull();
  });

  it("still marks an error document as structured so raw JSON stays hidden", () => {
    expect(
      readSoulbeetSummary("soulbeet.search", {
        ok: false,
        error: { code: "x", message: "boom" },
      })
    ).toEqual([]);
  });
});
