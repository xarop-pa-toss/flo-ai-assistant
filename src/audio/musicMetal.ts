/**
 * How long the headbang runs. Three five-frame rotations at the avatar's
 * 145 ms stop-motion cadence: long enough to land as a joke, short enough that
 * it never delays the reply.
 */
export const HEADBANG_MS = 2200;

/**
 * Whether the station now playing is metal, which is the only thing that plays
 * the hidden headbang flipbook.
 *
 * The trigger is deliberately shallow: a station id or caption that says metal.
 * Genre inference would be guessing, and this easter egg must never fire for
 * music that is not actually metal.
 */
export function isMetalSource(
  sourceId: string | null | undefined,
  label?: string | null
): boolean {
  const needle = "metal";
  const id = (sourceId ?? "").toLowerCase();
  if (id.includes(needle)) {
    return true;
  }
  return (label ?? "").toLowerCase().includes(needle);
}
