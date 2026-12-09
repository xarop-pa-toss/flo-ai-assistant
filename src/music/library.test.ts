import { describe, expect, it } from "vitest";
import type {
  MusicArtist,
  MusicFavourite,
  MusicLibraryPage,
  MusicTrackRow,
} from "../api/client";
import {
  acceptAudioFile,
  flattenLibraryTracks,
  formatBytes,
  isAudioUploadReady,
  mergeLibraryPage,
  removeLibraryTrack,
  removeTrackRow,
  toggleFavourite,
} from "./library";

function track(id: string, overrides: Partial<MusicTrackRow> = {}): MusicTrackRow {
  return {
    id,
    title: id,
    artist: "Flo",
    album: "Casa",
    sizeBytes: 1_000,
    ...overrides,
  };
}

function page(tracks: MusicTrackRow[]): MusicLibraryPage {
  const artists: MusicArtist[] = [];
  for (const row of tracks) {
    let artist = artists.find((entry) => entry.name === row.artist);
    if (!artist) {
      artist = { name: row.artist, albums: [] };
      artists.push(artist);
    }
    let album = artist.albums.find((entry) => entry.name === row.album);
    if (!album) {
      album = { name: row.album, tracks: [] };
      artist.albums.push(album);
    }
    album.tracks.push(row);
  }
  return {
    artists,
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

describe("flattenLibraryTracks", () => {
  it("returns every track in server order", () => {
    const rows = flattenLibraryTracks(page([track("a"), track("b")]));
    expect(rows.map((row) => row.id)).toEqual(["a", "b"]);
  });

  it("returns an empty list when no page has loaded", () => {
    expect(flattenLibraryTracks(null)).toEqual([]);
  });

  it("walks artists and albums in their own order", () => {
    const first = page([track("a", { artist: "Um" })]);
    const second = page([track("b", { artist: "Dois" })]);
    const rows = flattenLibraryTracks({
      ...first,
      artists: [...first.artists, ...second.artists],
      total: 2,
    });
    expect(rows.map((row) => row.id)).toEqual(["a", "b"]);
  });
});

describe("removeLibraryTrack", () => {
  it("drops the track and recounts the page", () => {
    const next = removeLibraryTrack(page([track("a"), track("b")]), "a");
    expect(flattenLibraryTracks(next).map((row) => row.id)).toEqual(["b"]);
    expect(next.total).toBe(1);
  });

  it("drops an album left without tracks", () => {
    const base = page([track("a"), track("b")]);
    base.artists[0].albums.push({ name: "Vazio", tracks: [track("c")] });
    const next = removeLibraryTrack(base, "c");
    expect(next.artists[0].albums.map((album) => album.name)).toEqual(["Casa"]);
  });

  it("drops an artist left without albums", () => {
    const base = page([track("a"), track("b", { artist: "Outro" })]);
    const next = removeLibraryTrack(base, "a");
    expect(next.artists.map((artist) => artist.name)).toEqual(["Outro"]);
  });

  it("returns the same page for an unknown id", () => {
    const base = page([track("a")]);
    expect(removeLibraryTrack(base, "zz")).toBe(base);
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
