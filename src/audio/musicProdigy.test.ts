import { describe, expect, it } from "vitest";
import { isProdigyTrack } from "./musicProdigy";

/**
 * The variant is for the operator's own Prodigy tracks from the remote library,
 * tagged with the artist. A radio stream that happens to be playing them must keep the normal face:
 * the brief is "while The Prodigy is playing from my music library".
 */
describe("isProdigyTrack", () => {
  it("recognises a remote library track by its artist tag", () => {
    expect(isProdigyTrack("The Prodigy", "Firestarter", "track")).toBe(true);
    expect(isProdigyTrack("the prodigy", "Breathe", "track")).toBe(true);
  });

  it("recognises a track whose title names the band", () => {
    expect(isProdigyTrack("", "The Prodigy - Smack My Bitch Up", "track")).toBe(true);
    expect(isProdigyTrack(null, undefined, "track")).toBe(false);
  });

  it("never fires for a stream, and never by accident", () => {
    expect(isProdigyTrack("The Prodigy", "Firestarter", "stream")).toBe(false);
    expect(isProdigyTrack("Prodigal Sons", "Firestarter", "track")).toBe(false);
    expect(isProdigyTrack("Portishead", "Glory Box", "track")).toBe(false);
  });
});
