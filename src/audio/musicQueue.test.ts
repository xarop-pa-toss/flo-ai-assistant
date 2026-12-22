import { describe, expect, it } from "vitest";
import { readMusicPlayDetail } from "./useMusicPlayer";

/**
 * The album queue comes straight from a model tool result, so the reader must
 * drop anything that is not a usable signed URL instead of handing garbage to
 * the audio element.
 */
describe("readMusicPlayDetail queue", () => {
  it("keeps well-formed queued tracks in order", () => {
    const detail = readMusicPlayDetail({
      kind: "track",
      url: "/api/music/remote/t1?t=a",
      title: "Intro",
      queue: [
        { url: "/api/music/remote/t2?t=b", label: "Shalom — C-Mon & Kypski", title: "Shalom", artist: "C-Mon & Kypski" },
        { url: "/api/music/remote/t3?t=c", title: "Air Play" },
      ],
    });
    expect(detail?.queue).toEqual([
      { url: "/api/music/remote/t2?t=b", label: "Shalom — C-Mon & Kypski", title: "Shalom", artist: "C-Mon & Kypski" },
      { url: "/api/music/remote/t3?t=c", title: "Air Play" },
    ]);
  });

  it("drops entries without a url and non-object entries", () => {
    const detail = readMusicPlayDetail({
      url: "/api/music/remote/t1?t=a",
      queue: [null, "oops", { label: "no url" }, { url: "  " }, { url: "/api/music/remote/t2?t=b" }],
    });
    expect(detail?.queue).toEqual([{ url: "/api/music/remote/t2?t=b" }]);
  });

  it("omits the queue when nothing survives", () => {
    const detail = readMusicPlayDetail({
      url: "/api/music/remote/t1?t=a",
      queue: [{ label: "no url" }],
    });
    expect(detail?.queue).toBeUndefined();
  });

  it("caps an absurd queue", () => {
    const queue = Array.from({ length: 700 }, (_, i) => ({ url: `/api/music/remote/t${i}?t=x` }));
    const detail = readMusicPlayDetail({ url: "/api/music/remote/t0?t=x", queue });
    expect(detail?.queue).toHaveLength(500);
  });

  it("still parses a single track without a queue", () => {
    const detail = readMusicPlayDetail({ url: "/api/music/remote/t1?t=a", title: "Intro" });
    expect(detail?.queue).toBeUndefined();
    expect(detail?.url).toBe("/api/music/remote/t1?t=a");
  });
});

import { tracksFromDetail, upcomingFromTracks } from "./useMusicPlayer";

describe("tracksFromDetail", () => {
  it("makes the current track the head and album tracks plain tracks after it", () => {
    const tracks = tracksFromDetail({
      kind: "track",
      url: "/api/music/remote/t1?t=a",
      label: "Intro — C-Mon & Kypski",
      title: "Intro",
      artist: "C-Mon & Kypski",
      source: { id: "radio-pt-x" },
      queue: [
        { url: "/api/music/remote/t2?t=b", label: "Shalom — C-Mon & Kypski", title: "Shalom", artist: "C-Mon & Kypski" },
      ],
    });
    expect(tracks).toHaveLength(2);
    expect(tracks[0].kind).toBe("track");
    expect(tracks[0].sourceId).toBe("radio-pt-x");
    expect(tracks[1].kind).toBe("track");
    expect(tracks[1].sourceId).toBeNull();
    expect(tracks[1].label).toBe("Shalom — C-Mon & Kypski");
  });

  it("treats a station or non-track detail as a stream with no queue", () => {
    const tracks = tracksFromDetail({ url: "/api/music/stream/x", kind: "stream", source: { id: "somafm-groovesalad" } });
    expect(tracks).toHaveLength(1);
    expect(tracks[0].kind).toBe("stream");
    expect(tracks[0].sourceId).toBe("somafm-groovesalad");
  });

  it("drops queued entries with an empty url", () => {
    const tracks = tracksFromDetail({
      url: "/api/music/remote/t1?t=a",
      queue: [{ url: "   " }, { url: "/api/music/remote/t2?t=b" }],
    });
    expect(tracks).toHaveLength(2);
    expect(tracks[1].url).toBe("/api/music/remote/t2?t=b");
  });
});

describe("upcomingFromTracks", () => {
  const tracks = tracksFromDetail({
    url: "/t1",
    queue: [{ url: "/t2", label: "B" }, { url: "/t3", label: "C" }],
  });

  it("lists only the tracks after the current index", () => {
    expect(upcomingFromTracks(tracks, 0).map((item) => item.url)).toEqual(["/t2", "/t3"]);
    expect(upcomingFromTracks(tracks, 1).map((item) => item.url)).toEqual(["/t3"]);
    expect(upcomingFromTracks(tracks, 2)).toEqual([]);
  });
});

import { readMusicQueueItems } from "./useMusicPlayer";

describe("readMusicQueueItems", () => {
  it("reads the queue tool detail items", () => {
    expect(
      readMusicQueueItems({
        kind: "queue",
        count: 1,
        items: [
          {
            url: "/api/music/remote/navidrome:t1?t=abc",
            label: "Intro — C-Mon & Kypski",
            title: "Intro",
            artist: "C-Mon & Kypski",
          },
        ],
      })
    ).toEqual([
      {
        url: "/api/music/remote/navidrome:t1?t=abc",
        label: "Intro — C-Mon & Kypski",
        title: "Intro",
        artist: "C-Mon & Kypski",
      },
    ]);
  });

  it("returns null without a usable item", () => {
    expect(readMusicQueueItems({ items: [{ url: "  " }] })).toBeNull();
    expect(readMusicQueueItems({})).toBeNull();
    expect(readMusicQueueItems(null)).toBeNull();
  });
});
