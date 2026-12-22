/**
 * Format a playback offset as a short clock: `m:ss`, or `h:mm:ss` from an hour
 * on. Missing, negative or non-finite values read as the start of the track.
 */
export function formatClock(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds < 0) {
    return "0:00";
  }
  const total = Math.floor(seconds);
  const hours = Math.floor(total / 3600);
  const minutes = Math.floor((total % 3600) / 60);
  const secs = total % 60;
  const two = (value: number) => String(value).padStart(2, "0");
  if (hours > 0) {
    return `${hours}:${two(minutes)}:${two(secs)}`;
  }
  return `${minutes}:${two(secs)}`;
}
