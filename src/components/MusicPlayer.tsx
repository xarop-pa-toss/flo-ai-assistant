import { Pause, Play, SkipBack, SkipForward } from "lucide-react";
import type { MusicStatus } from "../audio/useMusicPlayer";
import type { MusicFavourite } from "../api/client";
import { gainToPercent } from "../music/gain";
import { fmt, pt } from "../ui/strings";

export interface MusicPlayerProps {
  status: MusicStatus;
  /** Station caption; falls back to the tool's own label. */
  label: string;
  /** Track artist, when the source reported one; the station line when not. */
  artist?: string;
  /** True while the current track is paused. */
  paused?: boolean;
  /** Queue navigation state; both false for a lone track or station. */
  canPrevious?: boolean;
  canNext?: boolean;
  /** Fraction 0..1, mirrored from the player's applied volume. */
  currentGain: number;
  /** A whole percentage 0..100 from the slider. */
  onGainChange: (percent: number) => void;
  onStop: () => void;
  onPrevious?: () => void;
  onNext?: () => void;
  onTogglePause?: () => void;

  favourites?: MusicFavourite[];
  onToggleFavourite?: (fav: MusicFavourite) => void;
  onRemoveFavourite?: (fav: MusicFavourite) => void;
  /** Configured stream id of what is playing, or null for remote playback. */
  currentSource?: string | null;
}

/** Chips and icon buttons stay at the 40 px tap target floor. */
const TAP = "min-h-[40px] min-w-[40px]";

const ICON_BUTTON =
  "border border-neutral-900 bg-white text-neutral-900 hover:bg-neutral-100 " +
  "cursor-pointer shrink-0 flex items-center justify-center disabled:opacity-30 " +
  "disabled:cursor-default";

/**
 * The music strip: what is playing, transport (previous, pause/resume, next),
 * the volume the server owns and a stop control. It stays monochrome and
 * mono-spaced like the rest of the stage, and the slider is a controlled input
 * so a spoken "aumenta o volume" moves it without a reload.
 */
export function MusicPlayer({
  status,
  label,
  artist,
  paused = false,
  canPrevious = false,
  canNext = false,
  currentGain,
  onGainChange,
  onStop,
  onPrevious,
  onNext,
  onTogglePause,
  favourites = [],
  onToggleFavourite,
  currentSource = null,
}: MusicPlayerProps) {
  const percent = gainToPercent(currentGain);
  const favouriteSources = new Set(favourites.map((fav) => fav.source));
  const canPause = status === "playing" || paused;

  return (
    <div className="w-full">
      <div
        role="group"
        aria-label={pt.music.label}
        className="w-full border border-neutral-900 bg-white px-3 sm:px-4 py-2 font-mono text-[11px] text-neutral-900 flex items-center gap-2 sm:gap-3"
      >
        <span className="hidden sm:inline text-[10px] uppercase tracking-wide text-neutral-500 shrink-0">
          {pt.music.label}
        </span>
        <span
          className="flex-1 min-w-0 flex flex-col leading-tight gap-0.5"
          title={[label || pt.music.label, artist].filter(Boolean).join(" · ")}
        >
          <span className="line-clamp-2 break-words">
            {label || pt.music.label}
          </span>
          {artist && (
            <span className="truncate text-[10px] text-neutral-500">
              {artist}
            </span>
          )}
        </span>
        <span className="flex items-center gap-1 shrink-0">
          <button
            type="button"
            onClick={onPrevious}
            disabled={!onPrevious || !canPrevious}
            aria-label={pt.music.previousAria}
            className={`${ICON_BUTTON} ${TAP}`}
          >
            <SkipBack size={14} aria-hidden="true" />
          </button>
          <button
            type="button"
            onClick={onTogglePause}
            disabled={!onTogglePause || !canPause}
            aria-label={paused ? pt.music.resumeAria : pt.music.pauseAria}
            className={`${ICON_BUTTON} ${TAP}`}
          >
            {paused ? (
              <Play size={14} aria-hidden="true" />
            ) : (
              <Pause size={14} aria-hidden="true" />
            )}
          </button>
          <button
            type="button"
            onClick={onNext}
            disabled={!onNext || !canNext}
            aria-label={pt.music.nextAria}
            className={`${ICON_BUTTON} ${TAP}`}
          >
            <SkipForward size={14} aria-hidden="true" />
          </button>
        </span>
        {currentSource && onToggleFavourite && (
          <button
            type="button"
            onClick={() =>
              onToggleFavourite({
                source: currentSource,
                label: label || currentSource,
              })
            }
            aria-pressed={favouriteSources.has(currentSource)}
            aria-label={fmt(
              favouriteSources.has(currentSource)
                ? pt.music.removeAria
                : pt.music.favouriteAria,
              { label: label || currentSource }
            )}
            className={`${ICON_BUTTON} ${TAP}`}
          >
            <span aria-hidden="true">
              {favouriteSources.has(currentSource) ? "♥" : "♡"}
            </span>
          </button>
        )}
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
          className="w-16 sm:w-28 shrink-0 accent-neutral-900 disabled:opacity-50"
        />
        <span className="hidden sm:inline w-8 text-right shrink-0">
          {percent}%
        </span>
        <button
          type="button"
          onClick={onStop}
          aria-label={pt.music.stopAria}
          className={`border border-neutral-900 bg-white px-2 py-1 font-mono text-[11px] text-neutral-900 hover:bg-neutral-100 cursor-pointer shrink-0 ${TAP}`}
        >
          {pt.music.stop}
        </button>
      </div>
    </div>
  );
}
