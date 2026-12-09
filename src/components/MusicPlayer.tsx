import React from "react";
import type { MusicStatus } from "../audio/useMusicPlayer";
import { gainToPercent } from "../music/gain";
import { fmt, pt } from "../ui/strings";

export interface MusicPlayerProps {
  status: MusicStatus;
  /** Station or track caption; falls back to the tool's own label. */
  label: string;
  /** Fraction 0..1, mirrored from the player's applied volume. */
  currentGain: number;
  /** A whole percentage 0..100 from the slider. */
  onGainChange: (percent: number) => void;
  onStop: () => void;
}

/**
 * The music strip: what is playing, the volume the server owns and a stop
 * control. It stays monochrome and mono-spaced like the rest of the stage, and
 * the slider is a controlled input so a spoken "aumenta o volume" moves it
 * without a reload.
 */
export function MusicPlayer({
  status,
  label,
  currentGain,
  onGainChange,
  onStop,
}: MusicPlayerProps) {
  const percent = gainToPercent(currentGain);
  return (
    <div
      role="group"
      aria-label={pt.music.label}
      className="w-full border border-neutral-900 bg-white px-4 py-2 font-mono text-[11px] text-neutral-900 flex items-center gap-3"
    >
      <span className="text-[10px] uppercase tracking-wide text-neutral-500 shrink-0">
        {pt.music.label}
      </span>
      <span
        className="flex-1 min-w-0 truncate"
        title={label || pt.music.label}
      >
        {label || pt.music.label}
      </span>
      <input
        type="range"
        min={0}
        max={100}
        step={5}
        value={percent}
        disabled={status === "loading"}
        onChange={(event) => onGainChange(Number(event.target.value))}
        aria-label={pt.music.volumeAria}
        aria-valuetext={fmt(pt.music.volumeValue, { percent })}
        className="w-24 sm:w-32 shrink-0 accent-neutral-900 disabled:opacity-50"
      />
      <span className="w-8 text-right shrink-0">{percent}%</span>
      <button
        type="button"
        onClick={onStop}
        aria-label={pt.music.stopAria}
        className="border border-neutral-900 bg-white px-2 py-1 font-mono text-[11px] text-neutral-900 hover:bg-neutral-100 cursor-pointer shrink-0"
      >
        {pt.music.stop}
      </button>
    </div>
  );
}
