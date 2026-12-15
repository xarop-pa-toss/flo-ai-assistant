/**
 * Whether the remote library track now playing is The Prodigy, the only thing
 * that swaps Flo's face for the shaved-head, green-mohawk variant.
 *
 * Remote library tracks carry the artist tag, so this reads the artist and not the
 * station id: a stream that happens to be playing Prodigy is not "my music
 * library", and the easter egg belongs to the library.
 */
export function isProdigyTrack(
  artist: string | null | undefined,
  label: string | null | undefined,
  kind: string | null | undefined
): boolean {
  if (kind !== "track") {
    return false;
  }
  const needle = "prodigy";
  const byArtist = (artist ?? "").toLowerCase().includes(needle);
  const byTitle = (label ?? "").toLowerCase().includes(needle);
  return byArtist || byTitle;
}
