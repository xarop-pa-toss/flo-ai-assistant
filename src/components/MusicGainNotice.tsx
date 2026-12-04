import React, { useEffect } from "react";
import { fmt, pt } from "../ui/strings";

export interface MusicGainNoticeProps {
  currentGain: number;
  defaultGain: number;
  countdown: number;
  onUseDefault: () => void;
  onKeepCurrent: () => void;
  onDismiss: () => void;
}

function percent(gain: number): number {
  return Math.round(gain * 100);
}

/**
 * The single music prompt: current vs. default gain, with a client-owned
 * countdown. App decides where it lives: in the top notice area, floated above
 * an open drawer, or in the drawer's flow above the confirmation sheet. Escape
 * keeps the current gain (the same as the second button).
 */
export function MusicGainNotice({
  currentGain,
  defaultGain,
  countdown,
  onUseDefault,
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
  const fallback = percent(defaultGain);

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
        {fmt(pt.music.gainNotice, { current, default: fallback })}{" "}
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
          onClick={onUseDefault}
          className="border border-neutral-900 bg-white px-2 py-1 font-mono text-xs text-neutral-900 hover:bg-neutral-100 cursor-pointer"
        >
          {fmt(pt.music.useDefault, { default: fallback })}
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
