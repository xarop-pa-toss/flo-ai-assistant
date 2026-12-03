import React, { useState, useEffect, useRef, useCallback } from "react";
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
import { ChatApiError, confirmTool, sendChatMessage } from "./api/client";
import {
  LiveSessionStatus,
  useLiveSession,
} from "./hooks/useLiveSession";
import { AvatarStage } from "./components/AvatarStage";
import { ChatDrawer } from "./components/ChatDrawer";
import { TelemetryPanel } from "./components/TelemetryPanel";
import { LockScreen } from "./components/LockScreen";
import {
  AuthApiError,
  SessionExpiredError,
  fetchHistory,
  getDeviceId,
  useAuthSession,
} from "./auth/session";

/** Hard timeout for a single typed /api/chat round trip. */
const CHAT_TIMEOUT_MS = 30_000;

/** The right-hand drawer slot; only one panel may occupy it. */
type Drawer = "none" | "chat" | "usage";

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
    content: result.spoken || result.error?.message || result.tool || "tool",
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
    spoken: "Cancelled. Nothing was changed.",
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
  // Exactly one drawer can be mounted: chat and usage share one slot.
  const [drawer, setDrawer] = useState<Drawer>("none");
  const chatOpen = drawer === "chat";
  const usageOpen = drawer === "usage";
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

  // Refs for real-time audio & choppy animation loop to avoid stale closures
  const liveStatusRef = useRef<LiveSessionStatus>("idle");
  const micStreamRef = useRef<MediaStream | null>(null);
  const inputAudioCtxRef = useRef<AudioContext | null>(null);
  const processorRef = useRef<ScriptProcessorNode | null>(null);

  const outputAudioCtxRef = useRef<AudioContext | null>(null);
  const outputAnalyserRef = useRef<AnalyserNode | null>(null);
  const nextStartTimeRef = useRef<number>(0);
  const activeSourcesRef = useRef<Set<AudioBufferSourceNode>>(new Set());

  const micRmsRef = useRef<number>(0);
  const messagesEndRef = useRef<HTMLDivElement>(null);
  const historyLoadedRef = useRef<string | null>(null);

  // Accumulators for live streaming voice transcripts
  const liveUserTranscriptRef = useRef<string>("");
  const liveModelTranscriptRef = useRef<string>("");

  useEffect(() => {
    if (chatOpen) {
      messagesEndRef.current?.scrollIntoView({ behavior: "smooth" });
    }
  }, [messages, chatOpen]);

  // Ensure output 24kHz AudioContext + AnalyserNode are initialized
  const getOutputAudioSystem = useCallback(() => {
    if (!outputAudioCtxRef.current) {
      const AudioCtx =
        window.AudioContext || (window as unknown as { webkitAudioContext: typeof AudioContext }).webkitAudioContext;
      const ctx = new AudioCtx({ sampleRate: 24000 });
      const analyser = ctx.createAnalyser();
      analyser.fftSize = 256;
      analyser.smoothingTimeConstant = 0.2;
      analyser.connect(ctx.destination);
      outputAudioCtxRef.current = ctx;
      outputAnalyserRef.current = analyser;
    }
    if (outputAudioCtxRef.current.state === "suspended") {
      outputAudioCtxRef.current.resume().catch(() => {});
    }
    return {
      ctx: outputAudioCtxRef.current,
      analyser: outputAnalyserRef.current!,
    };
  }, []);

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
      const { ctx, analyser } = getOutputAudioSystem();
      const audioBuffer = ctx.createBuffer(1, samples.length, 24000);
      audioBuffer.getChannelData(0).set(samples);

      const source = ctx.createBufferSource();
      source.buffer = audioBuffer;
      source.connect(analyser);

      const now = ctx.currentTime;
      const startTime = Math.max(now + 0.01, nextStartTimeRef.current);
      nextStartTimeRef.current = startTime + audioBuffer.duration;

      activeSourcesRef.current.add(source);
      setAvatarMode("speaking");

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
      try {
        const { ctx, analyser } = getOutputAudioSystem();
        stopOutputPlayback();
        const binary = atob(wavBase64);
        const bytes = new Uint8Array(binary.length);
        for (let i = 0; i < binary.length; i++) {
          bytes[i] = binary.charCodeAt(i);
        }
        const decodedBuffer = await ctx.decodeAudioData(bytes.buffer.slice(0));
        const source = ctx.createBufferSource();
        source.buffer = decodedBuffer;
        source.connect(analyser);

        activeSourcesRef.current.add(source);
        setAvatarMode("speaking");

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

  const appendToolResult = useCallback((result: ToolResult) => {
    setMessages((prev) => [...prev, toToolMessage(result)]);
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
      schedulePcm24kChunk(base64Pcm16ToFloat32(base64Pcm16));
    },
    onInputTranscript: ({ text, finished }) => {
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
    onOutputTranscript: ({ text, finished }) => {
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
    },
    onInterrupted: () => {
      stopOutputPlayback();
      setAvatarMode("listening");
    },
    onConfirmation: (confirmation) => {
      // The server has already spoken the prompt; surface the same answer path.
      setConfirmationError(null);
      setPendingConfirmation({ confirmation, source: "live" });
      // The confirmation lives in the chat drawer; take that slot so the
      // approval controls cannot be painted over by the usage panel.
      setDrawer("chat");
    },
    onTurnComplete: () => {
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
      if (
        error.code === "unauthenticated" ||
        error.code === "device_mismatch"
      ) {
        void refreshAuth();
        return;
      }
      setErrorDetail({
        message: error.message,
        code: error.code,
        requestId: error.requestId,
      });
    },
    onStatus: handleLiveStatus,
  });

  // Cleanly tear down microphone capture and the Live WebSocket connection
  const stopLiveSession = useCallback(() => {
    if (processorRef.current) {
      try {
        processorRef.current.disconnect();
      } catch {}
      processorRef.current = null;
    }
    if (inputAudioCtxRef.current) {
      try {
        inputAudioCtxRef.current.close();
      } catch {}
      inputAudioCtxRef.current = null;
    }
    if (micStreamRef.current) {
      micStreamRef.current.getTracks().forEach((track) => track.stop());
      micStreamRef.current = null;
    }
    disconnect();
    stopOutputPlayback();
    micRmsRef.current = 0;
    setAvatarMode("idle");
  }, [disconnect, stopOutputPlayback]);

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
    stopLiveSession();
    closeOutputAudioSystem();
    setDrawer("none");
    setMessages([]);
    setTextInput("");
    setErrorDetail(null);
    setPendingConfirmation(null);
    setConfirmationPending(false);
    setConfirmationError(null);
    setAvatarMode("idle");
    historyLoadedRef.current = null;
    void lockAuth();
  }, [closeOutputAudioSystem, lockAuth, stopLiveSession]);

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
    setDrawer("none");
    setMessages((prev) => (prev.length === 0 ? prev : []));
    setPendingConfirmation(null);
    setConfirmationPending(false);
    setConfirmationError(null);
    historyLoadedRef.current = null;
  }, [closeOutputAudioSystem, isAuthorized, stopLiveSession]);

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
    if (historyLoadedRef.current === sessionKey) {
      return;
    }
    historyLoadedRef.current = sessionKey;

    let cancelled = false;
    void (async () => {
      try {
        const history = await fetchHistory(50);
        if (cancelled) {
          return;
        }
        setMessages((prev) => {
          const seen = new Set(prev.map((message) => message.id));
          const restored: Message[] = [];
          for (const item of history.messages) {
            const id = `hist-${item.id}`;
            if (seen.has(id)) {
              continue;
            }
            seen.add(id);
            restored.push({
              id,
              role: item.role,
              content: item.content,
              timestamp: formatHistoryTimestamp(item.createdAt),
            });
          }
          return [...restored, ...prev];
        });
      } catch (err: unknown) {
        if (cancelled) {
          return;
        }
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
        setErrorDetail({ message: "Could not load saved history." });
      }
    })();

    return () => {
      cancelled = true;
    };
  }, [authSession, authStatus, chatOpen, refreshAuth]);

  // Start real-time microphone capture + Live WebSocket streaming
  const startLiveSession = useCallback(async () => {
    if (!isAuthorized) {
      return;
    }
    setErrorDetail(null);
    setManualFrameOverride(null);
    setConnectionStatus("connecting");
    setAvatarMode("thinking");

    try {
      // Initialize output AudioContext inside user gesture
      getOutputAudioSystem();

      const micStream = await navigator.mediaDevices.getUserMedia({
        audio: {
          echoCancellation: true,
          noiseSuppression: true,
          autoGainControl: true,
          channelCount: 1,
          sampleRate: 16000,
        },
      });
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

        sendAudio(float32ToBase64Pcm16(inputChannel));
      };

      source.connect(processor);
      processor.connect(inputCtx.destination);

      connect({ deviceId: getDeviceId(), mode: liveMode });
    } catch (err: unknown) {
      console.error("Microphone or Live session error:", err);
      setErrorDetail({
        message:
          err instanceof Error && err.message
            ? err.message
            : "Microphone access is required for Live voice mode.",
      });
      stopLiveSession();
    }
  }, [connect, getOutputAudioSystem, isAuthorized, liveMode, sendAudio, stopLiveSession]);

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
    const timeoutId = setTimeout(() => controller.abort(), CHAT_TIMEOUT_MS);

    try {
      const data = await sendChatMessage(nextMessages, {
        withAudio: true,
        signal: controller.signal,
      });

      const assistantMsg: Message = {
        id: "a-" + Date.now(),
        role: "assistant",
        content: data.reply,
        timestamp: new Date().toLocaleTimeString([], {
          hour: "2-digit",
          minute: "2-digit",
        }),
      };

      setMessages((prev) => {
        const next = [...prev, assistantMsg];
        for (const toolResult of data.toolResults ?? []) {
          next.push(toToolMessage(toolResult));
        }
        return next;
      });

      const nextConfirmation = findConfirmation(data.toolResults ?? []);
      if (nextConfirmation) {
        setConfirmationError(null);
        setPendingConfirmation({
          confirmation: nextConfirmation,
          source: "rest",
        });
        setDrawer("chat");
      }

      if (data.audioWavBase64) {
        await playWavBase64(data.audioWavBase64);
      } else {
        setAvatarMode("idle");
      }
    } catch (err: unknown) {
      if (isAbortError(err)) {
        setErrorDetail({
          code: "timeout",
          message: "Flo took too long to answer.",
        });
      } else if (err instanceof SessionExpiredError) {
        setErrorDetail({ code: err.code, message: err.message });
        void refreshAuth();
      } else if (err instanceof ChatApiError) {
        setErrorDetail(err.toDetail());
      } else {
        setErrorDetail({
          message: err instanceof Error ? err.message : "Could not reach Flo.",
        });
      }
      setAvatarMode(
        liveStatusRef.current === "live" ? "listening" : "idle"
      );
    } finally {
      clearTimeout(timeoutId);
      setIsSendingText(false);
    }
  };

  // Answer a confirmation exactly once; a timeout or re-render never approves.
  const handleConfirmAction = useCallback(
    async (approve: boolean) => {
      if (!pendingConfirmation || confirmationPending) {
        return;
      }
      const { confirmation, source } = pendingConfirmation;
      setConfirmationError(null);
      setConfirmationPending(true);

      if (source === "live") {
        sendConfirm(confirmation.requestId, approve);
        if (!approve) {
          appendToolResult(localCancellation(confirmation));
        }
        setPendingConfirmation(null);
        setConfirmationPending(false);
        return;
      }

      try {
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
            err instanceof Error ? err.message : "Could not reach Flo."
          );
        }
        if (!approve) {
          // Cancel is always safe; close even if the acknowledgement failed.
          appendToolResult(localCancellation(confirmation));
          setPendingConfirmation(null);
        }
      } finally {
        setConfirmationPending(false);
      }
    },
    [
      appendToolResult,
      confirmationPending,
      pendingConfirmation,
      refreshAuth,
      sendConfirm,
    ]
  );

  // Cleanup on unmount
  useEffect(() => {
    return () => {
      stopLiveSession();
    };
  }, [stopLiveSession]);

  const isMicActive =
    connectionStatus === "connected" || connectionStatus === "connecting";

  const handleRetryAuth = useCallback(() => {
    void refreshAuth();
  }, [refreshAuth]);

  const identityLabel =
    authStatus === "guest" ? "guest" : authUser?.displayName ?? "member";
  const isGuest = authStatus === "guest" || authSession?.role === "guest";

  const handleToggleUsage = useCallback(() => {
    setDrawer((prev) => (prev === "usage" ? "none" : "usage"));
  }, []);

  const handleToggleChat = useCallback(() => {
    setDrawer((prev) => (prev === "chat" ? "none" : "chat"));
  }, []);

  if (!isAuthorized) {
    return (
      <LockScreen
        config={authConfig}
        loading={authStatus === "loading"}
        error={authError}
        onLoginWithPin={loginWithPin}
        onEnterAsGuest={enterAsGuest}
        onRetry={handleRetryAuth}
      />
    );
  }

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
                onClick={handleToggleUsage}
                aria-label="Household usage"
                aria-pressed={usageOpen}
                className={`font-mono text-[11px] text-neutral-900 px-2 py-1 cursor-pointer ${
                  usageOpen ? "bg-neutral-100" : "hover:bg-neutral-100"
                }`}
              >
                [ usage ]
              </button>
            )}
            <button
              type="button"
              onClick={handleLock}
              aria-label="Lock session"
              className="font-mono text-[11px] text-neutral-900 px-2 py-1 hover:bg-neutral-100 cursor-pointer"
            >
              [ lock ]
            </button>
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
                    errorDetail.code ? `code: ${errorDetail.code}` : null,
                    errorDetail.requestId
                      ? `req: ${errorDetail.requestId}`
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
              aria-label="Dismiss notice"
            >
              <X className="w-3.5 h-3.5" />
            </button>
          </div>
        )}
      </div>

      {/* CENTRAL AVATAR STAGE — Pure white seamless canvas */}
      <AvatarStage
        avatarMode={avatarMode}
        connectionStatus={connectionStatus}
        manualFrameOverride={manualFrameOverride}
        outputAnalyserRef={outputAnalyserRef}
        micRmsRef={micRmsRef}
        isMicActive={isMicActive}
        onToggleMic={handleToggleMic}
        onFrameChange={setCurrentFrame}
      />

      {/* BOTTOM MINIMAL CONTROLS — Just Mic & Chat Toggle */}
      <footer className="w-full max-w-md px-6 pb-8 pt-2 flex items-center justify-center gap-4 z-20">
        <button
          onClick={handleToggleMic}
          id="mic-toggle-btn"
          aria-label={isMicActive ? "Mute microphone" : "Listen on microphone"}
          className={`min-h-[52px] min-w-[52px] px-6 py-3 rounded-full border-2 border-neutral-950 font-sans text-sm font-semibold tracking-tight flex items-center justify-center gap-2.5 transition-transform active:scale-95 cursor-pointer whitespace-nowrap shrink-0 ${
            isMicActive
              ? "bg-neutral-950 text-white"
              : "bg-white text-neutral-950 hover:bg-neutral-50"
          }`}
        >
          {isMicActive ? (
            <>
              <MicOff className="w-4 h-4" />
              <span>Stop Listening</span>
            </>
          ) : (
            <>
              <Mic className="w-4 h-4" />
              <span>Listen</span>
            </>
          )}
        </button>

        <button
          onClick={handleToggleChat}
          id="chat-toggle-btn"
          aria-label={chatOpen ? "Hide text chat" : "Show text chat"}
          title={chatOpen ? "Hide text chat" : "Open minimal text chat"}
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
        />
      )}
      {/* Household usage in the same drawer slot; guests have no button. */}
      {drawer === "usage" && (
        <TelemetryPanel open onClose={() => setDrawer("none")} />
      )}
    </div>
  );
}
