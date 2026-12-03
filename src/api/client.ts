import { ChatApiResponse, ChatErrorDetail, Message } from "../types";
import { getDeviceId, SessionExpiredError } from "../auth/session";

export interface SendChatOptions {
  withAudio?: boolean;
  signal?: AbortSignal;
}

export class ChatApiError extends Error {
  readonly status: number;
  readonly code?: string;
  readonly requestId?: string;
  readonly spoken?: string;

  constructor(
    message: string,
    options: {
      status: number;
      code?: string;
      requestId?: string;
      spoken?: string;
    }
  ) {
    super(message);
    this.name = "ChatApiError";
    this.status = options.status;
    this.code = options.code;
    this.requestId = options.requestId;
    this.spoken = options.spoken;
    Object.setPrototypeOf(this, ChatApiError.prototype);
  }

  toDetail(): ChatErrorDetail {
    const detail: ChatErrorDetail = { message: this.message };
    if (this.code) {
      detail.code = this.code;
    }
    if (this.requestId) {
      detail.requestId = this.requestId;
    }
    if (this.spoken) {
      detail.spoken = this.spoken;
    }
    return detail;
  }
}

function asRecord(value: unknown): Record<string, unknown> | null {
  return value !== null && typeof value === "object"
    ? (value as Record<string, unknown>)
    : null;
}

function asNonEmptyString(value: unknown): string | undefined {
  return typeof value === "string" && value.trim().length > 0
    ? value
    : undefined;
}

async function parseJsonSafely(response: Response): Promise<unknown> {
  const raw = await response.text();
  if (!raw.trim()) {
    return null;
  }
  try {
    return JSON.parse(raw);
  } catch {
    return null;
  }
}

function extractChatError(payload: unknown, status: number): ChatApiError {
  const root = asRecord(payload);
  const rawError = root?.error;

  // Canonical Go typed error: { error: { code, message, requestId, spoken } }
  const typedError = asRecord(rawError);
  if (typedError) {
    const message =
      asNonEmptyString(typedError.message) ?? `Request failed (${status})`;
    return new ChatApiError(message, {
      status,
      code: asNonEmptyString(typedError.code),
      requestId:
        asNonEmptyString(typedError.requestId) ??
        asNonEmptyString(root?.requestId),
      spoken: asNonEmptyString(typedError.spoken),
    });
  }

  // Legacy Express error: { error: "..." }
  const legacyMessage = asNonEmptyString(rawError);
  if (legacyMessage) {
    return new ChatApiError(legacyMessage, {
      status,
      requestId: asNonEmptyString(root?.requestId),
    });
  }

  const fallbackMessage =
    asNonEmptyString(root?.message) ?? `Request failed (${status})`;
  return new ChatApiError(fallbackMessage, {
    status,
    requestId: asNonEmptyString(root?.requestId),
  });
}

export async function sendChatMessage(
  messages: Pick<Message, "role" | "content">[],
  options?: SendChatOptions
): Promise<ChatApiResponse> {
  const response = await fetch("/api/chat", {
    method: "POST",
    headers: {
      "Content-Type": "application/json",
      "X-Flo-Device": getDeviceId(),
    },
    body: JSON.stringify({
      messages: messages.map(({ role, content }) => ({ role, content })),
      withAudio: options?.withAudio ?? true,
    }),
    signal: options?.signal,
    credentials: "same-origin",
  });

  const payload = await parseJsonSafely(response);

  if (!response.ok) {
    const error = extractChatError(payload, response.status);
    if (
      error.code === "unauthenticated" ||
      error.code === "device_mismatch"
    ) {
      throw new SessionExpiredError(
        error.code,
        error.message,
        response.status
      );
    }
    throw error;
  }

  const data = asRecord(payload);
  if (!data) {
    throw new ChatApiError("Invalid response from chat service.", {
      status: response.status,
      code: "invalid_response",
    });
  }

  const reply = data.reply;
  if (typeof reply !== "string") {
    throw new ChatApiError("Invalid response from chat service.", {
      status: response.status,
      code: "invalid_response",
      requestId: asNonEmptyString(data.requestId),
    });
  }

  const rawAudio = data.audioWavBase64;
  const audioWavBase64: string | null | undefined =
    typeof rawAudio === "string"
      ? rawAudio
      : rawAudio === null
        ? null
        : undefined;

  return {
    reply,
    audioWavBase64,
    requestId: asNonEmptyString(data.requestId),
    model: asNonEmptyString(data.model),
  };
}

export function buildLiveWebSocketUrl(
  loc: Pick<Location, "protocol" | "host"> = window.location
): string {
  const protocol = loc.protocol === "https:" ? "wss:" : "ws:";
  return `${protocol}//${loc.host}/live`;
}
