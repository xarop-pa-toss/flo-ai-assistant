/**
 * Volume arithmetic shared by the music player and its server-confirmed level.
 *
 * The server stores the member's music gain as a fraction (0..1) and the UI
 * shows it as a whole percentage. Everything here is pure and total: an
 * absent, malformed or out-of-range value degrades to silence/zero instead of
 * throwing, because tool details are opaque server payloads.
 */

/** Read the member's stored gain from a `music.play`-shaped detail. */
export function readServerGain(detail: unknown): number | null {
  if (typeof detail !== "object" || detail === null) {
    return null;
  }
  const gain = (detail as Record<string, unknown>).currentGain;
  if (typeof gain !== "number" || !Number.isFinite(gain)) {
    return null;
  }
  if (gain < 0 || gain > 1) {
    return null;
  }
  return gain;
}

/** An integer 0..100; a non-finite percentage is silent. */
export function clampPercent(percent: number): number {
  if (!Number.isFinite(percent)) {
    return 0;
  }
  return Math.min(100, Math.max(0, Math.round(percent)));
}

/** Fraction 0..1 to a whole percentage, clamped to the slider's range. */
export function gainToPercent(gain: number): number {
  return clampPercent(gain * 100);
}

/** Whole percentage to a fraction 0..1; exact round-trip for 0..100. */
export function percentToGain(percent: number): number {
  return clampPercent(percent) / 100;
}

/**
 * Move a gain by `delta`, clamped to 0..1 and rounded to a whole percentage so
 * repeated voice steps land on the same values the slider shows.
 */
export function stepGain(gain: number, delta: number): number {
  const base = Number.isFinite(gain) ? gain : 0;
  const step = Number.isFinite(delta) ? delta : 0;
  return clampPercent(Math.round((base + step) * 100)) / 100;
}
