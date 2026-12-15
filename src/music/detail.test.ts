import { describe, expect, it } from "vitest";
import type { MusicFavourite } from "../api/client";
import { toggleFavourite } from "./detail";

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
