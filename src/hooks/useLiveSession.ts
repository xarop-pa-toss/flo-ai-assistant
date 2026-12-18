import { useCallback, useEffect, useRef, useState } from "react";
import { statusAfterFrame, statusAfterLiveError } from "../audio/liveTransport";

import { buildLiveWebSocketUrl } from "../api/client";
import { pt } from "../ui/strings";

export type LiveSessionStatus =
  | "idle"
  | "connecting"
  | "live"
  | "closed"
  | "error";

export type LiveMode = "dialogue" | "open";

export interface LiveHandshake {
  sessionId?: string;
  deviceId?: string;
  mode: LiveMode;
}

export interface LiveSessionError {
  code?: string;
  message: string;
  requestId?: string;
}

export interface LiveTranscript {
  text: string;
  finished: boolean;
  /** Present on control transcripts that report a completed tool action. */
  tool?: string;
  /** Present when the server includes the tool result's request id. */
  requestId?: string;
}

export interface LiveToolResult {
  requestId?: string;
  tool: string;
  spoken: string;
  detail?: unknown;
  code?: string;
  message?: string;
}

export interface LiveConfirmation {
  requestId: string;
  prompt: string;
  tool: string;
}

export interface UseLiveSessionOptions {
  onAudio?: (base64Pcm16: string) => void;
  onInputTranscript?: (transcript: LiveTranscript) => void;
  onOutputTranscript?: (transcript: LiveTranscript) => void;
  onToolResult?: (result: LiveToolResult) => void;
  onInterrupted?: () => void;
  onTurnComplete?: () => void;
  onConfirmation?: (confirmation: LiveConfirmation) => void;
  onError?: (error: LiveSessionError) => void;
  onStatus?: (status: LiveSessionStatus) => void;
}

export interface UseLiveSessionResult {
  status: LiveSessionStatus;
  connect: (handshake: LiveHandshake) => void;
  disconnect: () => void;
  sendAudio: (base64Pcm16: string) => void;
  sendText: (text: string) => void;
  sendConfirm: (requestId: string, approve: boolean) => void;
  endTurn: () => void;
}

function asRecord(value: unknown): Record<string, unknown> | null {
  return typeof value === "object" && value !== null
    ? (value as Record<string, unknown>)
    : null;
}

function asString(value: unknown): string | undefined {
  return typeof value === "string" ? value : undefined;
}

/**
 * Two seconds of 16 kHz mono PCM16, measured in base64 characters. The mic
 * processor runs before the socket opens and the auth handshake replies, so
 * those frames are held here instead of being dropped.
 */
const MAX_BUFFERED_AUDIO_CHARS = 85_334;

function mapErrorFrame(frame: Record<string, unknown>): LiveSessionError {
  const detail: LiveSessionError = {
    message:
      asString(frame.message)?.trim() || pt.errors.interrupted,
  };
  const code = asString(frame.code);
  const requestId = asString(frame.requestId);
  if (code) {
    detail.code = code;
  }
  if (requestId) {
    detail.requestId = requestId;
  }
  return detail;
}

/**
 * Owns the `/live` WebSocket lifecycle for the canonical Flo frame contract.
 * Auto-reconnect is intentionally out of scope: call `connect` explicitly.
 */
export function useLiveSession(
  options: UseLiveSessionOptions = {}
): UseLiveSessionResult {
  const [status, setStatus] = useState<LiveSessionStatus>("idle");
  const statusRef = useRef<LiveSessionStatus>("idle");
  const socketRef = useRef<WebSocket | null>(null);
  // Transport readiness, deliberately separate from the display status: an
  // error frame must never stop the microphone from streaming.
  const transportReadyRef = useRef(false);
  const generationRef = useRef(0);
  const optionsRef = useRef(options);
  const pendingAudioRef = useRef<string[]>([]);
  const pendingAudioCharsRef = useRef(0);

  useEffect(() => {
    optionsRef.current = options;
  }, [options]);

  const emitStatus = useCallback((next: LiveSessionStatus) => {
    if (statusRef.current === next) {
      return;
    }
    statusRef.current = next;
    setStatus(next);
    optionsRef.current.onStatus?.(next);
  }, []);

  const clearPendingAudio = useCallback(() => {
    pendingAudioRef.current = [];
    pendingAudioCharsRef.current = 0;
  }, []);

  const flushPendingAudio = useCallback(() => {
    const socket = socketRef.current;
    if (!socket || socket.readyState !== WebSocket.OPEN) {
      return;
    }
    const frames = pendingAudioRef.current;
    pendingAudioRef.current = [];
    pendingAudioCharsRef.current = 0;
    for (const data of frames) {
      try {
        socket.send(JSON.stringify({ type: "audio", data }));
      } catch {
        clearPendingAudio();
        return;
      }
    }
  }, [clearPendingAudio]);

  // Detach handlers before closing so a clean disconnect never reports an error.
  const teardown = useCallback(() => {
    transportReadyRef.current = false;
    generationRef.current += 1;
    clearPendingAudio();
    const socket = socketRef.current;
    socketRef.current = null;
    if (!socket) {
      return;
    }
    socket.onopen = null;
    socket.onmessage = null;
    socket.onerror = null;
    socket.onclose = null;
    try {
      socket.close(1000, "client disconnect");
    } catch {
      // Socket already closed; nothing to clean up.
    }
  }, [clearPendingAudio]);

  const connect = useCallback(
    (handshake: LiveHandshake) => {
      teardown();
      emitStatus("connecting");

      const socket = new WebSocket(buildLiveWebSocketUrl());
      socketRef.current = socket;
      const generation = generationRef.current;

      const isStale = () =>
        generation !== generationRef.current || socketRef.current !== socket;

      socket.onopen = () => {
        if (isStale()) {
          return;
        }
        try {
          socket.send(
            JSON.stringify({
              type: "auth",
              sessionId: handshake.sessionId ?? "",
              deviceId: handshake.deviceId ?? "",
              mode: handshake.mode,
            })
          );
        } catch {
          emitStatus("error");
          optionsRef.current.onError?.({
            message: pt.errors.liveStart,
          });
          teardown();
        }
      };

      socket.onmessage = (event: MessageEvent) => {
        if (isStale()) {
          return;
        }
        const raw = typeof event.data === "string" ? event.data : "";
        if (!raw) {
          return;
        }

        let parsed: unknown;
        try {
          parsed = JSON.parse(raw);
        } catch {
          return;
        }

        const frame = asRecord(parsed);
        const type = frame ? asString(frame.type) : undefined;
        if (!frame || !type) {
          return;
        }

        const callbacks = optionsRef.current;
        // Any frame proves the transport is healthy: recover from a status
        // that a non-terminal error had marked.
        const recovered = statusAfterFrame(statusRef.current);
        if (recovered !== statusRef.current) {
          emitStatus(recovered);
        }
        switch (type) {
          case "connected": {
            transportReadyRef.current = true;
            emitStatus("live");
            // Flush in capture order so the first syllables are not lost.
            flushPendingAudio();
            break;
          }
          case "audio": {
            const data = asString(frame.data);
            if (data) {
              callbacks.onAudio?.(data);
            }
            break;
          }
          case "input_transcript": {
            const text = asString(frame.text);
            if (text) {
              // ServerFrame has no `finished` field; the turn boundary below
              // is the canonical finalize signal.
              callbacks.onInputTranscript?.({ text, finished: false });
            }
            break;
          }
          case "output_transcript": {
            const text = asString(frame.text) ?? "";
            const tool = asString(frame.tool);
            const requestId = asString(frame.requestId);
            // Approve-path tool outcomes may carry an empty spoken line; keep
            // the frame so the caller can still show the tool result.
            if (text || tool) {
              callbacks.onOutputTranscript?.({
                text,
                finished: tool !== undefined || !text,
                ...(tool ? { tool } : {}),
                ...(requestId ? { requestId } : {}),
              });
            }
            break;
          }
          case "tool_result": {
            const tool = asString(frame.tool);
            if (tool) {
              callbacks.onToolResult?.({
                ...(asString(frame.requestId)
                  ? { requestId: asString(frame.requestId) }
                  : {}),
                tool,
                spoken: asString(frame.text) ?? "",
                detail: frame.detail,
                ...(asString(frame.code) ? { code: asString(frame.code) } : {}),
                ...(asString(frame.message)
                  ? { message: asString(frame.message) }
                  : {}),
              });
            }
            break;
          }
          case "interrupted": {
            callbacks.onInterrupted?.();
            break;
          }
          case "turn_complete": {
            // The server emits no transcript `finished` field. Empty finished
            // events flush the caller's per-turn buffers exactly once.
            callbacks.onInputTranscript?.({ text: "", finished: true });
            callbacks.onOutputTranscript?.({ text: "", finished: true });
            callbacks.onTurnComplete?.();
            break;
          }
          case "confirmation": {
            callbacks.onConfirmation?.({
              requestId: asString(frame.requestId) ?? "",
              prompt: asString(frame.prompt) ?? "",
              tool: asString(frame.tool) ?? "",
            });
            break;
          }
          case "error": {
            const code = asString(frame.code);
            emitStatus(statusAfterLiveError(statusRef.current, code));
            if (code && statusAfterLiveError(statusRef.current, code) === "error") {
              transportReadyRef.current = false;
            }
            callbacks.onError?.(mapErrorFrame(frame));
            break;
          }
          default:
            break;
        }
      };

      socket.onerror = () => {
        if (isStale()) {
          return;
        }
        emitStatus("error");
        optionsRef.current.onError?.({
          message: pt.errors.liveConnect,
        });
      };

      socket.onclose = () => {
        if (isStale()) {
          return;
        }
        transportReadyRef.current = false;
        socketRef.current = null;
        clearPendingAudio();
        if (statusRef.current !== "error") {
          emitStatus("closed");
        }
      };
    },
    [emitStatus, flushPendingAudio, teardown]
  );

  const disconnect = useCallback(() => {
    teardown();
    emitStatus("closed");
  }, [emitStatus, teardown]);

  const sendFrame = useCallback((frame: Record<string, unknown>) => {
    const socket = socketRef.current;
    if (!socket || socket.readyState !== WebSocket.OPEN) {
      return;
    }
    try {
      socket.send(JSON.stringify(frame));
    } catch {
      // Socket closed between the readyState check and send.
    }
  }, []);

  const sendAudio = useCallback(
    (base64Pcm16: string) => {
      if (!base64Pcm16) {
        return;
      }
      if (!transportReadyRef.current) {
        // The socket is not ready for audio until `connected` arrives. Hold
        // the frames (dropping oldest on overflow) and flush on `connected`.
        // Note this is transport state, not the display status: an error the
        // user can read must not silence the microphone.
        pendingAudioRef.current.push(base64Pcm16);
        pendingAudioCharsRef.current += base64Pcm16.length;
        while (
          pendingAudioCharsRef.current > MAX_BUFFERED_AUDIO_CHARS &&
          pendingAudioRef.current.length > 1
        ) {
          const dropped = pendingAudioRef.current.shift();
          pendingAudioCharsRef.current -= dropped?.length ?? 0;
        }
        return;
      }
      sendFrame({ type: "audio", data: base64Pcm16 });
    },
    [sendFrame]
  );

  const sendText = useCallback(
    (text: string) => {
      const trimmed = text.trim();
      if (!trimmed) {
        return;
      }
      sendFrame({ type: "text", text: trimmed });
    },
    [sendFrame]
  );

  const sendConfirm = useCallback(
    (requestId: string, approve: boolean) => {
      if (!requestId) {
        return;
      }
      // Explicit answer to a server `confirmation` frame; never sent by a timer.
      sendFrame({ type: "confirm", requestId, approve });
    },
    [sendFrame]
  );

  const endTurn = useCallback(() => {
    sendFrame({ type: "end" });
  }, [sendFrame]);

  useEffect(() => teardown, [teardown]);

  return {
    status,
    connect,
    disconnect,
    sendAudio,
    sendText,
    sendConfirm,
    endTurn,
  };
}
