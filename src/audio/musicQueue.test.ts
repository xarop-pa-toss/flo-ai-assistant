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
