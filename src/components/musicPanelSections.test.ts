import { describe, expect, it } from "vitest";
import type { MusicSourceGroup } from "../api/client";
import { MUSIC_LIBRARY_SECTION_ID, buildSections, flattenSources } from "./musicPanelSections";

function groups(): MusicSourceGroup[] {
  return [
    {
      id: "radio-pt",
      label: "RÁDIO PT",
      sources: [
        { id: "radio-pt-antena-3", label: "Antena 3" },
        { id: "radio-pt-rfm", label: "RFM" },
      ],
    },
    {
      id: "somafm",
      label: "SOMA FM",
      sources: [{ id: "somafm-groovesalad", label: "Groove Salad" }],
    },
    { id: "library", label: "BIBLIOTECA", sources: [] },
  ];
}

describe("buildSections", () => {
  it("keeps the household order and the exact headings", () => {
    const sections = buildSections(groups(), null);
    expect(sections.map((section) => section.id)).toEqual([
      "radio-pt",
      "somafm",
      MUSIC_LIBRARY_SECTION_ID,
    ]);
    expect(sections.map((section) => section.label)).toEqual([
      "RÁDIO PT",
      "SOMA FM",
      "BIBLIOTECA",
    ]);
  });

  it("collapses both station categories when nothing is playing", () => {
    const sections = buildSections(groups(), null);
    expect(sections[0].expanded).toBe(false);
    expect(sections[1].expanded).toBe(false);
  });

  it("opens the category that holds the playing station", () => {
    const sections = buildSections(groups(), "somafm-groovesalad");
    expect(sections[0].expanded).toBe(false);
    expect(sections[1].expanded).toBe(true);
  });

  it("opens RÁDIO PT when its station is the one playing", () => {
    const sections = buildSections(groups(), "radio-pt-rfm");
    expect(sections[0].expanded).toBe(true);
    expect(sections[1].expanded).toBe(false);
  });

  it("collapses both when the playing id belongs to no group", () => {
    const sections = buildSections(groups(), "biblioteca-123");
    expect(sections[0].expanded).toBe(false);
    expect(sections[1].expanded).toBe(false);
  });

  it("keeps the library open and without stations", () => {
    const library = buildSections(groups(), null).find(
      (section) => section.id === MUSIC_LIBRARY_SECTION_ID
    );
    expect(library?.expanded).toBe(true);
    expect(library?.sources).toEqual([]);
  });

  it("keeps an unexpected server group as its own section", () => {
    const sections = buildSections(
      [...groups(), { id: "outra", label: "OUTRA", sources: [] }],
      null
    );
    expect(sections).toHaveLength(4);
    expect(sections[3]).toMatchObject({ id: "outra", label: "OUTRA" });
  });

  it("tolerates a server that sent no groups at all", () => {
    const sections = buildSections([], null);
    expect(sections).toHaveLength(3);
    expect(sections[0].sources).toEqual([]);
  });
});

describe("flattenSources", () => {
  it("flattens every group in order", () => {
    expect(flattenSources(groups()).map((station) => station.id)).toEqual([
      "radio-pt-antena-3",
      "radio-pt-rfm",
      "somafm-groovesalad",
    ]);
  });

  it("drops a station repeated across groups, keeping the first", () => {
    const duplicated: MusicSourceGroup[] = [
      { id: "a", label: "A", sources: [{ id: "x", label: "X" }] },
      { id: "b", label: "B", sources: [{ id: "x", label: "Outro X" }] },
    ];
    expect(flattenSources(duplicated)).toEqual([{ id: "x", label: "X" }]);
  });

  it("returns an empty list for no groups", () => {
    expect(flattenSources([])).toEqual([]);
  });
});
