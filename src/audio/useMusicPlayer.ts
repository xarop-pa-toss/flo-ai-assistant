import { useCallback, useEffect, useRef, useState } from "react";
import { readServerGain } from "../music/gain";
import {
  SYSTEM_OUTPUT_DEVICE_ID,
  applyOutputDevice,
} from "./outputDevice";

/**
 * Music playback for the `music.play` / `music.stop` tool results.
 *
 * The server owns the member's stored level: `music.play` supplies
 * `detail.currentGain`, `music.set_gain` confirms a new one and
 * `POST /api/music/gain` persists a slider move. The browser still applies it
 * through `audio.volume` plus one in-memory gain for the page session, and
 * `detail.defaultGain` remains the fallback for details without a stored
 * level (older server, guests).
 *
 * State machine
 * ─────────────
 *   idle ──play()──▶ loading ──audio.play()──▶ playing
 *                        └─NotAllowedError──▶ blocked
 *                        └─other error──────▶ error
 *
 *   play() with a server-supplied currentGain: adopt it and play, no prompt.
 *
 *   play() without currentGain, current > defaultGain + 0.05, no decision yet:
 *     loading + prompt(default) ──5 s / [ usar ]──────────▶ loading ──▶ playing (default)
 *                               ──[ manter ] / Escape────▶ loading ──▶ playing (current)
 *
 *   setGain() with |new − currentGain| > 0.3:
 *     prompt(jump) ──5 s / [ manter ] / Escape──▶ unchanged
 *                  ──[ aplicar ]───────────────▶ new volume
 *
 *   applyGainFromServer() ──▶ new volume, never asks (slider save confirmed)
 *
 *   any ──stop() / lock / unmount──▶ idle (gain memory is reset by the caller)
 *
 * The default prompt is asked at most once per session, and only when the
 * current gain sits above the default: the first play of a session starts at
 * `defaultGain` without asking, and a server-supplied level answers the
 * question by itself. A jump prompt never stops playback; it only defers a
 * large volume change. `enableOnTap` retries the exact action the browser
 * refused so an autoplay block can be recovered from a real user gesture.
 */

export type MusicStatus = "idle" | "loading" | "playing" | "blocked" | "error";

export type MusicGainPromptKind = "default" | "jump";

/** A client-side gain question with its two candidate volumes (0..1). */
export interface MusicGainPrompt {
  kind: MusicGainPromptKind;
  /** The volume in force when the question opened. */
  current: number;
  /** The volume the affirmative button applies. */
  target: number;
}

/** One track queued after the current one (album playback). */
export interface MusicPlayQueueItem {
  url: string;
  label?: string;
  title?: string;
  artist?: string;
}

/** The `detail` object of a `music.play` tool result. */
export interface MusicPlayDetail {
  kind?: string;
  url: string;
  label?: string;
  title?: string;
  artist?: string;
  defaultGain?: number;
  /** The member's stored level (0..1); absent for guests/older servers. */
  currentGain?: number;
  /**
   * Configured stream id for a radio station; absent for remote library tracks,
   * which is also what tells the strip whether a favourite star applies.
   */
  source?: { id?: string; label?: string };
  /**
   * Tracks to play after this one, in order. Present when a whole album was
   * requested; each carries its own signed URL and advances on `ended`.
   */
  queue?: MusicPlayQueueItem[];
}

export interface UseMusicPlayerResult {
  status: MusicStatus;
  label: string;
  /** Album artist of a remote library track; empty for a radio station. */
  artist: string;
  /** What kind of thing is playing, or null while idle. */
  kind: "track" | "stream" | null;
  /** Configured stream id of what plays, or null for a remote library track. */
  sourceId: string | null;
  /** Fraction 0..1, formatted as a percentage by the caller. */
  currentGain: number;
  /** Fraction 0..1, formatted as a percentage by the caller. */
  defaultGain: number;
  /** The open gain question, if any. */
  gainPrompt: MusicGainPrompt | null;
  /** Seconds left before the prompt resolves itself. */
  countdown: number;
  play: (detail: MusicPlayDetail) => void;
  stop: () => void;
  /** Apply a gain the server returns from `music.set_gain`. */
  setGain: (gain: number) => void;
  /** Apply the level the server confirmed for a slider save, without asking. */
  applyGainFromServer: (gain: number) => void;
  /** Forget the session's gain and the once-per-session prompt decision. */
  resetGainMemory: () => void;
  /** Resolve the open prompt with this gain. */
  chooseGain: (gain: number) => void;
  /** Resolve the open prompt by keeping the current volume. */
  dismissGain: () => void;
  enableOnTap: () => void;
}

const DEFAULT_GAIN = 0.25;
const GAIN_NOTICE_SECONDS = 5;
/** How far above the default the current gain must sit before asking. */
const GAIN_DEFAULT_SLACK = 0.05;
/** A jump larger than this is never applied without a prompt. */
const GAIN_JUMP_LIMIT = 0.3;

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
  if (typeof record.defaultGain === "number" && Number.isFinite(record.defaultGain)) {
    detail.defaultGain = record.defaultGain;
  }
  const serverGain = readServerGain(record);
  if (serverGain !== null) {
    detail.currentGain = serverGain;
  }
  const source = record.source;
  if (typeof source === "object" && source !== null) {
    const ref = source as Record<string, unknown>;
    const id = typeof ref.id === "string" ? ref.id.trim() : "";
    const sourceLabel = typeof ref.label === "string" ? ref.label : undefined;
    if (id) {
      detail.source = sourceLabel ? { id, label: sourceLabel } : { id };
    }
  }
  if (Array.isArray(record.queue)) {
    const queue: MusicPlayQueueItem[] = [];
    for (const entry of record.queue.slice(0, 500)) {
      if (typeof entry !== "object" || entry === null) {
        continue;
      }
      const item = entry as Record<string, unknown>;
      const queuedUrl = typeof item.url === "string" ? item.url.trim() : "";
      if (!queuedUrl) {
        continue;
      }
      const queued: MusicPlayQueueItem = { url: queuedUrl };
      if (typeof item.label === "string") {
        queued.label = item.label;
      }
      if (typeof item.title === "string") {
        queued.title = item.title;
      }
      if (typeof item.artist === "string") {
        queued.artist = item.artist;
      }
      queue.push(queued);
    }
    if (queue.length > 0) {
      detail.queue = queue;
    }
  }
  return detail;
}

/** Where this browser should route the music element. */
export interface UseMusicPlayerOptions {
  /** Chosen output device id; the empty id keeps the system default. */
  outputDeviceId?: string;
}

function createAudioElement(): HTMLAudioElement {
  const audio = new Audio();
  // Never fetch a source the user did not ask to play.
  audio.preload = "none";
  return audio;
}

export function useMusicPlayer(
  options: UseMusicPlayerOptions = {}
): UseMusicPlayerResult {
  const outputDeviceId = options.outputDeviceId ?? SYSTEM_OUTPUT_DEVICE_ID;
  const outputDeviceIdRef = useRef(outputDeviceId);
  outputDeviceIdRef.current = outputDeviceId;
  const [status, setStatus] = useState<MusicStatus>("idle");
  const [label, setLabel] = useState("");
  const [artist, setArtist] = useState("");
  const [kind, setKind] = useState<"track" | "stream" | null>(null);
  // Configured stream id of what is playing, or null for a remote library track:
  // only stations can be favourited, and the star lives on the strip for that.
  const [sourceId, setSourceId] = useState<string | null>(null);
  const [currentGain, setCurrentGain] = useState(DEFAULT_GAIN);
  const [defaultGain, setDefaultGain] = useState(DEFAULT_GAIN);
  const [gainPrompt, setGainPromptState] = useState<MusicGainPrompt | null>(
    null
  );
  const [countdown, setCountdown] = useState(GAIN_NOTICE_SECONDS);

  const audioRef = useRef<HTMLAudioElement | null>(null);
  const countdownTimerRef = useRef<number | null>(null);
  /** What the current countdown does when it reaches zero. */
  const countdownExpireRef = useRef<(() => void) | null>(null);
  /** The action a browser autoplay refusal is waiting to retry. */
  const pendingActionRef = useRef<{ url: string; gain: number } | null>(null);
  /** The play currently waiting for a default-gain decision. */
  const pendingPlayRef = useRef<{ url: string } | null>(null);
  /** The open prompt, readable from timers and keyboard callbacks. */
  const gainPromptRef = useRef<MusicGainPrompt | null>(null);
  /** Once-per-page-session guard for the default-gain question; only an
   * answered, dismissed or superseded default prompt sets it. */
  const defaultPromptResolvedRef = useRef(false);
  /** False until this session has applied any gain; the first play is at default. */
  const hasGainRef = useRef(false);
  /** Invalidates a late play() settlement after stop/new play/unmount. */
  const playEpochRef = useRef(0);
  /** Remaining album tracks, shifted when the current track ends. */
  const queueRef = useRef<MusicPlayQueueItem[]>([]);
  /** Set after advanceQueue is defined; the audio `ended` listener reads it. */
  const advanceQueueRef = useRef<() => void>(() => {});

  const currentGainRef = useRef(currentGain);
  currentGainRef.current = currentGain;

  // Switching output mid-song is a normal household move (headset paired in).
  useEffect(() => {
    void applyOutputDevice(audioRef.current, outputDeviceId);
  }, [outputDeviceId]);

  const setGainPrompt = useCallback((next: MusicGainPrompt | null) => {
    gainPromptRef.current = next;
    setGainPromptState(next);
  }, []);

  const clearCountdown = useCallback(() => {
    countdownExpireRef.current = null;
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
    audio.addEventListener("ended", () => advanceQueueRef.current());
    audio.addEventListener("error", () => {
      // A cleared source (stop) is not an error the household should see.
      if (audio.getAttribute("src")) {
        setStatus("error");
      }
    });
    audioRef.current = audio;
    // An element created after the picker was used still plays on it.
    void applyOutputDevice(audio, outputDeviceIdRef.current);
    return audio;
  }, []);

  /** Make `next` the session volume and the element's live volume. */
  const applyGain = useCallback((gain: number) => {
    const next = clampGain(gain, DEFAULT_GAIN);
    currentGainRef.current = next;
    hasGainRef.current = true;
    setCurrentGain(next);
    const audio = audioRef.current;
    if (audio) {
      audio.volume = next;
    }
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

  /**
   * Advance to the next queued album track, or go idle when the queue is
   * empty. The audio element's `ended` listener calls this through a ref.
   */
  const advanceQueue = useCallback(() => {
    const next = queueRef.current.shift();
    if (!next) {
      setStatus("idle");
      return;
    }
    setLabel(next.label?.trim() ?? "");
    setArtist(next.artist?.trim() ?? "");
    setKind("track");
    setSourceId(null);
    beginPlayback(next.url, currentGainRef.current);
  }, [beginPlayback]);
  advanceQueueRef.current = advanceQueue;

  const chooseGain = useCallback(
    (gain: number) => {
      const prompt = gainPromptRef.current;
      if (!prompt) {
        return;
      }
      clearCountdown();
      setGainPrompt(null);
      if (prompt.kind === "default") {
        defaultPromptResolvedRef.current = true;
      }
      const next = clampGain(gain, currentGainRef.current);
      applyGain(next);
      const pending = pendingPlayRef.current;
      pendingPlayRef.current = null;
      if (pending) {
        beginPlayback(pending.url, next);
      }
    },
    [applyGain, beginPlayback, clearCountdown, setGainPrompt]
  );

  /** Latest chooseGain for timers. */
  const chooseGainRef = useRef(chooseGain);
  chooseGainRef.current = chooseGain;

  const startCountdown = useCallback(
    (onExpire: () => void) => {
      clearCountdown();
      countdownExpireRef.current = onExpire;
      setCountdown(GAIN_NOTICE_SECONDS);
      let remaining = GAIN_NOTICE_SECONDS;
      countdownTimerRef.current = window.setInterval(() => {
        remaining -= 1;
        if (remaining <= 0) {
          const expire = countdownExpireRef.current;
          clearCountdown();
          expire?.();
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
      const nextDefault = clampGain(detail.defaultGain, DEFAULT_GAIN);
      clearCountdown();
      setGainPrompt(null);
      pendingPlayRef.current = null;
      pendingActionRef.current = null;
      setLabel(detail.label?.trim() ?? "");
      setArtist(detail.artist?.trim() ?? "");
      setKind(detail.kind === "track" ? "track" : "stream");
      setSourceId(detail.source?.id?.trim() || null);
      queueRef.current = detail.queue ? [...detail.queue] : [];
      setDefaultGain(nextDefault);

      // A server-supplied level is the member's own stored choice: adopt it
      // and play, without the default/current question.
      const serverGain = readServerGain(detail);
      if (serverGain !== null) {
        defaultPromptResolvedRef.current = true;
        applyGain(serverGain);
        beginPlayback(url, serverGain);
        return;
      }

      // First play of the session: use the default and never ask.
      if (!hasGainRef.current) {
        applyGain(nextDefault);
        beginPlayback(url, nextDefault);
        return;
      }

      const current = currentGainRef.current;
      if (
        current > nextDefault + GAIN_DEFAULT_SLACK &&
        !defaultPromptResolvedRef.current
      ) {
        // Do not start audio until the household answers or the timer expires.
        pendingPlayRef.current = { url };
        const prompt: MusicGainPrompt = {
          kind: "default",
          current,
          target: nextDefault,
        };
        setGainPrompt(prompt);
        setStatus("loading");
        // Timed out: accept the default gain.
        startCountdown(() => chooseGainRef.current(nextDefault));
        return;
      }

      // No question to ask: play at the volume the session already chose.
      beginPlayback(url, current);
    },
    [
      applyGain,
      beginPlayback,
      clearCountdown,
      setGainPrompt,
      startCountdown,
    ]
  );

  const stop = useCallback(() => {
    clearCountdown();
    playEpochRef.current += 1;
    pendingActionRef.current = null;
    pendingPlayRef.current = null;
    queueRef.current = [];
    setGainPrompt(null);
    setStatus("idle");
    setLabel("");
    setArtist("");
    setKind(null);
    setSourceId(null);
    const audio = audioRef.current;
    if (audio) {
      audio.pause();
      audio.removeAttribute("src");
      // Releases the network stream; a cleared source is not an error state.
      audio.load();
    }
  }, [clearCountdown, setGainPrompt]);

  const setGain = useCallback(
    (gain: number) => {
      const target = clampGain(gain, DEFAULT_GAIN);
      // An explicit set_gain supersedes an open prompt; a deferred play
      // resumes at the instructed gain instead of waiting for the timer.
      const pending = pendingPlayRef.current;
      pendingPlayRef.current = null;
      if (gainPromptRef.current) {
        clearCountdown();
        setGainPrompt(null);
      }
      if (pending) {
        defaultPromptResolvedRef.current = true;
        applyGain(target);
        beginPlayback(pending.url, target);
        return;
      }
      const current = currentGainRef.current;
      if (Math.abs(target - current) > GAIN_JUMP_LIMIT) {
        const prompt: MusicGainPrompt = {
          kind: "jump",
          current,
          target,
        };
        setGainPrompt(prompt);
        // Timed out or dismissed: keep the volume that is playing.
        startCountdown(() => chooseGainRef.current(current));
        return;
      }
      applyGain(target);
    },
    [
      applyGain,
      beginPlayback,
      clearCountdown,
      setGainPrompt,
      startCountdown,
    ]
  );

  /**
   * Apply a level the server has confirmed (a saved slider move). Unlike
   * setGain this never opens the jump prompt, because the slider already shows
   * the value the household chose.
   */
  const applyGainFromServer = useCallback(
    (gain: number) => {
      const next = clampGain(gain, currentGainRef.current);
      const pending = pendingPlayRef.current;
      pendingPlayRef.current = null;
      if (gainPromptRef.current) {
        clearCountdown();
        setGainPrompt(null);
      }
      defaultPromptResolvedRef.current = true;
      applyGain(next);
      if (pending) {
        beginPlayback(pending.url, next);
      }
    },
    [applyGain, beginPlayback, clearCountdown, setGainPrompt]
  );

  const resetGainMemory = useCallback(() => {
    clearCountdown();
    setGainPrompt(null);
    pendingPlayRef.current = null;
    defaultPromptResolvedRef.current = false;
    hasGainRef.current = false;
    currentGainRef.current = DEFAULT_GAIN;
    setCurrentGain(DEFAULT_GAIN);
    setDefaultGain(DEFAULT_GAIN);
    // Keep the element (and its source); only the remembered volume is gone.
    const audio = audioRef.current;
    if (audio) {
      audio.volume = DEFAULT_GAIN;
    }
  }, [clearCountdown, setGainPrompt]);

  const dismissGain = useCallback(() => {
    // Escape keeps the gain Flo already had, and counts as the decision.
    const prompt = gainPromptRef.current;
    if (!prompt) {
      return;
    }
    chooseGainRef.current(prompt.current);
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
      pendingPlayRef.current = null;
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
    artist,
    kind,
    sourceId,
    currentGain,
    defaultGain,
    gainPrompt,
    countdown,
    play,
    stop,
    setGain,
    applyGainFromServer,
    resetGainMemory,
    chooseGain,
    dismissGain,
    enableOnTap,
  };
}
