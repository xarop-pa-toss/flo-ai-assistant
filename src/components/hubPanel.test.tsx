import { describe, expect, it } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import { HubPanel } from "./HubPanel";

describe("HubPanel", () => {
  it("renders nothing while closed", () => {
    expect(renderToStaticMarkup(<HubPanel open={false} onClose={() => {}} />)).toBe("");
  });

  // The whole point of the hub is a link that leaves Flo; both attributes are
  // what make the browser open a new tab without handing it our window.
  it("renders every service as a new-tab anchor", () => {
    const markup = renderToStaticMarkup(<HubPanel open onClose={() => {}} />);
    expect(markup).toContain('target="_blank"');
    expect(markup).toContain('rel="noopener noreferrer"');
    expect(markup).toContain('href="https://flo.home"');
    expect(markup).toContain('href="https://music.home"');
  });

  it("shows the real name before the hostname, both readable", () => {
    const markup = renderToStaticMarkup(<HubPanel open onClose={() => {}} />);
    expect(markup.indexOf(">Flo<")).toBeLessThan(markup.indexOf(">flo.home<"));
    expect(markup).toContain("biblioteca e playlists");
  });

  it("offers the filter box with its caption", () => {
    const markup = renderToStaticMarkup(<HubPanel open onClose={() => {}} />);
    expect(markup).toContain('placeholder="filtrar…"');
    expect(markup).toContain("abre num separador novo");
  });
});
