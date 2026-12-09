import React, { useState, useEffect, useRef } from "react";
import {
  AvatarFrameKey,
  AvatarMode,
  LiveConnectionStatus,
} from "../types";
import { fmt, pt } from "../ui/strings";

export const AVATAR_FRAMES: Record<
  AvatarFrameKey,
  { src: string; label: string }
> = {
  base: {
    src: "/assets/aistudio/flo_body.png",
    label: pt.avatar.frames.base,
  },
  talk_mid: {
    src: "/assets/aistudio/flo_talk_mid.png",
    label: pt.avatar.frames.talk_mid,
  },
  talk_open: {
    src: "/assets/aistudio/flo_talk_open.png",
    label: pt.avatar.frames.talk_open,
  },
  talk_o: {
    src: "/assets/aistudio/flo_talk_o.png",
    label: pt.avatar.frames.talk_o,
  },
  listening: {
    src: "/assets/aistudio/flo_listening.png",
    label: pt.avatar.frames.listening,
  },
  thinking: {
    src: "/assets/aistudio/flo_thinking.png",
    label: pt.avatar.frames.thinking,
  },
};

export interface SelectAvatarFrameInput {
  mode: AvatarMode;
  tick: number;
  outputRms?: number | null;
  micRms?: number;
}

export function selectAvatarFrame({
  mode,
  tick,
  outputRms,
  micRms = 0,
}: SelectAvatarFrameInput): AvatarFrameKey {
  if (mode === "speaking" && outputRms != null) {
    // Intentionally choppy, flipbook-style viseme stepping
    if (outputRms < 0.018) {
      return "base";
    }
    if (outputRms < 0.055) {
      return tick % 3 === 0 ? "talk_o" : "talk_mid";
    }
    if (outputRms < 0.11) {
      return tick % 2 === 0 ? "talk_mid" : "talk_open";
    }
    return tick % 4 === 0 ? "talk_o" : "talk_open";
  }

  if (mode === "thinking") {
    // Alternate slightly between thinking and an attentive blink every ~2.6s
    return tick % 18 === 0 ? "listening" : "thinking";
  }

  if (mode === "listening") {
    // React when user's voice hits the microphone or blink warmly every few beats
    if (micRms > 0.035) {
      return tick % 6 === 0 ? "listening" : "base";
    }
    return tick % 24 === 0 || tick % 24 === 1 ? "listening" : "base";
  }

  // Idle mode: mostly base smile with an occasional stop-motion blink. The
  // closed-eye frame is held for two ticks (290 ms): one 145 ms tick read as a
  // jolt rather than a blink.
  return tick % 52 === 0 || tick % 52 === 1 ? "listening" : "base";
}

/**
 * The discrete stop-motion step applied to one frame. The 0.5° tilt belongs to
 * the listening pose only while Flo is actually listening: the idle blink
 * reuses the closed-eye frame, and tilting the whole drawing for one blink
 * frame made the avatar appear to rotate.
 */
export function frameOffsetClass(
  frame: AvatarFrameKey,
  mode: AvatarMode
): string {
  if (frame === "talk_open") {
    return "translate-y-[-2px]";
  }
  if (frame === "thinking") {
    return "translate-y-[-1px] rotate-[-0.5deg]";
  }
  if (frame === "listening" && mode === "listening") {
    return "rotate-[0.5deg]";
  }
  return "translate-y-0";
}

export interface AvatarStageProps {
  avatarMode: AvatarMode;
  connectionStatus: LiveConnectionStatus;
  manualFrameOverride: AvatarFrameKey | null;
  outputAnalyserRef: React.RefObject<AnalyserNode | null>;
  micRmsRef: React.RefObject<number>;
  isMicActive: boolean;
  onToggleMic: () => void;
  onFrameChange?: (frame: AvatarFrameKey) => void;
  /** Lock-screen usage renders Flo as a decorative, non-interactive stage. */
  interactive?: boolean;
  /**
   * `compact` keeps Flo decorative but small, so the lock screen shows the
   * identity picker and the PIN pad without scrolling on a phone.
   */
  size?: "default" | "compact";
}

export function AvatarStage({
  avatarMode,
  connectionStatus,
  manualFrameOverride,
  size = "default",
  outputAnalyserRef,
  micRmsRef,
  isMicActive,
  onToggleMic,
  onFrameChange,
  interactive = true,
}: AvatarStageProps) {
  const [currentFrame, setCurrentFrame] = useState<AvatarFrameKey>("base");

  const avatarModeRef = useRef<AvatarMode>(avatarMode);
  const manualOverrideRef = useRef<AvatarFrameKey | null>(manualFrameOverride);
  const onFrameChangeRef = useRef(onFrameChange);
  const tickCountRef = useRef<number>(0);

  useEffect(() => {
    avatarModeRef.current = avatarMode;
  }, [avatarMode]);

  useEffect(() => {
    manualOverrideRef.current = manualFrameOverride;
  }, [manualFrameOverride]);

  useEffect(() => {
    onFrameChangeRef.current = onFrameChange;
  }, [onFrameChange]);

  useEffect(() => {
    onFrameChangeRef.current?.(currentFrame);
  }, [currentFrame]);

  // Preload all expression frames so choppy swaps have zero flicker
  useEffect(() => {
    Object.values(AVATAR_FRAMES).forEach((frame) => {
      const img = new Image();
      img.src = frame.src;
    });
  }, []);

  // CHOPPY STOP-MOTION ANIMATION SEQUENCER (~7 FPS / 145ms per discrete frame step)
  useEffect(() => {
    const timeDomainBuf = new Uint8Array(256);

    const interval = window.setInterval(() => {
      tickCountRef.current += 1;
      const tick = tickCountRef.current;

      if (manualOverrideRef.current) {
        setCurrentFrame(manualOverrideRef.current);
        return;
      }

      const mode = avatarModeRef.current;
      let outputRms: number | null = null;

      if (mode === "speaking" && outputAnalyserRef.current) {
        outputAnalyserRef.current.getByteTimeDomainData(timeDomainBuf);
        let sumSq = 0;
        for (let i = 0; i < timeDomainBuf.length; i++) {
          const norm = (timeDomainBuf[i] - 128) / 128;
          sumSq += norm * norm;
        }
        outputRms = Math.sqrt(sumSq / timeDomainBuf.length);
      }

      setCurrentFrame(
        selectAvatarFrame({
          mode,
          tick,
          outputRms,
          micRms: micRmsRef.current,
        })
      );
    }, 145);

    return () => window.clearInterval(interval);
  }, [outputAnalyserRef, micRmsRef]);

  const statusText =
    manualFrameOverride !== null
      ? fmt(pt.avatar.status.previewing, {
          label: AVATAR_FRAMES[manualFrameOverride].label,
        })
      : connectionStatus === "connecting"
      ? pt.avatar.status.connecting
      : avatarMode === "speaking"
      ? pt.avatar.status.speaking
      : avatarMode === "thinking"
      ? pt.avatar.status.thinking
      : avatarMode === "listening"
      ? pt.avatar.status.listening
      : pt.avatar.status.idle;

  // Subtle discrete step offset for authentic choppy stop-motion character movement
  const frameStepOffset = frameOffsetClass(currentFrame, avatarMode);

  return (
    <main className="flex-1 flex flex-col items-center justify-center px-6 w-full max-w-2xl">
      <div
        onClick={interactive ? onToggleMic : undefined}
        role={interactive ? "button" : undefined}
        tabIndex={interactive ? 0 : undefined}
        onKeyDown={
          interactive
            ? (e) => {
                if (e.key === "Enter" || e.key === " ") {
                  e.preventDefault();
                  onToggleMic();
                }
              }
            : undefined
        }
        aria-label={
          interactive
            ? isMicActive
              ? pt.avatar.stopListening
              : pt.avatar.startListening
            : undefined
        }
        aria-hidden={interactive ? undefined : true}
        className={`relative rounded-2xl p-2 ${
          interactive
            ? "group cursor-pointer focus:outline-none focus-visible:ring-2 focus-visible:ring-neutral-900"
            : "pointer-events-none"
        }`}
      >
        <div
          className={`${
            size === "compact" ? "w-28 sm:w-32" : "w-64 sm:w-72 md:w-80"
          } aspect-[654/942] bg-white flex items-center justify-center ${frameStepOffset}`}
        >
          <img
            src={AVATAR_FRAMES[currentFrame].src}
            alt={`Flo (${AVATAR_FRAMES[currentFrame].label})`}
            className="w-full h-full object-contain pointer-events-none"
            referrerPolicy="no-referrer"
          />
        </div>
      </div>

      {/* Quiet Minimalist State Caption */}
      {interactive && (
        <p className="mt-4 font-mono text-xs tracking-wide text-neutral-500 h-5">
          {statusText}
        </p>
      )}
    </main>
  );
}
