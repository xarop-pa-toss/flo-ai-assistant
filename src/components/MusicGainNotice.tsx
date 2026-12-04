import React, { useEffect } from "react";
import { fmt, pt } from "../ui/strings";

export interface MusicGainNoticeProps {
  /** "default": offer the session default; "jump": confirm a large change. */
  kind: "default" | "jump";
  currentGain: number;
  targetGain: number;
  countdown: number;
  /** Affirmative action: use the default or apply the new volume. */
  onApplyTarget: () => void;
  onKeepCurrent: () => void;
  onDismiss: () => void;
}

function percent(gain: number): number {
  return Math.round(gain * 100);
}

/**
 * The single music prompt: current vs. offered gain, with a client-owned
 * countdown. App decides where it lives: in the top notice area, floated above
 * an open drawer, or in the drawer's flow above the confirmation sheet.
 *
 * Both kinds keep the current volume on Escape and on timeout; the difference
 * is the affirmative button (default gain vs. a large jump).
 */
export function MusicGainNotice({
  kind,
  currentGain,
  targetGain,
  countdown,
  onApplyTarget,
  onKeepCurrent,
  onDismiss,
}: MusicGainNoticeProps) {
  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === "Escape") {
        event.preventDefault();
        onDismiss();
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [onDismiss]);

  const current = percent(currentGain);
  const target = percent(targetGain);
  const question =
    kind === "jump"
      ? fmt(pt.music.gainJump, { current, next: target })
      : fmt(pt.music.gainNotice, { current, default: target });

  return (
    <div
      role="group"
      aria-label={pt.music.noticeAria}
      className="w-full border border-neutral-900 bg-white px-4 py-2 font-mono text-xs text-neutral-900 flex flex-col sm:flex-row sm:items-center gap-2"
    >
      <span className="text-[10px] uppercase tracking-wide text-neutral-500 shrink-0">
        {pt.music.label}
      </span>
      <p className="flex-1 leading-snug">
        {question}{" "}
        <span
          aria-live="polite"
          aria-label={fmt(pt.music.countdownAria, { seconds: countdown })}
          className="text-neutral-500"
        >
          {fmt(pt.music.countdown, { seconds: countdown })}
        </span>
      </p>
      <div className="flex items-center gap-2 shrink-0">
        <button
          type="button"
          onClick={onApplyTarget}
          className="border border-neutral-900 bg-white px-2 py-1 font-mono text-xs text-neutral-900 hover:bg-neutral-100 cursor-pointer"
        >
          {kind === "jump"
            ? fmt(pt.music.applyGain, { next: target })
            : fmt(pt.music.useDefault, { default: target })}
        </button>
        <button
          type="button"
          onClick={onKeepCurrent}
          className="border border-neutral-900 bg-white px-2 py-1 font-mono text-xs text-neutral-900 hover:bg-neutral-100 cursor-pointer"
        >
          {fmt(pt.music.keepCurrent, { current })}
        </button>
      </div>
    </div>
  );
}
