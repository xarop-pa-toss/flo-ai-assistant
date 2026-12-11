import React, { useState, useEffect, useRef, useCallback } from "react";
import { createPortal } from "react-dom";
import { Mic, MicOff, MessageSquare, X } from "lucide-react";
import {
  AvatarMode,
  AvatarFrameKey,
  ChatErrorDetail,
  Confirmation,
  LiveConnectionStatus,
  Message,
  ToolResult,
} from "./types";
import { float32ToBase64Pcm16, base64Pcm16ToFloat32 } from "./audio/pcm";
import { readMusicPlayDetail, useMusicPlayer } from "./audio/useMusicPlayer";
import {
  applyOutputDevice,
  readStoredOutputDevice,
  writeStoredOutputDevice,
} from "./audio/outputDevice";
import {
  MusicListItem,
  readMusicFavouriteSource,
  readMusicGain,
  readMusicList,
} from "./music/detail";
import { percentToGain } from "./music/gain";
import {
  acceptAudioFile,
  isAudioUploadReady,
  removeLibraryTrack,
  toggleFavourite,
} from "./music/library";
import { documentTitle } from "./ui/documentTitle";
import {
  CHAT_TIMEOUT_MS,
  ChatApiError,
  MusicFavourite,
  MusicLibraryPage,
  MusicSourceGroup,
  MusicStation,
  MusicTrackRow,
  MusicUploadOptions,
  addMusicFavourite,
  confirmTool,
  deleteMusicTrack,
  invokeTool,
  listMusicFavourites,
  listMusicLibrary,
  listMusicStations,
  removeMusicFavourite,
  sendChatMessage,
  setMusicGain as postMusicGain,
  uploadMusicTrack,
} from "./api/client";
import {
  LiveSessionStatus,
  useLiveSession,
} from "./hooks/useLiveSession";
import { AvatarStage } from "./components/AvatarStage";
import { MusicGainNotice } from "./components/MusicGainNotice";
import { MusicPlayer } from "./components/MusicPlayer";
import { HEADBANG_MS, isMetalSource } from "./audio/musicMetal";
import { isProdigyTrack } from "./audio/musicProdigy";
import { ChatDrawer } from "./components/ChatDrawer";
import { TelemetryPanel } from "./components/TelemetryPanel";
import { HubPanel } from "./components/HubPanel";
import { SettingsPanel } from "./components/SettingsPanel";
import { SoundPanel } from "./components/SoundPanel";
import { MusicPanel } from "./components/MusicPanel";
import { flattenSources } from "./components/musicPanelSections";
import { LockScreen } from "./components/LockScreen";
import { TopControlsMenu } from "./components/TopControlsMenu";
import {
  AuthApiError,
  SessionExpiredError,
  fetchHistory,
  getDeviceId,
  useAuthSession,
} from "./auth/session";
import { fmt, pt } from "./ui/strings";
import type { TopControlId } from "./ui/topControls";

/**
 * The Go server rejects a turn with more than 50 messages, and history restore
 * alone can return 50. Send only a short tail so the first typed turn after a
 * revisit can never trip that cap.
 */
const CHAT_CONTEXT_LIMIT = 20;

/** Keep the per-session tool-result dedupe set bounded (FIFO eviction). */
const MUSIC_HANDLED_LIMIT = 200;

/**
 * A slider drag emits many values; only the last one is persisted. The player
 * applies every move locally, so playback never waits for this request.
 */
const MUSIC_GAIN_SAVE_MS = 300;

/**
 * Live bills per second of streamed audio, silence included, so an open
 * microphone must not outlive a quiet room. Thirty seconds with no mic speech,
 * no model audio and no transcript closes the session and returns to the idle
 * prompt instead of paying for an empty room. Ten seconds was too short for a
 * conversation: a normal pause after Flo's answer ended the session, which
 * reads as "she stopped hearing me".
 */
const LIVE_IDLE_TIMEOUT_MS = 30_000;

/** Mic RMS that counts as speech for the idle watchdog. */
const LIVE_SPEECH_RMS = 0.03;

/**
 * Every identity-related code the `/live` layer can emit (see
 * internal/httpapi/live.go and internal/httpapi/frames.go) plus the REST
 * session codes. A socket that dies with one of these must re-check the cookie
 * session instead of leaving the previous user's transcript on screen.
 */
const LIVE_AUTH_ERROR_CODES = new Set([
  "auth_required",
  "auth_failed",
  "auth_timeout",
  "auth_unavailable",
  "unauthorized",
  "invalid_auth_frame",
  "session_expired",
  "unauthenticated",
  "device_mismatch",
]);

/** Shared predicate so the live error path cannot drift from the REST path. */
function isLiveAuthErrorCode(code: string | undefined): boolean {
  return typeof code === "string" && LIVE_AUTH_ERROR_CODES.has(code);
}

/** The right-hand drawer slot; only one panel may occupy it. */
type Drawer = "none" | "chat" | "hub" | "usage" | "settings" | "sound" | "music";

/** Stable identity for de-duplicating a restored history turn. */
function turnDedupeKey(
  id: string,
  requestId: string | undefined,
  conversationId: string
): string {
  return requestId ? `${conversationId}:${requestId}` : `id:${id}`;
}

function messageDedupeKey(message: Message, conversationId: string): string {
  return turnDedupeKey(
    message.id,
    message.requestId,
    message.conversationId || conversationId
  );
}

function isAbortError(err: unknown): boolean {
  return err instanceof Error && err.name === "AbortError";
}

function mapLiveStatus(status: LiveSessionStatus): LiveConnectionStatus {
  switch (status) {
    case "live":
      return "connected";
    case "connecting":
      return "connecting";
    case "error":
      return "error";
    case "closed":
    case "idle":
      return "disconnected";
  }
}

/** Display-only conversion for stored history timestamps. */
function formatHistoryTimestamp(createdAt: string): string {
  if (!createdAt) {
    return "";
  }
  const date = new Date(createdAt);
  if (Number.isNaN(date.getTime())) {
    return "";
  }
  return date.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
}

function nowTimestamp(): string {
  return new Date().toLocaleTimeString([], {
    hour: "2-digit",
    minute: "2-digit",
  });
}

/** Tool entries stay in the same stream, directly after their assistant turn. */
function toToolMessage(result: ToolResult): Message {
  return {
    id: `t-${result.requestId || "local"}-${Date.now()}-${Math.random()
      .toString(36)
      .slice(2, 8)}`,
    role: "tool",
    content:
      result.spoken ||
      result.error?.message ||
      result.tool ||
      pt.common.toolFallback,
    timestamp: nowTimestamp(),
    toolResult: result,
  };
}

function findConfirmation(results: ToolResult[]): Confirmation | null {
  for (const result of results) {
    if (result.confirmation) {
      return result.confirmation;
    }
  }
  return null;
}

/** Local acknowledgement when the server result cannot be fetched. */
function localCancellation(confirmation: Confirmation): ToolResult {
  return {
    requestId: confirmation.requestId,
    tool: confirmation.tool,
    spoken: pt.errors.cancelled,
    detail: null,
  };
}

export default function App() {
  const {
    status: authStatus,
    session: authSession,
    user: authUser,
    config: authConfig,
    error: authError,
    loginWithPin,
    enterAsGuest,
    lock: lockAuth,
    refresh: refreshAuth,
  } = useAuthSession();

  const isAuthorized =
    authStatus === "authorized" || authStatus === "guest";
  const liveMode = authSession?.mode ?? "dialogue";

  const [connectionStatus, setConnectionStatus] =
    useState<LiveConnectionStatus>("disconnected");
  const [avatarMode, setAvatarMode] = useState<AvatarMode>("idle");
  const [currentFrame, setCurrentFrame] = useState<AvatarFrameKey>("base");
  const [manualFrameOverride, setManualFrameOverride] =
    useState<AvatarFrameKey | null>(null);
  // Exactly one drawer can be mounted: chat, usage and settings share one slot.
  const [drawer, setDrawer] = useState<Drawer>("none");
  const chatOpen = drawer === "chat";
  const hubOpen = drawer === "hub";
  const usageOpen = drawer === "usage";
  const settingsOpen = drawer === "settings";
  const soundOpen = drawer === "sound";
  const musicDrawerOpen = drawer === "music";
  const [messages, setMessages] = useState<Message[]>([]);
  const [textInput, setTextInput] = useState("");
  const [isSendingText, setIsSendingText] = useState(false);
  const [errorDetail, setErrorDetail] = useState<ChatErrorDetail | null>(null);

  // Destructive actions wait here until the user explicitly answers.
  const [pendingConfirmation, setPendingConfirmation] = useState<{
    confirmation: Confirmation;
    source: "rest" | "live";
  } | null>(null);
  const [confirmationPending, setConfirmationPending] = useState(false);
  const [confirmationError, setConfirmationError] = useState<string | null>(
    null
  );
  // Autoplay was refused; Flo must not mouth words the user cannot hear.
  const [playbackBlocked, setPlaybackBlocked] = useState(false);

  // Output routing is a browser capability: the picker only exists where
  // setSinkId does, and the choice is remembered per device.
  const [outputDeviceId, setOutputDeviceId] = useState(() =>
    readStoredOutputDevice()
  );

  // Music is a second, independent HTMLAudioElement; it never touches the TTS
  // context. A blocked play retries through the same tap-to-enable caption.
  const {
    status: musicStatus,
    label: musicLabel,
    artist: musicArtist,
    kind: musicKind,
    currentGain: musicCurrentGain,
    sourceId: musicSourceId,
    gainPrompt: musicGainPrompt,
    countdown: musicCountdown,
    play: playMusic,
    stop: stopMusic,
    setGain: setMusicGain,
    applyGainFromServer: applyMusicGainFromServer,
    resetGainMemory: resetMusicGainMemory,
    chooseGain: chooseMusicGain,
    dismissGain: dismissMusicGain,
    enableOnTap: enableMusicOnTap,
  } = useMusicPlayer({ outputDeviceId });

  // The Prodigy face: while one of her tracks plays from the library, the
  // shaved head with the green mohawks replaces the curly-haired likeness.
  const prodigy = musicStatus === "playing" && isProdigyTrack(musicArtist, musicLabel, musicKind);

  // The hidden headbang: when metal starts, Flo headbangs for three rotations
  // of the five-frame flipbook, then goes back to whatever she was doing.
  const [headbang, setHeadbang] = useState(false);
  useEffect(() => {
    if (musicStatus !== "playing" || !isMetalSource(musicSourceId, musicLabel)) {
      return;
    }
    setHeadbang(true);
    const timer = window.setTimeout(() => setHeadbang(false), HEADBANG_MS);
    return () => window.clearTimeout(timer);
  }, [musicStatus, musicSourceId, musicLabel]);

  // The stations the server may play, fetched when the drawer opens: the
  // strip never needs the list, so the page does not pay for it on boot. The
  // flat list keeps the strip, favourites and the play path unchanged; the
  // groups only decide how the drawer files them into categories.
  const [musicGroups, setMusicGroups] = useState<MusicSourceGroup[]>([]);
  const [musicStations, setMusicStations] = useState<MusicStation[]>([]);
  const [musicStationsLoading, setMusicStationsLoading] = useState(false);

  /**
   * Optimistic music favourites for the current member. The server is the
   * authority; this set only decides which bracket action a row shows, and it
   * is emptied on lock, session loss and member change so a previous user's
   * favourites can never label the next user's rows.
   */
  const [favouriteIds, setFavouriteIds] = useState<Set<string>>(
    () => new Set()
  );

  // The expandable library panel. Everything is re-fetched on expand/refresh
  // and cleared on lock, because a page belongs to one member only.
  const [musicLibrary, setMusicLibrary] = useState<MusicLibraryPage | null>(
    null
  );
  const [musicFavourites, setMusicFavourites] = useState<MusicFavourite[]>([]);
  const [musicLibraryLoading, setMusicLibraryLoading] = useState(false);
  const [musicLibraryError, setMusicLibraryError] = useState<string | null>(
    null
  );
  const [musicUploading, setMusicUploading] = useState(false);

  // Refs for real-time audio & choppy animation loop to avoid stale closures
  const liveStatusRef = useRef<LiveSessionStatus>("idle");
  const micStreamRef = useRef<MediaStream | null>(null);
  const inputAudioCtxRef = useRef<AudioContext | null>(null);
  const processorRef = useRef<ScriptProcessorNode | null>(null);

  const outputAudioCtxRef = useRef<AudioContext | null>(null);
  const outputDeviceIdRef = useRef(outputDeviceId);
  outputDeviceIdRef.current = outputDeviceId;

  const handleSelectOutputDevice = useCallback((deviceId: string) => {
    setOutputDeviceId(deviceId);
    writeStoredOutputDevice(deviceId);
    void applyOutputDevice(outputAudioCtxRef.current, deviceId);
  }, []);
  const outputAnalyserRef = useRef<AnalyserNode | null>(null);
  const nextStartTimeRef = useRef<number>(0);
  const activeSourcesRef = useRef<Set<AudioBufferSourceNode>>(new Set());

  const micRmsRef = useRef<number>(0);
  // Last moment something audible or spoken happened; drives the idle watchdog.
  const liveActivityRef = useRef<number>(0);
  const idleWatchdogRef = useRef<number | null>(null);
  // The watchdog must not fire while a confirmation is waiting on the reader.
  const pendingConfirmationRef = useRef(false);
  const messagesEndRef = useRef<HTMLDivElement>(null);
  const historyLoadedRef = useRef<string | null>(null);
  /** In-flight history key, so a retry does not double-fetch. */
  const historyPendingRef = useRef<string | null>(null);

  /**
   * Monotonic session generation. A pending fetch may only write state (or
   * play audio) while this value is unchanged, so a lock can never be
   * overwritten by the previous user's late reply.
   */
  const sessionEpochRef = useRef(0);
  /** Epoch captured when the current Live socket connected. */
  const liveEpochRef = useRef(-1);
  const lastIdentityKeyRef = useRef<string>("");
  /** Latest authorization, readable from async continuations. */
  const isAuthorizedRef = useRef(isAuthorized);
  /** Synchronous latch: one microphone start at a time. */
  const startingRef = useRef(false);
  /** Bumped by every teardown so a permission prompt cannot outlive Stop. */
  const captureEpochRef = useRef(0);
  const chatAbortRef = useRef<AbortController | null>(null);
  /** Synchronous latch against a double-clicked confirmation. */
  const confirmingRef = useRef(false);
  /** Request ids already answered on this client. */
  const resolvedRequestsRef = useRef<Set<string>>(new Set());
  /** Music tool results already acted on, keyed by tool + request id. */
  const musicHandledRequestsRef = useRef<Set<string>>(new Set());
  /** Pending debounced slider save; cleared on lock, member change, unmount. */
  const musicGainSaveRef = useRef<number | null>(null);

  const cancelMusicGainSave = useCallback(() => {
    if (musicGainSaveRef.current !== null) {
      window.clearTimeout(musicGainSaveRef.current);
      musicGainSaveRef.current = null;
    }
  }, []);

  // Derived during render (not in an effect) so a pending fetch or
  // getUserMedia continuation sees a lock/identity change immediately.
  const identityKey = authSession
    ? `${authSession.userId}:${authSession.role}:${authSession.deviceId}:${authSession.expiresAt}`
    : "";
  if (lastIdentityKeyRef.current !== identityKey) {
    lastIdentityKeyRef.current = identityKey;
    sessionEpochRef.current += 1;
  }
  isAuthorizedRef.current = isAuthorized;

  // Accumulators for live streaming voice transcripts
  const liveUserTranscriptRef = useRef<string>("");
  const liveModelTranscriptRef = useRef<string>("");

  useEffect(() => {
    if (!chatOpen) {
      return;
    }
    const reducedMotion =
      typeof window.matchMedia === "function" &&
      window.matchMedia("(prefers-reduced-motion: reduce)").matches;
    messagesEndRef.current?.scrollIntoView({
      behavior: reducedMotion ? "auto" : "smooth",
    });
  }, [messages, chatOpen]);

  // Ensure output 24kHz AudioContext + AnalyserNode are initialized.
  // Returns null when the browser cannot create a playback context; callers
  // then surface the tap-to-play notice instead of animating silently.
  const getOutputAudioSystem = useCallback(() => {
    if (!outputAudioCtxRef.current) {
      const AudioCtx =
        window.AudioContext || (window as unknown as { webkitAudioContext?: typeof AudioContext }).webkitAudioContext;
      if (!AudioCtx) {
        setPlaybackBlocked(true);
        return null;
      }
      try {
        const ctx = new AudioCtx({ sampleRate: 24000 });
        const analyser = ctx.createAnalyser();
        analyser.fftSize = 256;
        analyser.smoothingTimeConstant = 0.2;
        analyser.connect(ctx.destination);
        outputAudioCtxRef.current = ctx;
        outputAnalyserRef.current = analyser;
        // A context created after the household picked a speaker must honour it.
        void applyOutputDevice(ctx, outputDeviceIdRef.current);
      } catch {
        setPlaybackBlocked(true);
        return null;
      }
    }
    const ctx = outputAudioCtxRef.current;
    const analyser = outputAnalyserRef.current;
    if (!ctx || !analyser) {
      setPlaybackBlocked(true);
      return null;
    }
    if (ctx.state === "suspended") {
      // Autoplay policy: resume only succeeds inside a user gesture. When it
      // fails the notice asks for a tap instead of faking a spoken answer.
      void ctx.resume().then(
        () => setPlaybackBlocked(ctx.state !== "running"),
        () => setPlaybackBlocked(true)
      );
    } else if (ctx.state !== "running") {
      setPlaybackBlocked(true);
    }
    return { ctx, analyser };
  }, []);

  /** User gesture that unlocks playback after an autoplay refusal. */
  const enablePlayback = useCallback(() => {
    // Music may be the only blocked source; retry it even if the TTS context
    // needs no resume.
    enableMusicOnTap();
    const audio = getOutputAudioSystem();
    if (!audio) {
      return;
    }
    void audio.ctx.resume().then(
      () => setPlaybackBlocked(audio.ctx.state !== "running"),
      () => setPlaybackBlocked(true)
    );
  }, [enableMusicOnTap, getOutputAudioSystem]);

  // Stop all currently scheduled output audio chunks (e.g. on interruption or mic stop)
  const stopOutputPlayback = useCallback(() => {
    activeSourcesRef.current.forEach((src) => {
      try {
        src.stop();
        src.disconnect();
      } catch {}
    });
    activeSourcesRef.current.clear();
    if (outputAudioCtxRef.current) {
      nextStartTimeRef.current = outputAudioCtxRef.current.currentTime;
    } else {
      nextStartTimeRef.current = 0;
    }
  }, []);

  // Close the 24kHz output context completely on lock so no audio device stays warm.
  const closeOutputAudioSystem = useCallback(() => {
    stopOutputPlayback();
    const ctx = outputAudioCtxRef.current;
    outputAudioCtxRef.current = null;
    outputAnalyserRef.current = null;
    if (ctx) {
      try {
        void ctx.close().catch(() => {});
      } catch {}
    }
  }, [stopOutputPlayback]);

  // Schedule a 24kHz Float32 audio chunk for gapless playback and connect to AnalyserNode
  const schedulePcm24kChunk = useCallback(
    (samples: Float32Array) => {
      const audio = getOutputAudioSystem();
      if (!audio) {
        return;
      }
      const { ctx, analyser } = audio;
      const audioBuffer = ctx.createBuffer(1, samples.length, 24000);
      audioBuffer.getChannelData(0).set(samples);

      const source = ctx.createBufferSource();
      source.buffer = audioBuffer;
      source.connect(analyser);

      const now = ctx.currentTime;
      const startTime = Math.max(now + 0.01, nextStartTimeRef.current);
      nextStartTimeRef.current = startTime + audioBuffer.duration;

      activeSourcesRef.current.add(source);
      if (ctx.state === "running") {
        setAvatarMode("speaking");
      }

      source.onended = () => {
        activeSourcesRef.current.delete(source);
        if (activeSourcesRef.current.size === 0) {
          // Return to listening if the Live session is active, otherwise idle
          if (liveStatusRef.current === "live") {
            setAvatarMode("listening");
          } else {
            setAvatarMode("idle");
          }
        }
      };

      source.start(startTime);
    },
    [getOutputAudioSystem]
  );

  // Play a complete WAV base64 buffer (used for typed chat fallback when Live mic is off)
  const playWavBase64 = useCallback(
    async (wavBase64: string) => {
      const epoch = sessionEpochRef.current;
      try {
        const audio = getOutputAudioSystem();
        if (!audio) {
          setAvatarMode("idle");
          return;
        }
        const { ctx, analyser } = audio;
        stopOutputPlayback();
        const binary = atob(wavBase64);
        const bytes = new Uint8Array(binary.length);
        for (let i = 0; i < binary.length; i++) {
          bytes[i] = binary.charCodeAt(i);
        }
        const decodedBuffer = await ctx.decodeAudioData(bytes.buffer.slice(0));
        if (epoch !== sessionEpochRef.current) {
          // Locked while decoding: never start playback behind the PIN screen.
          return;
        }
        const source = ctx.createBufferSource();
        source.buffer = decodedBuffer;
        source.connect(analyser);

        activeSourcesRef.current.add(source);
        if (ctx.state === "running") {
          setAvatarMode("speaking");
        }

        source.onended = () => {
          activeSourcesRef.current.delete(source);
          if (activeSourcesRef.current.size === 0) {
            setAvatarMode(
              liveStatusRef.current === "live" ? "listening" : "idle"
            );
          }
        };
        source.start(0);
      } catch (e) {
        console.warn("Could not play WAV audio:", e);
        setAvatarMode("idle");
      }
    },
    [getOutputAudioSystem, stopOutputPlayback]
  );

  const handleLiveStatus = useCallback((next: LiveSessionStatus) => {
    liveStatusRef.current = next;
    setConnectionStatus(mapLiveStatus(next));
    if (next === "live") {
      setAvatarMode("listening");
    }
  }, []);

  /**
   * Act on a music tool result exactly once. REST results arrive both in the
   * chat response and through the confirmation path, so the request id is the
   * dedupe key; restored history entries never carry `toolResult`, which is
   * why history replay cannot start playback.
   */
  const handleMusicToolResult = useCallback(
    (result: ToolResult) => {
      if (result.requestId) {
        const key = `${result.tool}:${result.requestId}`;
        const handled = musicHandledRequestsRef.current;
        if (handled.has(key)) {
          return;
        }
        handled.add(key);
        if (handled.size > MUSIC_HANDLED_LIMIT) {
          // Set iteration is insertion order: evict the oldest id first.
          const oldest = handled.values().next().value;
          if (oldest !== undefined) {
            handled.delete(oldest);
          }
        }
      }
      if (result.error) {
        return;
      }
      if (result.tool === "music.set_gain") {
        const gain = readMusicGain(result.detail);
        if (gain !== null) {
          setMusicGain(gain);
        }
        return;
      }
      if (result.tool === "music.favourites") {
        const items = readMusicList(result.detail, "favourites");
        if (items) {
          setFavouriteIds(new Set(items.map((item) => item.id)));
        }
        return;
      }
      if (
        result.tool === "music.favourite" ||
        result.tool === "music.unfavourite"
      ) {
        const source = readMusicFavouriteSource(result.detail);
        if (source) {
          const adding = result.tool === "music.favourite";
          setFavouriteIds((prev) => {
            const next = new Set(prev);
            if (adding) {
              next.add(source.id);
            } else {
              next.delete(source.id);
            }
            return next;
          });
        }
        return;
      }
      if (result.tool === "music.stop") {
        stopMusic();
        return;
      }
      if (result.tool !== "music.play") {
        return;
      }
      const detail = readMusicPlayDetail(result.detail);
      if (detail) {
        playMusic(detail);
      }
    },
    [playMusic, setMusicGain, stopMusic]
  );

  /**
   * A slider move is optimistic: the player applies the new level at once and
   * only the last value of a drag is persisted. The server owns the stored
   * level, so the confirmed gain is applied back (it may be clamped there).
   * Playback never waits for the request; a failure only raises the notice.
   */
  const handleMusicGainChange = useCallback(
    (percent: number) => {
      const gain = percentToGain(percent);
      applyMusicGainFromServer(gain);
      cancelMusicGainSave();
      musicGainSaveRef.current = window.setTimeout(() => {
        musicGainSaveRef.current = null;
        void postMusicGain(gain).then(
          (serverGain) => {
            applyMusicGainFromServer(serverGain);
          },
          (err: unknown) => {
            if (err instanceof ChatApiError) {
              setErrorDetail(err.toDetail());
              return;
            }
            setErrorDetail({
              message: err instanceof Error ? err.message : pt.music.error,
            });
          }
        );
      }, MUSIC_GAIN_SAVE_MS);
    },
    [applyMusicGainFromServer, cancelMusicGainSave]
  );

  const appendToolResult = useCallback(
    (result: ToolResult) => {
      handleMusicToolResult(result);
      setMessages((prev) => [...prev, toToolMessage(result)]);
    },
    [handleMusicToolResult]
  );

  /**
   * Click-to-play from a music tool-result list.
   *
   * The row never touches the audio element: it sends only the source id here,
   * and the returned `music.play` detail goes through `appendToolResult` — the
   * same handler the chat turn and the confirmation path use. That keeps the
   * 5-second gain notice, the autoplay retry and the transcript in one place,
   * so a click and a spoken request cannot behave differently. The in-flight
   * guard lives in ToolDetail: the clicked row is disabled and a ref latches
   * before the promise starts, because a state update alone cannot stop a
   * second click in the same tick.
   */
  const playMusicSource = useCallback(
    async (sourceId: string) => {
      const result = await invokeTool("music.play", { source: sourceId });
      if (result.error) {
        throw new Error(result.error.message);
      }
      appendToolResult(result);
    },
    [appendToolResult]
  );

  /**
   * Optimistic favourite toggle for a tool-result row. The row flips before
   * the POST settles; a failure restores the previous membership and rejects
   * so ToolDetail can show its mono notice.
   */
  const toggleMusicFavourite = useCallback(
    async (source: MusicListItem, favourite: boolean) => {
      const nextFavourite = !favourite;
      setFavouriteIds((prev) => {
        const next = new Set(prev);
        if (nextFavourite) {
          next.add(source.id);
        } else {
          next.delete(source.id);
        }
        return next;
      });
      try {
        const result = await invokeTool(
          nextFavourite ? "music.favourite" : "music.unfavourite",
          { source: source.id }
        );
        if (result.error) {
          throw new Error(result.error.message);
        }
        // A toggle is a quiet row action: sync the authoritative set without
        // adding a transcript entry whose detail is just `{ok, source}`.
        handleMusicToolResult(result);
      } catch (err: unknown) {
        setFavouriteIds((prev) => {
          const next = new Set(prev);
          if (favourite) {
            next.add(source.id);
          } else {
            next.delete(source.id);
          }
          return next;
        });
        throw err;
      }
    },
    [handleMusicToolResult]
  );

  /**
   * Load the member's library and favourites together: the panel shows the
   * upload cap (`uploadMaxBytes`) and `canManage` from the same page as the
   * rows, so splitting the two requests would let the panel render a stale
   * permission. Guests and the lock screen never reach this.
   */
  /**
   * Panel errors are shown in Portuguese even when the server answered in
   * English: the codes are the contract, the sentences are ours.
   */
  const musicPanelError = useCallback((err: unknown): string => {
    if (err instanceof ChatApiError) {
      if (err.code === "not_found") {
        return pt.music.notFound;
      }
      if (err.code === "unknown_source") {
        return pt.music.unknownSource;
      }
      if (err.code === "uploads_disabled") {
        return pt.music.uploadsDisabled;
      }
      return err.message;
    }
    return err instanceof Error ? err.message : pt.errors.unreachable;
  }, []);

  const handleRefreshMusicLibrary = useCallback(async () => {
    if (authStatus !== "authorized") {
      return;
    }
    const epoch = sessionEpochRef.current;
    setMusicLibraryLoading(true);
    setMusicLibraryError(null);
    try {
      const [page, favourites] = await Promise.all([
        listMusicLibrary(),
        listMusicFavourites(),
      ]);
      if (epoch !== sessionEpochRef.current) {
        return;
      }
      setMusicLibrary(page);
      setMusicFavourites(favourites);
    } catch (err: unknown) {
      if (epoch !== sessionEpochRef.current) {
        return;
      }
      if (err instanceof SessionExpiredError) {
        void refreshAuth();
        return;
      }
      setMusicLibraryError(
        err instanceof Error ? err.message : pt.errors.unreachable
      );
    } finally {
      if (epoch === sessionEpochRef.current) {
        setMusicLibraryLoading(false);
      }
    }
  }, [authStatus, refreshAuth]);

  /**
   * Validate against the server's own cap before spending an upload: the
   * browser's `accept` hint is advisory, and the server remains the authority
   * (it can still answer 413/400/503).
   */
  const handleMusicUpload = useCallback(
    async (
      file: File,
      options?: MusicUploadOptions
    ): Promise<boolean> => {
      if (!musicLibrary) {
        return false;
      }
      if (!isAudioUploadReady(musicLibrary.uploadMaxBytes)) {
        setErrorDetail({
          message: pt.music.uploadsDisabled,
          code: "uploads_disabled",
        });
        return false;
      }
      const problem = acceptAudioFile(file, musicLibrary.uploadMaxBytes);
      if (problem) {
        setErrorDetail({
          message: problem === "too_large" ? pt.music.tooLarge : pt.music.badType,
          code: problem,
        });
        return false;
      }
      const epoch = sessionEpochRef.current;
      setMusicUploading(true);
      setMusicLibraryError(null);
      try {
        await uploadMusicTrack(file, options);
        if (epoch !== sessionEpochRef.current) {
          return false;
        }
        await handleRefreshMusicLibrary();
        return true;
      } catch (err: unknown) {
        if (epoch !== sessionEpochRef.current) {
          return false;
        }
        if (err instanceof SessionExpiredError) {
          void refreshAuth();
          return false;
        }
        setErrorDetail(
          err instanceof ChatApiError
            ? err.toDetail()
            : {
                message: err instanceof Error ? err.message : pt.errors.unreachable,
              }
        );
        return false;
      } finally {
        if (epoch === sessionEpochRef.current) {
          setMusicUploading(false);
        }
      }
    },
    [musicLibrary, handleRefreshMusicLibrary, refreshAuth, musicPanelError]
  );

  const handleMusicDeleteTrack = useCallback(
    async (track: MusicTrackRow) => {
      setMusicLibraryError(null);
      try {
        await deleteMusicTrack(track.id);
        // Drop the row immediately so the list does not show a track the
        // server has already forgotten; the refresh confirms the rest.
        setMusicLibrary((prev) =>
          prev ? removeLibraryTrack(prev, track.id) : prev
        );
        await handleRefreshMusicLibrary();
      } catch (err: unknown) {
        if (err instanceof SessionExpiredError) {
          void refreshAuth();
          return;
        }
        setMusicLibraryError(musicPanelError(err));
      }
    },
    [handleRefreshMusicLibrary, refreshAuth]
  );

  /**
   * Optimistic star/chip toggle: the panel flips before the POST settles, and
   * a failure restores the previous list so the UI never claims a favourite
   * the server rejected (for example `unknown_source`).
   */
  const handleMusicToggleFavourite = useCallback(
    async (fav: MusicFavourite) => {
      const previous = musicFavourites;
      const adding = !previous.some((item) => item.source === fav.source);
      setMusicFavourites(toggleFavourite(previous, fav));
      setMusicLibraryError(null);
      try {
        if (adding) {
          await addMusicFavourite(fav.source);
        } else {
          await removeMusicFavourite(fav.source);
        }
      } catch (err: unknown) {
        setMusicFavourites(previous);
        if (err instanceof SessionExpiredError) {
          void refreshAuth();
          return;
        }
        setMusicLibraryError(musicPanelError(err));
      }
    },
    [musicFavourites, refreshAuth]
  );

  /** A row's play button reuses the tool result path, transcript included. */
  const handleMusicPlayTrack = useCallback(
    (track: MusicTrackRow) => {
      void playMusicSource(track.id).catch((err: unknown) => {
        setMusicLibraryError(
          err instanceof Error ? err.message : pt.music.error
        );
      });
    },
    [playMusicSource]
  );

  const handleRefreshMusicStations = useCallback(async () => {
    if (authStatus !== "authorized") {
      return;
    }
    setMusicStationsLoading(true);
    try {
      const groups = await listMusicStations();
      setMusicGroups(groups);
      setMusicStations(flattenSources(groups));
    } catch (err: unknown) {
      if (err instanceof SessionExpiredError) {
        void refreshAuth();
      }
      // The drawer still plays and manages the library without the list.
    } finally {
      setMusicStationsLoading(false);
    }
  }, [authStatus, refreshAuth]);

  useEffect(() => {
    if (musicDrawerOpen) {
      void handleRefreshMusicStations();
    }
  }, [musicDrawerOpen, handleRefreshMusicStations]);

  const handleMusicPanelPlayStation = useCallback(
    (source: string) => {
      void playMusicSource(source).catch((err: unknown) => {
        setMusicLibraryError(
          err instanceof Error ? err.message : pt.music.error
        );
      });
    },
    [playMusicSource]
  );

  const handleMusicPanelToggleFavourite = useCallback(
    (source: string) => {
      const station = musicStations.find((entry) => entry.id === source);
      void handleMusicToggleFavourite({
        source,
        label: station?.label ?? source,
      });
    },
    [musicStations, handleMusicToggleFavourite]
  );

  /**
   * Non-conversational transcript line. Tool-role entries are display-only and
   * filtered out of the next /api/chat payload.
   */
  const appendNotice = useCallback((content: string) => {
    setMessages((prev) => [
      ...prev,
      {
        id: `n-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`,
        role: "tool",
        content,
        timestamp: nowTimestamp(),
      },
    ]);
  }, []);

  /**
   * A confirmation is actionable only with a request id, a real prompt, and no
   * local answer yet. Cancel-path frames carry an empty prompt, so they must
   * never open the sheet for a request that is already gone.
   */
  const canPromptFor = useCallback((confirmation: Confirmation) => {
    return (
      confirmation.requestId !== "" &&
      confirmation.prompt.trim() !== "" &&
      !resolvedRequestsRef.current.has(confirmation.requestId)
    );
  }, []);

  const {
    status: liveStatus,
    connect,
    disconnect,
    sendAudio,
    sendText,
    sendConfirm,
  } = useLiveSession({
    onAudio: (base64Pcm16) => {
      if (liveEpochRef.current !== sessionEpochRef.current) {
        return;
      }
      liveActivityRef.current = Date.now();
      schedulePcm24kChunk(base64Pcm16ToFloat32(base64Pcm16));
    },
    onInputTranscript: ({ text, finished }) => {
      if (liveEpochRef.current !== sessionEpochRef.current) {
        return;
      }
      if (text) {
        liveActivityRef.current = Date.now();
      }
      liveUserTranscriptRef.current += text;
      if (finished && liveUserTranscriptRef.current.trim()) {
        const finalUserText = liveUserTranscriptRef.current.trim();
        liveUserTranscriptRef.current = "";
        setMessages((prev) => [
          ...prev,
          {
            id: "u-" + Date.now(),
            role: "user",
            content: finalUserText,
            timestamp: new Date().toLocaleTimeString([], {
              hour: "2-digit",
              minute: "2-digit",
            }),
          },
        ]);
        if (activeSourcesRef.current.size === 0) {
          setAvatarMode("thinking");
        }
      }
    },
    onOutputTranscript: ({ text, finished, tool, requestId }) => {
      if (liveEpochRef.current !== sessionEpochRef.current) {
        return;
      }
      if (text) {
        liveActivityRef.current = Date.now();
      }
      liveModelTranscriptRef.current += text;
      if (finished && liveModelTranscriptRef.current.trim()) {
        const finalModelText = liveModelTranscriptRef.current.trim();
        liveModelTranscriptRef.current = "";
        setMessages((prev) => [
          ...prev,
          {
            id: "a-" + Date.now(),
            role: "assistant",
            content: finalModelText,
            timestamp: new Date().toLocaleTimeString([], {
              hour: "2-digit",
              minute: "2-digit",
            }),
          },
        ]);
      }
      if (!text && tool) {
        // An approved tool may speak nothing; keep a visible result line so
        // the outcome cannot vanish from the transcript.
        appendNotice(fmt(pt.errors.toolFinished, { tool }));
      }
      if (tool) {
        // Live control frames carry only the tool id; `/live` has no tool
        // detail payload, so the reader gets none.
        handleMusicToolResult({
          requestId: requestId ?? "",
          tool,
          spoken: "",
          detail: null,
        });
      }
    },
    onInterrupted: () => {
      if (liveEpochRef.current !== sessionEpochRef.current) {
        return;
      }
      stopOutputPlayback();
      setAvatarMode("listening");
    },
    onConfirmation: (confirmation) => {
      if (liveEpochRef.current !== sessionEpochRef.current) {
        return;
      }
      if (!canPromptFor(confirmation)) {
        appendNotice(pt.errors.cancelledBeforeApproval);
        return;
      }
      // The server has already spoken the prompt; surface the same answer path.
      setConfirmationError(null);
      setPendingConfirmation({ confirmation, source: "live" });
      // The confirmation lives in the chat drawer; take that slot so the
      // approval controls cannot be painted over by the usage panel.
      setDrawer("chat");
    },
    onTurnComplete: () => {
      if (liveEpochRef.current !== sessionEpochRef.current) {
        return;
      }
      // Canonical frames may omit transcript "finished"; flush both buffers so
      // the turn still lands in the drawer exactly once.
      if (liveUserTranscriptRef.current.trim()) {
        const finalUserText = liveUserTranscriptRef.current.trim();
        liveUserTranscriptRef.current = "";
        setMessages((prev) => [
          ...prev,
          {
            id: "u-" + Date.now(),
            role: "user",
            content: finalUserText,
            timestamp: new Date().toLocaleTimeString([], {
              hour: "2-digit",
              minute: "2-digit",
            }),
          },
        ]);
      }
      if (liveModelTranscriptRef.current.trim()) {
        const leftover = liveModelTranscriptRef.current.trim();
        liveModelTranscriptRef.current = "";
        setMessages((prev) => [
          ...prev,
          {
            id: "a-" + Date.now(),
            role: "assistant",
            content: leftover,
            timestamp: new Date().toLocaleTimeString([], {
              hour: "2-digit",
              minute: "2-digit",
            }),
          },
        ]);
      }
      if (activeSourcesRef.current.size === 0) {
        setAvatarMode("listening");
      }
    },
    onError: (error) => {
      if (error.code === "live_not_configured") {
        // Configuration, not identity: explain the dead avatar and keep the
        // session. No refresh, because the cookie session is still valid.
        setAvatarMode("idle");
        setErrorDetail({
          message: error.message.trim() || pt.errors.notConfigured,
          code: error.code,
          requestId: error.requestId,
        });
        return;
      }
      if (isLiveAuthErrorCode(error.code)) {
        // Fail closed: invalidate the socket's epoch first so no late frame can
        // repopulate state, then re-check the cookie session. If it is dead,
        // useAuthSession clears identity and the lock screen replaces this
        // transcript.
        sessionEpochRef.current += 1;
        void refreshAuth();
        return;
      }
      // Transport errors never lock; they only surface a notice.
      setErrorDetail({
        message: error.message,
        code: error.code,
        requestId: error.requestId,
      });
    },
    onStatus: handleLiveStatus,
  });

  // Release microphone capture and the input AudioContext, if any.
  const releaseInputCapture = useCallback(() => {
    if (processorRef.current) {
      try {
        processorRef.current.disconnect();
      } catch {}
      processorRef.current = null;
    }
    if (inputAudioCtxRef.current) {
      const ctx = inputAudioCtxRef.current;
      inputAudioCtxRef.current = null;
      try {
        void ctx.close().catch(() => {});
      } catch {}
    }
    if (micStreamRef.current) {
      micStreamRef.current.getTracks().forEach((track) => track.stop());
      micStreamRef.current = null;
    }
  }, []);

  // Cleanly tear down microphone capture and the Live WebSocket connection
  useEffect(() => {
    pendingConfirmationRef.current = pendingConfirmation !== null;
  }, [pendingConfirmation]);

  const clearIdleWatchdog = useCallback(() => {
    if (idleWatchdogRef.current !== null) {
      window.clearInterval(idleWatchdogRef.current);
      idleWatchdogRef.current = null;
    }
  }, []);

  const stopLiveSession = useCallback(() => {
    // Invalidates any in-flight getUserMedia continuation: a permission prompt
    // that resolves after Stop must not leave the microphone hot.
    clearIdleWatchdog();
    captureEpochRef.current += 1;
    releaseInputCapture();
    disconnect();
    stopOutputPlayback();
    micRmsRef.current = 0;
    liveActivityRef.current = 0;
    setAvatarMode("idle");
  }, [clearIdleWatchdog, disconnect, releaseInputCapture, stopOutputPlayback]);

  // A server close or error tears down mic + playback through the normal stop path.
  useEffect(() => {
    if (
      (liveStatus === "closed" || liveStatus === "error") &&
      (micStreamRef.current || processorRef.current || inputAudioCtxRef.current)
    ) {
      stopLiveSession();
    }
  }, [liveStatus, stopLiveSession]);

  // Explicit lock: mic, input AudioContext, output AudioContext, and socket all stop.
  const handleLock = useCallback(() => {
    // Invalidate every pending continuation before tearing anything down.
    sessionEpochRef.current += 1;
    chatAbortRef.current?.abort();
    chatAbortRef.current = null;
    stopLiveSession();
    closeOutputAudioSystem();
    // Music deliberately keeps playing: lock owns identity, chat, and the mic,
    // not the shared speaker. The lock screen carries a player that can stop
    // it, and the member-change effect stops it when a different person takes
    // over the screen.
    cancelMusicGainSave();
    setDrawer("none");
    setMessages([]);
    setTextInput("");
    setIsSendingText(false);
    setErrorDetail(null);
    setPendingConfirmation(null);
    setConfirmationPending(false);
    setConfirmationError(null);
    setAvatarMode("idle");
    setPlaybackBlocked(false);
    liveUserTranscriptRef.current = "";
    liveModelTranscriptRef.current = "";
    historyLoadedRef.current = null;
    historyPendingRef.current = null;
    resolvedRequestsRef.current.clear();
    musicHandledRequestsRef.current.clear();
    setFavouriteIds((prev) => (prev.size === 0 ? prev : new Set()));
    setMusicLibrary(null);
    setMusicFavourites([]);
    setMusicLibraryError(null);
    setMusicLibraryLoading(false);
    setMusicUploading(false);
    confirmingRef.current = false;
    void lockAuth();
  }, [closeOutputAudioSystem, lockAuth, stopLiveSession, cancelMusicGainSave]);

  // Session expiry (or an explicit lock from elsewhere) returns to the lock screen
  // and tears down every live resource without touching the normal mic path.
  useEffect(() => {
    if (isAuthorized) {
      return;
    }
    if (liveStatusRef.current !== "idle") {
      stopLiveSession();
    }
    closeOutputAudioSystem();
    // Same rule as an explicit lock: an expired session is still a lock, and
    // the speaker keeps playing until someone stops it from the lock screen.
    cancelMusicGainSave();
    setDrawer("none");
    setMessages((prev) => (prev.length === 0 ? prev : []));
    setPendingConfirmation(null);
    setConfirmationPending(false);
    setConfirmationError(null);
    setAvatarMode("idle");
    setPlaybackBlocked(false);
    liveUserTranscriptRef.current = "";
    liveModelTranscriptRef.current = "";
    historyLoadedRef.current = null;
    historyPendingRef.current = null;
    resolvedRequestsRef.current.clear();
    musicHandledRequestsRef.current.clear();
    setFavouriteIds((prev) => (prev.size === 0 ? prev : new Set()));
    setMusicLibrary(null);
    setMusicFavourites([]);
    setMusicLibraryError(null);
    setMusicLibraryLoading(false);
    setMusicUploading(false);
  }, [closeOutputAudioSystem, isAuthorized, stopLiveSession, cancelMusicGainSave]);

  // A different member (or guest) owns the screen now: music must not carry over.
  // Locking or an expiry clears the session too, but that is not a new owner —
  // the lock screen keeps the speaker playing until someone stops it.
  const musicUserRef = useRef<string>("");
  useEffect(() => {
    const nextUser = authSession?.userId ?? "";
    if (musicUserRef.current === nextUser) {
      return;
    }
    if (nextUser === "" && authStatus !== "guest") {
      return;
    }
    musicUserRef.current = nextUser;
    stopMusic();
    resetMusicGainMemory();
    cancelMusicGainSave();
    musicHandledRequestsRef.current.clear();
    setFavouriteIds((prev) => (prev.size === 0 ? prev : new Set()));
  }, [
    authSession?.userId,
    authStatus,
    resetMusicGainMemory,
    stopMusic,
    cancelMusicGainSave,
  ]);

  // Authorized sessions restore the last 15 days when the drawer first opens.
  // Guests never call /api/history and see a caption instead.
  useEffect(() => {
    if (
      !chatOpen ||
      authStatus === "guest" ||
      !authSession ||
      authSession.role === "guest"
    ) {
      return;
    }
    // Cache key comes from response fields only: the server stopped returning
    // a session id. Guests have no user id, so bind to the device instead.
    const sessionKey =
      authSession.userId === ""
        ? `guest:${authSession.deviceId}:${authSession.expiresAt}`
        : `${authSession.userId}:${authSession.deviceId}:${authSession.expiresAt}`;
    if (
      historyLoadedRef.current === sessionKey ||
      historyPendingRef.current === sessionKey
    ) {
      return;
    }
    historyPendingRef.current = sessionKey;

    let cancelled = false;
    void (async () => {
      try {
        const history = await fetchHistory(50);
        if (cancelled) {
          return;
        }
        const conversationId = history.conversationId;
        setMessages((prev) => {
          // De-dupe by the turn's server identity when available, so a refresh
          // that re-fetches the same conversation cannot append it twice.
          const seen = new Set(
            prev.map((message) => messageDedupeKey(message, conversationId))
          );
          const restored: Message[] = [];
          for (const item of history.messages) {
            const id = `hist-${item.id}`;
            const requestId = item.requestId?.trim() || "";
            const key = turnDedupeKey(id, requestId, conversationId);
            if (seen.has(key)) {
              continue;
            }
            seen.add(key);
            restored.push({
              id,
              role: item.role,
              content: item.content,
              timestamp: formatHistoryTimestamp(item.createdAt),
              conversationId,
              ...(requestId ? { requestId } : {}),
            });
          }
          return [...restored, ...prev];
        });
        // Mark loaded only after the fetch resolved, so a failed load is
        // retried on the next open instead of pinning an empty drawer.
        historyLoadedRef.current = sessionKey;
      } catch (err: unknown) {
        if (cancelled) {
          return;
        }
        // A failed load must be retryable on the next unlock/open.
        historyLoadedRef.current = null;
        if (err instanceof SessionExpiredError) {
          void refreshAuth();
          return;
        }
        if (err instanceof AuthApiError) {
          setErrorDetail({
            code: err.code,
            message: err.message,
            requestId: err.requestId,
          });
          return;
        }
        setErrorDetail({ message: pt.errors.historyLoad });
      } finally {
        if (historyPendingRef.current === sessionKey) {
          historyPendingRef.current = null;
        }
      }
    })();

    return () => {
      cancelled = true;
    };
  }, [authSession, authStatus, chatOpen, refreshAuth]);

  // Start real-time microphone capture + Live WebSocket streaming
  const startLiveSession = useCallback(async () => {
    // Synchronous latch: two fast clicks must not open two getUserMedia
    // streams, where the second would orphan the first and keep the mic warm.
    if (startingRef.current || !isAuthorizedRef.current) {
      return;
    }
    startingRef.current = true;
    const epoch = sessionEpochRef.current;
    setErrorDetail(null);
    setManualFrameOverride(null);
    setConnectionStatus("connecting");
    setAvatarMode("thinking");

    try {
      // Never leave a previous capture running while opening a new one.
      releaseInputCapture();
      const captureEpoch = captureEpochRef.current;

      const micStream = await navigator.mediaDevices.getUserMedia({
        audio: {
          echoCancellation: true,
          noiseSuppression: true,
          autoGainControl: true,
          channelCount: 1,
          sampleRate: 16000,
        },
      });

      // A lock, expiry, Stop, or identity change during the permission prompt
      // must not leave the OS microphone hot behind the PIN screen.
      if (
        epoch !== sessionEpochRef.current ||
        captureEpoch !== captureEpochRef.current ||
        !isAuthorizedRef.current
      ) {
        micStream.getTracks().forEach((track) => track.stop());
        // The output context must not outlive an aborted start.
        closeOutputAudioSystem();
        setConnectionStatus("disconnected");
        setAvatarMode("idle");
        return;
      }

      // Open playback only after the permission and identity gates passed, so
      // an aborted start never leaves a 24 kHz context warm behind the lock.
      getOutputAudioSystem();
      liveEpochRef.current = sessionEpochRef.current;

      micStreamRef.current = micStream;

      const AudioCtx =
        window.AudioContext || (window as unknown as { webkitAudioContext: typeof AudioContext }).webkitAudioContext;
      const inputCtx = new AudioCtx({ sampleRate: 16000 });
      inputAudioCtxRef.current = inputCtx;

      const source = inputCtx.createMediaStreamSource(micStream);
      const processor = inputCtx.createScriptProcessor(4096, 1, 1);
      processorRef.current = processor;

      processor.onaudioprocess = (event) => {
        const inputChannel = event.inputBuffer.getChannelData(0);
        // Calculate user microphone RMS to trigger attentive listening frames
        let sum = 0;
        for (let i = 0; i < inputChannel.length; i++) {
          sum += inputChannel[i] * inputChannel[i];
        }
        const rms = Math.sqrt(sum / inputChannel.length);
        micRmsRef.current = rms;
        if (rms >= LIVE_SPEECH_RMS) {
          liveActivityRef.current = Date.now();
        }

        sendAudio(float32ToBase64Pcm16(inputChannel));
      };

      source.connect(processor);
      processor.connect(inputCtx.destination);

      connect({ deviceId: getDeviceId(), mode: liveMode });

      // Silence is billed like speech, so the room gets ten seconds to say
      // something before the microphone closes itself.
      liveActivityRef.current = Date.now();
      clearIdleWatchdog();
      idleWatchdogRef.current = window.setInterval(() => {
        if (liveEpochRef.current !== sessionEpochRef.current) {
          return;
        }
        // An unanswered confirmation is the reader thinking, not an empty room.
        if (pendingConfirmationRef.current) {
          liveActivityRef.current = Date.now();
          return;
        }
        if (Date.now() - liveActivityRef.current < LIVE_IDLE_TIMEOUT_MS) {
          return;
        }
        clearIdleWatchdog();
        appendNotice(pt.live.idleClosed);
        stopLiveSession();
      }, 1000);
    } catch (err: unknown) {
      if (epoch !== sessionEpochRef.current) {
        // A lock owns the teardown; never report or re-play into a new session.
        return;
      }
      console.error("Microphone or Live session error:", err);
      setErrorDetail({
        message:
          err instanceof Error && err.message
            ? err.message
            : pt.errors.micRequired,
      });
      stopLiveSession();
      closeOutputAudioSystem();
    } finally {
      startingRef.current = false;
    }
  }, [
    appendNotice,
    clearIdleWatchdog,
    closeOutputAudioSystem,
    connect,
    getOutputAudioSystem,
    liveMode,
    releaseInputCapture,
    sendAudio,
    stopLiveSession,
  ]);

  const handleToggleMic = () => {
    if (
      connectionStatus === "connected" ||
      connectionStatus === "connecting"
    ) {
      stopLiveSession();
    } else {
      startLiveSession();
    }
  };

  // Send a typed message from the minimal chat overlay
  const handleSendTextMessage = async (e: React.FormEvent) => {
    e.preventDefault();
    const trimmed = textInput.trim();
    if (!trimmed || isSendingText) return;

    setErrorDetail(null);
    setManualFrameOverride(null);
    getOutputAudioSystem();

    const epoch = sessionEpochRef.current;

    const userMessage: Message = {
      id: "u-" + Date.now(),
      role: "user",
      content: trimmed,
      timestamp: new Date().toLocaleTimeString([], {
        hour: "2-digit",
        minute: "2-digit",
      }),
    };

    const nextMessages = [...messages, userMessage];
    setMessages(nextMessages);
    setTextInput("");

    // If the Live session is already active, send text directly so Flo speaks back in real time
    if (liveStatusRef.current === "live") {
      setAvatarMode("thinking");
      sendText(trimmed);
      return;
    }

    // Otherwise call /api/chat and animate Flo with the returned TTS WAV audio
    setIsSendingText(true);
    setAvatarMode("thinking");

    const controller = new AbortController();
    chatAbortRef.current = controller;
    const timeoutId = setTimeout(() => controller.abort(), CHAT_TIMEOUT_MS);

    try {
      // Tail window only: history restore can fill 50 entries on its own, and
      // the server rejects any turn above 50 messages.
      const outbound = nextMessages.slice(-CHAT_CONTEXT_LIMIT);
      // The reply frame lands before speech exists, so the text is on screen
      // while the server is still synthesizing the audio.
      let streamedReply = false;
      const data = await sendChatMessage(outbound, {
        withAudio: true,
        signal: controller.signal,
        onReply: (partial) => {
          if (epoch !== sessionEpochRef.current) {
            return;
          }
          streamedReply = true;
          setMessages((prev) => {
            const next = [
              ...prev,
              {
                id: `a-${Date.now()}`,
                role: "assistant" as const,
                content: partial.reply,
                timestamp: nowTimestamp(),
                ...(partial.requestId ? { requestId: partial.requestId } : {}),
              },
            ];
            for (const toolResult of partial.toolResults ?? []) {
              next.push(toToolMessage(toolResult));
            }
            return next;
          });
        },
      });

      // A lock or identity change while the turn was in flight owns the UI;
      // the previous user's reply must never be written or spoken.
      if (epoch !== sessionEpochRef.current) {
        return;
      }

      // Only the non-streamed fallback appends here; the streamed reply was
      // already rendered by onReply and must not appear twice.
      if (!streamedReply) {
        const assistantMsg: Message = {
          id: "a-" + Date.now(),
          role: "assistant",
          content: data.reply,
          timestamp: new Date().toLocaleTimeString([], {
            hour: "2-digit",
            minute: "2-digit",
          }),
          ...(data.requestId ? { requestId: data.requestId } : {}),
        };

        setMessages((prev) => {
          const next = [...prev, assistantMsg];
          for (const toolResult of data.toolResults ?? []) {
            next.push(toToolMessage(toolResult));
          }
          return next;
        });
      }

      // Music acts only on this turn's results; history restore never sets
      // `toolResult`, so a rebuilt transcript cannot replay playback.
      for (const toolResult of data.toolResults ?? []) {
        handleMusicToolResult(toolResult);
      }

      const nextConfirmation = findConfirmation(data.toolResults ?? []);
      if (nextConfirmation && canPromptFor(nextConfirmation)) {
        setConfirmationError(null);
        setPendingConfirmation({
          confirmation: nextConfirmation,
          source: "rest",
        });
        setDrawer("chat");
      } else if (nextConfirmation) {
        appendNotice(pt.errors.cancelledBeforeApproval);
      }

      if (data.audioWavBase64) {
        await playWavBase64(data.audioWavBase64);
      } else {
        setAvatarMode("idle");
      }
    } catch (err: unknown) {
      if (epoch !== sessionEpochRef.current) {
        // Locked mid-flight: the abort is expected and must stay silent.
        return;
      }
      if (isAbortError(err)) {
        setErrorDetail({
          code: "timeout",
          message: pt.errors.timeout,
        });
      } else if (err instanceof SessionExpiredError) {
        setErrorDetail({ code: err.code, message: err.message });
        void refreshAuth();
      } else if (err instanceof ChatApiError) {
        setErrorDetail(err.toDetail());
      } else {
        setErrorDetail({
          message: err instanceof Error ? err.message : pt.errors.unreachable,
        });
      }
      setAvatarMode(
        liveStatusRef.current === "live" ? "listening" : "idle"
      );
    } finally {
      clearTimeout(timeoutId);
      if (chatAbortRef.current === controller) {
        chatAbortRef.current = null;
      }
      if (epoch === sessionEpochRef.current) {
        setIsSendingText(false);
      }
    }
  };

  // Answer a confirmation exactly once; a timeout or re-render never approves.
  const handleConfirmAction = useCallback(
    async (approve: boolean) => {
      // Synchronous latch: two clicks in the same tick must not send two POSTs.
      if (!pendingConfirmation || confirmingRef.current) {
        return;
      }
      const { confirmation, source } = pendingConfirmation;
      confirmingRef.current = true;
      // Any answer retires this request id; a late server frame for it is stale.
      resolvedRequestsRef.current.add(confirmation.requestId);
      setConfirmationError(null);
      setConfirmationPending(true);

      try {
        if (source === "live") {
          sendConfirm(confirmation.requestId, approve);
          if (!approve) {
            appendToolResult(localCancellation(confirmation));
          }
          setPendingConfirmation(null);
          return;
        }

        const result = await confirmTool(confirmation.requestId, approve);
        appendToolResult(result);
        if (result.confirmation) {
          setPendingConfirmation({
            confirmation: result.confirmation,
            source: "rest",
          });
        } else {
          setPendingConfirmation(null);
        }
      } catch (err: unknown) {
        if (err instanceof SessionExpiredError) {
          setConfirmationError(err.message);
          void refreshAuth();
        } else if (err instanceof ChatApiError) {
          setConfirmationError(err.toDetail().message);
        } else {
          setConfirmationError(
            err instanceof Error ? err.message : pt.errors.unreachable
          );
        }
        if (!approve) {
          // Cancel is always safe; close even if the acknowledgement failed.
          appendToolResult(localCancellation(confirmation));
          setPendingConfirmation(null);
        }
      } finally {
        confirmingRef.current = false;
        setConfirmationPending(false);
      }
    },
    [
      appendToolResult,
      pendingConfirmation,
      refreshAuth,
      sendConfirm,
    ]
  );

  // Cleanup on unmount
  useEffect(() => {
    return () => {
      stopLiveSession();
      cancelMusicGainSave();
    };
  }, [stopLiveSession, cancelMusicGainSave]);

  const isMicActive =
    connectionStatus === "connected" || connectionStatus === "connecting";

  const handleRetryAuth = useCallback(() => {
    void refreshAuth();
  }, [refreshAuth]);

  const identityLabel =
    authStatus === "guest"
      ? pt.app.guest
      : authUser?.displayName ?? pt.app.member;
  const isGuest = authStatus === "guest" || authSession?.role === "guest";

  const handleToggleUsage = useCallback(() => {
    setDrawer((prev) => (prev === "usage" ? "none" : "usage"));
  }, []);

  const handleToggleHub = useCallback(() => {
    setDrawer((prev) => (prev === "hub" ? "none" : "hub"));
  }, []);

  const handleToggleChat = useCallback(() => {
    setDrawer((prev) => (prev === "chat" ? "none" : "chat"));
  }, []);

  const handleToggleSettings = useCallback(() => {
    setDrawer((prev) => (prev === "settings" ? "none" : "settings"));
  }, []);

  const handleToggleSound = useCallback(() => {
    setDrawer((prev) => (prev === "sound" ? "none" : "sound"));
  }, []);

  const handleToggleMusicDrawer = useCallback(() => {
    setDrawer((prev) => (prev === "music" ? "none" : "music"));
  }, []);

  const handleSelectTopControl = useCallback(
    (id: TopControlId) => {
      if (id === "sound") {
        handleToggleSound();
      } else if (id === "hub") {
        handleToggleHub();
      } else if (id === "usage") {
        handleToggleUsage();
      } else if (id === "settings") {
        handleToggleSettings();
      } else {
        handleLock();
      }
    },
    [handleToggleUsage, handleToggleHub, handleToggleSettings, handleLock]
  );

  // Music outlives a lock, so both branches render the same strip. Only an
  // authorized session may persist a level; on the lock screen the slider is
  // local, because the POST would be rejected without a session.
  const handleLockedMusicGainChange = useCallback(
    (percent: number) => {
      applyMusicGainFromServer(percentToGain(percent));
    },
    [applyMusicGainFromServer]
  );

  // The tab title is the only thing visible when the appliance is backgrounded,
  // so it follows the player: "Flo" at rest, "Flo — <station>" while playing.
  // It is deliberately independent of the lock state: music outlives a lock.
  useEffect(() => {
    document.title = documentTitle(musicStatus, musicLabel);
  }, [musicStatus, musicLabel]);

  const musicPlayer =
    musicStatus !== "idle" ? (
      <MusicPlayer
        status={musicStatus}
        label={musicLabel}
        artist={musicArtist}
        currentGain={musicCurrentGain}
        onGainChange={
          isAuthorized ? handleMusicGainChange : handleLockedMusicGainChange
        }
        onStop={stopMusic}
        library={authStatus === "authorized" ? musicLibrary : null}
        favourites={musicFavourites}
        libraryLoading={musicLibraryLoading}
        libraryError={musicLibraryError}
        uploading={musicUploading}
        onRefreshLibrary={
          authStatus === "authorized" ? handleRefreshMusicLibrary : undefined
        }
        onUpload={authStatus === "authorized" ? handleMusicUpload : undefined}
        onDeleteTrack={
          authStatus === "authorized" ? handleMusicDeleteTrack : undefined
        }
        onPlayTrack={
          authStatus === "authorized" ? handleMusicPlayTrack : undefined
        }
        onToggleFavourite={
          authStatus === "authorized" ? handleMusicToggleFavourite : undefined
        }
        onRemoveFavourite={
          authStatus === "authorized" ? handleMusicToggleFavourite : undefined
        }
        currentSource={musicSourceId}
      />
    ) : null;

  if (!isAuthorized) {
    return (
      <LockScreen
        config={authConfig}
        loading={authStatus === "loading"}
        error={authError}
        music={musicPlayer}
        onLoginWithPin={loginWithPin}
        onEnterAsGuest={enterAsGuest}
        onRetry={handleRetryAuth}
      />
    );
  }

  // The gain prompt must stay reachable while a drawer covers the stage on a
  // narrow screen. It is floated above the drawer (z-40 > z-30) except while
  // the confirmation sheet is open: then it renders in the drawer's flow just
  // above the sheet, so it can never paint over the `role="alertdialog"`
  // modal or steal its focus.
  const musicGainNotice = musicGainPrompt ? (
    <MusicGainNotice
      kind={musicGainPrompt.kind}
      currentGain={musicGainPrompt.current}
      targetGain={musicGainPrompt.target}
      countdown={musicCountdown}
      onApplyTarget={() => chooseMusicGain(musicGainPrompt.target)}
      onKeepCurrent={() => chooseMusicGain(musicGainPrompt.current)}
      onDismiss={dismissMusicGain}
    />
  ) : null;
  const musicPromptInDrawer =
    musicGainNotice !== null &&
    pendingConfirmation !== null &&
    drawer === "chat";

  return (
    <div className="min-h-screen w-full bg-white text-neutral-950 flex flex-col justify-between items-center select-none relative overflow-hidden">
      {/* Minimal Top Bar: identity caption, lock control, quiet error notice */}
      <div className="w-full max-w-xl px-6 pt-6 min-h-[48px] flex flex-col items-center gap-2 z-20">
        <div className="w-full flex items-center justify-between gap-3">
          <span className="font-mono text-[10px] uppercase tracking-wide text-neutral-500">
            {identityLabel}
          </span>
          <div className="flex items-center gap-1">
            {!isGuest && (
              <button
                type="button"
                aria-label={pt.controls.musicAria}
                aria-pressed={musicDrawerOpen}
                onClick={handleToggleMusicDrawer}
                className={`font-mono text-[11px] text-neutral-900 px-2 py-1 cursor-pointer ${
                  musicDrawerOpen ? "bg-neutral-100" : "hover:bg-neutral-100"
                }`}
              >
                {pt.controls.music}
              </button>
            )}
            <TopControlsMenu
              isGuest={isGuest}
              isOwner={authSession?.role === "owner"}
              active={
                hubOpen
                  ? "hub"
                  : soundOpen
                    ? "sound"
                    : usageOpen
                      ? "usage"
                      : settingsOpen
                        ? "settings"
                        : null
              }
              onSelect={handleSelectTopControl}
            />
          </div>
        </div>
        {errorDetail && (
          <div
            role="alert"
            className="flex items-center gap-3 px-4 py-2 border border-neutral-900 bg-white text-xs font-mono text-neutral-900"
          >
            <div className="flex flex-col gap-0.5">
              <span>{errorDetail.spoken?.trim() || errorDetail.message}</span>
              {(errorDetail.spoken ||
                errorDetail.code ||
                errorDetail.requestId) && (
                <span className="text-[10px] text-neutral-600">
                  {[
                    errorDetail.spoken ? errorDetail.message : null,
                    errorDetail.code
                      ? `${pt.common.codeLabel}: ${errorDetail.code}`
                      : null,
                    errorDetail.requestId
                      ? `${pt.common.requestLabel}: ${errorDetail.requestId}`
                      : null,
                  ]
                    .filter(Boolean)
                    .join(" · ")}
                </span>
              )}
            </div>
            <button
              onClick={() => setErrorDetail(null)}
              className="p-1 hover:bg-neutral-100"
              aria-label={pt.common.dismissNotice}
            >
              <X className="w-3.5 h-3.5" />
            </button>
          </div>
        )}
        {(playbackBlocked || musicStatus === "blocked") && (
          <button
            type="button"
            onClick={enablePlayback}
            className="px-4 py-2 border border-neutral-900 bg-white font-mono text-xs text-neutral-900 hover:bg-neutral-100 cursor-pointer"
            aria-live="polite"
          >
            {pt.controls.enablePlayback}
          </button>
        )}
        {musicGainNotice && drawer === "none" && musicGainNotice}
        {musicGainNotice &&
          !musicPromptInDrawer &&
          drawer !== "none" &&
          createPortal(
            <div className="fixed inset-x-0 top-0 z-40 px-4 pt-3 pointer-events-none">
              <div className="mx-auto w-full max-w-xl pointer-events-auto">
                {musicGainNotice}
              </div>
            </div>,
            document.body
          )}
        {musicStatus === "error" && (
          <p
            role="alert"
            className="px-4 py-2 border border-neutral-900 bg-white font-mono text-xs text-neutral-900"
          >
            {pt.music.error}
          </p>
        )}
      </div>

      {/* CENTRAL AVATAR STAGE — Pure white seamless canvas */}
      <div onPointerDown={enablePlayback}>
        <AvatarStage
          avatarMode={avatarMode}
          connectionStatus={connectionStatus}
          manualFrameOverride={manualFrameOverride}
          outputAnalyserRef={outputAnalyserRef}
          micRmsRef={micRmsRef}
          isMicActive={isMicActive}
          onToggleMic={handleToggleMic}
          onFrameChange={setCurrentFrame}
          headbang={headbang}
          prodigy={prodigy}
        />
      </div>

      {/* MUSIC STRIP — volume mirrors the server-owned member level */}
      {musicPlayer && (
        <div className="w-full max-w-xl px-6 pb-2 z-20">{musicPlayer}</div>
      )}

      {/* BOTTOM MINIMAL CONTROLS — Just Mic & Chat Toggle */}
      <footer className="w-full max-w-md px-6 pb-8 pt-2 flex items-center justify-center gap-4 z-20">
        <button
          onClick={handleToggleMic}
          id="mic-toggle-btn"
          aria-label={
            isMicActive ? pt.controls.micStopAria : pt.controls.micListenAria
          }
          className={`min-h-[52px] min-w-[52px] px-6 py-3 rounded-full border-2 border-neutral-950 font-sans text-sm font-semibold tracking-tight flex items-center justify-center gap-2.5 transition-transform active:scale-95 cursor-pointer whitespace-nowrap shrink-0 ${
            isMicActive
              ? "bg-neutral-950 text-white"
              : "bg-white text-neutral-950 hover:bg-neutral-50"
          }`}
        >
          {isMicActive ? (
            <>
              <MicOff className="w-4 h-4" />
              <span>{pt.controls.micStop}</span>
            </>
          ) : (
            <>
              <Mic className="w-4 h-4" />
              <span>{pt.controls.micListen}</span>
            </>
          )}
        </button>

        <button
          onClick={handleToggleChat}
          id="chat-toggle-btn"
          aria-label={
            chatOpen ? pt.controls.chatCloseAria : pt.controls.chatOpenAria
          }
          title={
            chatOpen ? pt.controls.chatCloseTitle : pt.controls.chatOpenTitle
          }
          className={`min-h-[52px] min-w-[52px] rounded-full border-2 border-neutral-950 flex items-center justify-center transition-transform active:scale-95 cursor-pointer shrink-0 ${
            chatOpen
              ? "bg-neutral-950 text-white"
              : "bg-white text-neutral-950 hover:bg-neutral-50"
          }`}
        >
          {chatOpen ? (
            <X className="w-4 h-4" />
          ) : (
            <MessageSquare className="w-4 h-4" />
          )}
        </button>
      </footer>

      {/* MINIMAL SLIDE-OVER CHAT & EXPRESSION DRAWER (Only visible when toggled) */}
      {drawer === "chat" && (
        <ChatDrawer
          messages={messages}
          textInput={textInput}
          isSendingText={isSendingText}
          currentFrame={currentFrame}
          manualFrameOverride={manualFrameOverride}
          messagesEndRef={messagesEndRef}
          errorDetail={errorDetail}
          guest={authStatus === "guest"}
          confirmation={pendingConfirmation?.confirmation ?? null}
          confirmationPending={confirmationPending}
          confirmationError={confirmationError}
          onDismissError={() => setErrorDetail(null)}
          onConfirmAction={() => void handleConfirmAction(true)}
          onCancelAction={() => void handleConfirmAction(false)}
          onClose={() => setDrawer("none")}
          onSelectFrame={setManualFrameOverride}
          onTextInputChange={setTextInput}
          onSubmitMessage={handleSendTextMessage}
          favouriteIds={favouriteIds}
          onPlayMusic={playMusicSource}
          onToggleMusicFavourite={toggleMusicFavourite}
          notice={musicPromptInDrawer ? musicGainNotice : null}
          onSessionExpired={() => void refreshAuth()}
        />
      )}
      {hubOpen && <HubPanel open onClose={() => setDrawer("none")} />}
      {/* Household usage in the same drawer slot; guests have no button. */}
      {drawer === "usage" && (
        <TelemetryPanel
          open
          onClose={() => setDrawer("none")}
          onSessionExpired={() => void refreshAuth()}
        />
      )}
      {musicDrawerOpen && (
        <MusicPanel
          open
          onClose={() => setDrawer("none")}
          status={musicStatus}
          label={musicLabel}
          artist={musicArtist}
          kind={musicKind}
          sourceId={musicSourceId}
          currentGain={musicCurrentGain}
          onGainChange={handleMusicGainChange}
          onStop={stopMusic}
          groups={musicGroups}
          favourites={musicFavourites}
          stationsLoading={musicStationsLoading}
          onPlayStation={handleMusicPanelPlayStation}
          onToggleFavourite={handleMusicPanelToggleFavourite}
          library={musicLibrary}
          libraryLoading={musicLibraryLoading}
          libraryError={musicLibraryError}
          uploading={musicUploading}
          onRefreshLibrary={handleRefreshMusicLibrary}
          onUpload={handleMusicUpload}
          onDeleteTrack={handleMusicDeleteTrack}
          onPlayTrack={handleMusicPlayTrack}
        />
      )}
      {soundOpen && (
        <SoundPanel
          open
          onClose={() => setDrawer("none")}
          deviceId={outputDeviceId}
          onSelect={handleSelectOutputDevice}
        />
      )}
      {/* Owner-only provider settings in the same drawer slot. */}
      {drawer === "settings" && (
        <SettingsPanel
          open
          onClose={() => setDrawer("none")}
          onSessionExpired={() => void refreshAuth()}
        />
      )}
    </div>
  );
}
