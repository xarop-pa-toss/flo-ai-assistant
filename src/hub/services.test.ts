import { describe, expect, it } from "vitest";
import {
  HUB_SERVICES,
  filterServices,
  mergeServices,
  serviceHref,
  type HubService,
} from "./services";

const sample: HubService[] = [
  { host: "flo.home", name: "Flo", caption: "esta casa", tag: "assistente" },
  { host: "music.home", name: "Música", caption: "biblioteca", tag: "navidrome" },
  { host: "docs.home", name: "Documentação", caption: "notas da casa" },
  { host: "grafana.home", name: "Métricas", caption: "o que acontece", href: "http://grafana.home:3000/d" },
];

describe("serviceHref", () => {
  it("defaults to https on the hostname", () => {
    expect(serviceHref(sample[0])).toBe("https://flo.home");
  });

  it("keeps an explicit href, including scheme and port", () => {
    expect(serviceHref(sample[3])).toBe("http://grafana.home:3000/d");
  });
});

describe("filterServices", () => {
  it("keeps the operator's order when the query is empty", () => {
    expect(filterServices(sample, "")).toEqual(sample);
    expect(filterServices(sample, "   ")).toEqual(sample);
  });

  it("matches the name case-insensitively", () => {
    expect(filterServices(sample, "MÚSICA").map((s) => s.host)).toEqual([
      "music.home",
    ]);
  });

  it("ignores accents in both directions", () => {
    expect(filterServices(sample, "musica").map((s) => s.host)).toEqual([
      "music.home",
    ]);
    expect(filterServices(sample, "documentacao").map((s) => s.host)).toEqual([
      "docs.home",
    ]);
  });

  it("matches the hostname, caption, tag and URL", () => {
    expect(filterServices(sample, "grafana").map((s) => s.host)).toEqual([
      "grafana.home",
    ]);
    expect(filterServices(sample, "casa").map((s) => s.host)).toEqual([
      "flo.home",
      "docs.home",
    ]);
    expect(filterServices(sample, "navidrome").map((s) => s.host)).toEqual([
      "music.home",
    ]);
    expect(filterServices(sample, "3000").map((s) => s.host)).toEqual([
      "grafana.home",
    ]);
  });

  it("requires every token, in any order", () => {
    expect(filterServices(sample, "casa flo").map((s) => s.host)).toEqual([
      "flo.home",
    ]);
    expect(filterServices(sample, "flo casa").map((s) => s.host)).toEqual([
      "flo.home",
    ]);
    expect(filterServices(sample, "flo navidrome")).toEqual([]);
  });

  it("returns nothing when nothing matches", () => {
    expect(filterServices(sample, "zzz")).toEqual([]);
  });

  it("does not mutate the source list", () => {
    const source = [...sample];
    filterServices(source, "flo");
    expect(source).toEqual(sample);
  });
});

describe("HUB_SERVICES", () => {
  it("has one row per host, all https unless overridden", () => {
    const hosts = HUB_SERVICES.map((service) => service.host);
    expect(new Set(hosts).size).toBe(hosts.length);
    for (const service of HUB_SERVICES) {
      expect(service.name.trim()).not.toBe("");
      expect(service.caption.trim()).not.toBe("");
      expect(serviceHref(service)).toMatch(/^https?:\/\//);
    }
  });
});

describe("mergeServices", () => {
  it("keeps the hand-written row and its caption for a host Caddy already knows", () => {
    const merged = mergeServices(sample, ["FLO.home", "music.home"]);
    expect(merged.map((service) => service.host)).toEqual(
      sample.map((service) => service.host)
    );
    expect(merged[1].name).toBe("Música");
    expect(merged[1].caption).toBe("biblioteca");
  });

  it("appends unknown hosts alphabetically, with a caption that asks for one", () => {
    const merged = mergeServices(sample, ["photos.home", "docs.home", "books.home"]);
    expect(merged.slice(sample.length).map((service) => service.host)).toEqual([
      "books.home",
      "photos.home",
    ]);
    expect(merged[sample.length].name).toBe("Books");
    expect(merged[sample.length].caption).toBe("descoberto no caddy");
    expect(merged[sample.length].tag).toBe("caddy");
  });

  it("ignores blanks, duplicates and repeated runs", () => {
    const once = mergeServices(sample, ["photos.home", "photos.home", "", "  "]);
    const twice = mergeServices(once, ["photos.home"]);
    expect(twice).toHaveLength(sample.length + 1);
    expect(twice[twice.length - 1].host).toBe("photos.home");
  });

  it("does not mutate the hand-written list", () => {
    const before = [...sample];
    mergeServices(sample, ["photos.home"]);
    expect(sample).toEqual(before);
  });

  it("leaves a service discoverable by its hostname and its new tag", () => {
    const merged = mergeServices(sample, ["photos.home"]);
    expect(filterServices(merged, "photos")).toHaveLength(1);
    expect(filterServices(merged, "caddy")).toHaveLength(1);
  });
});
