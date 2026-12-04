import { useCallback, useEffect, useRef, useState } from "react";

/**
 * Music playback for the `music.play` / `music.stop` tool results.
 *
 * State machine
 * ─────────────
 *   idle ──play(url, gainNotice=false)──▶ loading ──audio.play()──▶ playing
 *                                              └─NotAllowedError──▶ blocked
 *                                              └─other error──────▶ error
 *
 *   idle ──play(url, gainNotice=true, unresolved)──▶ loading + askGain
 *          askGain ──5 s countdown──▶ chooseGain(defaultGain) ──▶ loading ──▶ playing
 *          askGain ──[ usar ] / [ manter ] / Escape──▶ loading ──▶ playing
 *
 *   any ──stop() / unmount / lock (caller calls stop)──▶ idle
 *
 * The 5-second countdown is client-owned. The gain question is asked at most
 * once per page session: `gainResolvedRef` is set by the first decision (or by
 * the first play that carries no notice), and every later `music.play` reuses
 * the chosen gain without showing the notice again. `enableOnTap` retries the
 * exact action the browser refused so an autoplay block can be recovered from
 * a real user gesture.
 */

export type MusicStatus = "idle" | "loading" | "playing" | "blocked" | "error";

/** The `detail` object of a `music.play` tool result. */
export interface MusicPlayDetail {
  kind?: string;
  url: string;
  label?: string;
  title?: string;
  artist?: string;
  currentGain?: number;
  defaultGain?: number;
  gainNotice?: boolean;
}

export interface UseMusicPlayerResult {
  status: MusicStatus;
  label: string;
  /** Fraction 0..1, formatted as a percentage by the caller. */
  currentGain: number;
  /** Fraction 0..1, formatted as a percentage by the caller. */
  defaultGain: number;
  askGain: boolean;
  /** Seconds left before the default gain is applied. */
  countdown: number;
  play: (detail: MusicPlayDetail) => void;
  stop: () => void;
  /** Apply a gain the server reports from `music.set_gain`. */
  setGain: (gain: number) => void;
  /** Forget the once-per-session decision and the last server gain. */
  resetGainMemory: () => void;
  chooseGain: (gain: number) => void;
  dismissGain: () => void;
  enableOnTap: () => void;
}

const DEFAULT_GAIN = 0.25;
const FULL_GAIN = 1;
const GAIN_NOTICE_SECONDS = 5;

function clampGain(value: number | undefined, fallback: number): number {
  if (typeof value !== "number" || !Number.isFinite(value)) {
    return fallback;
  }
  return Math.min(1, Math.max(0, value));
}

function isNotAllowed(err: unknown): boolean {
  return (
    typeof err === "object" &&
    err !== null &&
    (err as { name?: unknown }).name === "NotAllowedError"
  );
}

/**
 * Validate/normalize the opaque tool `detail` field. Returns null when there
 * is no playable URL, so callers can ignore stale or partial results.
 */
export function readMusicPlayDetail(value: unknown): MusicPlayDetail | null {
  if (typeof value !== "object" || value === null) {
    return null;
  }
  const record = value as Record<string, unknown>;
  const url = typeof record.url === "string" ? record.url.trim() : "";
  if (!url) {
    return null;
  }
  const detail: MusicPlayDetail = { url };
  if (typeof record.kind === "string") {
    detail.kind = record.kind;
  }
  if (typeof record.label === "string") {
    detail.label = record.label;
  }
  if (typeof record.title === "string") {
    detail.title = record.title;
  }
  if (typeof record.artist === "string") {
    detail.artist = record.artist;
  }
  if (typeof record.currentGain === "number" && Number.isFinite(record.currentGain)) {
    detail.currentGain = record.currentGain;
  }
  if (typeof record.defaultGain === "number" && Number.isFinite(record.defaultGain)) {
    detail.defaultGain = record.defaultGain;
  }
  if (typeof record.gainNotice === "boolean") {
    detail.gainNotice = record.gainNotice;
  }
  return detail;
}

function createAudioElement(): HTMLAudioElement {
  const audio = new Audio();
  // Never fetch a source the user did not ask to play.
  audio.preload = "none";
  return audio;
}

export function useMusicPlayer(): UseMusicPlayerResult {
  const [status, setStatus] = useState<MusicStatus>("idle");
  const [label, setLabel] = useState("");
  const [currentGain, setCurrentGain] = useState(FULL_GAIN);
  const [defaultGain, setDefaultGain] = useState(DEFAULT_GAIN);
  const [askGain, setAskGain] = useState(false);
  const [countdown, setCountdown] = useState(GAIN_NOTICE_SECONDS);

  const audioRef = useRef<HTMLAudioElement | null>(null);
  const countdownTimerRef = useRef<number | null>(null);
  /** The action a browser autoplay refusal is waiting to retry. */
  const pendingActionRef = useRef<{ url: string; gain: number } | null>(null);
  /** The play detail currently waiting for a gain decision. */
  const pendingAskRef = useRef<{ url: string } | null>(null);
  /** Once-per-page-session guard for the gain notice. */
  const gainResolvedRef = useRef(false);
  const chosenGainRef = useRef<number | null>(null);
  /** The gain the server last reported; a change outranks the local choice. */
  const lastServerGainRef = useRef<number | null>(null);
  /** Invalidates a late play() settlement after stop/new play/unmount. */
  const playEpochRef = useRef(0);

  const currentGainRef = useRef(currentGain);
  const defaultGainRef = useRef(defaultGain);
  currentGainRef.current = currentGain;
  defaultGainRef.current = defaultGain;

  const clearCountdown = useCallback(() => {
    if (countdownTimerRef.current !== null) {
      window.clearInterval(countdownTimerRef.current);
      countdownTimerRef.current = null;
    }
  }, []);

  const getAudio = useCallback((): HTMLAudioElement => {
    if (audioRef.current) {
      return audioRef.current;
    }
    const audio = createAudioElement();
    audio.addEventListener("ended", () => setStatus("idle"));
    audio.addEventListener("error", () => {
      // A cleared source (stop) is not an error the household should see.
      if (audio.getAttribute("src")) {
        setStatus("error");
      }
    });
    audioRef.current = audio;
    return audio;
  }, []);

  const beginPlayback = useCallback(
    (url: string, gain: number) => {
      const epoch = playEpochRef.current + 1;
      playEpochRef.current = epoch;
      pendingActionRef.current = null;
      const audio = getAudio();
      audio.src = url;
      audio.volume = clampGain(gain, DEFAULT_GAIN);
      setStatus("loading");
      void audio.play().then(
        () => {
          if (playEpochRef.current !== epoch) {
            return;
          }
          setStatus("playing");
        },
        (err: unknown) => {
          if (playEpochRef.current !== epoch) {
            return;
          }
          if (isNotAllowed(err)) {
            // Remember the exact action: enableOnTap retries it from a gesture.
            pendingActionRef.current = { url, gain };
            setStatus("blocked");
            return;
          }
          setStatus("error");
        }
      );
    },
    [getAudio]
  );

  const chooseGain = useCallback(
    (gain: number) => {
      clearCountdown();
      setAskGain(false);
      const next = clampGain(gain, defaultGainRef.current);
      gainResolvedRef.current = true;
      chosenGainRef.current = next;
      setCurrentGain(next);
      const pending = pendingAskRef.current;
      pendingAskRef.current = null;
      if (pending) {
        beginPlayback(pending.url, next);
      }
    },
    [beginPlayback, clearCountdown]
  );

  /** Latest chooseGain for the interval closure. */
  const chooseGainRef = useRef(chooseGain);
  chooseGainRef.current = chooseGain;

  const startCountdown = useCallback(
    (fallbackGain: number) => {
      clearCountdown();
      setCountdown(GAIN_NOTICE_SECONDS);
      let remaining = GAIN_NOTICE_SECONDS;
      countdownTimerRef.current = window.setInterval(() => {
        remaining -= 1;
        if (remaining <= 0) {
          clearCountdown();
          // Timed out: apply the default gain and start playback.
          chooseGainRef.current(fallbackGain);
          return;
        }
        setCountdown(remaining);
      }, 1000);
    },
    [clearCountdown]
  );

  const play = useCallback(
    (detail: MusicPlayDetail) => {
      const url = detail.url.trim();
      if (!url) {
        setStatus("error");
        return;
      }
      const nextCurrent = clampGain(detail.currentGain, FULL_GAIN);
      const nextDefault = clampGain(detail.defaultGain, DEFAULT_GAIN);
      // Only a gain the server *changed* since the last play outranks the
      // remembered choice. The once-per-session prompt decision binds plays
      // that still report the same server gain.
      const serverGainChanged =
        detail.currentGain !== undefined &&
        (lastServerGainRef.current === null ||
          nextCurrent !== lastServerGainRef.current);
      if (detail.currentGain !== undefined) {
        lastServerGainRef.current = nextCurrent;
      }
      clearCountdown();
      setAskGain(false);
      pendingActionRef.current = null;
      pendingAskRef.current = null;
      setLabel(detail.label?.trim() ?? "");
      setDefaultGain(nextDefault);

      if (detail.gainNotice === true && !gainResolvedRef.current) {
        // Do not start audio until the household answers or the timer expires.
        setCurrentGain(nextCurrent);
        pendingAskRef.current = { url };
        setStatus("loading");
        setAskGain(true);
        startCountdown(nextDefault);
        return;
      }

      gainResolvedRef.current = true;
      const gain = serverGainChanged
        ? nextCurrent
        : chosenGainRef.current ?? nextCurrent;
      chosenGainRef.current = gain;
      setCurrentGain(gain);
      beginPlayback(url, gain);
    },
    [beginPlayback, clearCountdown, startCountdown]
  );

  const stop = useCallback(() => {
    clearCountdown();
    playEpochRef.current += 1;
    pendingActionRef.current = null;
    pendingAskRef.current = null;
    setAskGain(false);
    setStatus("idle");
    setLabel("");
    const audio = audioRef.current;
    if (audio) {
      audio.pause();
      audio.removeAttribute("src");
      // Releases the network stream; a cleared source is not an error state.
      audio.load();
    }
  }, [clearCountdown]);

  const setGain = useCallback((gain: number) => {
    const next = clampGain(gain, defaultGainRef.current);
    gainResolvedRef.current = true;
    chosenGainRef.current = next;
    lastServerGainRef.current = next;
    setCurrentGain(next);
    const audio = audioRef.current;
    if (audio) {
      audio.volume = next;
    }
  }, []);

  const resetGainMemory = useCallback(() => {
    gainResolvedRef.current = false;
    chosenGainRef.current = null;
    lastServerGainRef.current = null;
  }, []);

  const dismissGain = useCallback(() => {
    // Escape keeps the gain Flo already had, and counts as the one decision.
    chooseGainRef.current(currentGainRef.current);
  }, []);

  const enableOnTap = useCallback(() => {
    const pending = pendingActionRef.current;
    if (!pending) {
      return;
    }
    beginPlayback(pending.url, pending.gain);
  }, [beginPlayback]);

  // Unmount: no timer, no source, no live element.
  useEffect(() => {
    return () => {
      clearCountdown();
      playEpochRef.current += 1;
      pendingActionRef.current = null;
      pendingAskRef.current = null;
      const audio = audioRef.current;
      audioRef.current = null;
      if (audio) {
        audio.pause();
        audio.removeAttribute("src");
        audio.load();
      }
    };
  }, [clearCountdown]);

  return {
    status,
    label,
    currentGain,
    defaultGain,
    askGain,
    countdown,
    play,
    stop,
    setGain,
    resetGainMemory,
    chooseGain,
    dismissGain,
    enableOnTap,
  };
}
