import { useCallback, useEffect, useRef, useState } from "react";
import { fmt, pt } from "../ui/strings";

export type HouseholdRole = "owner" | "wife";
export type AuthRole = HouseholdRole | "guest";
export type AuthMode = "dialogue" | "open";
export type AuthStatus = "loading" | "locked" | "authorized" | "guest";

export interface AuthUser {
  id: string;
  displayName: string;
  role: HouseholdRole;
}

export interface AuthSession {
  /** No longer issued by the server; kept optional for older payloads. */
  id?: string;
  userId: string;
  role: AuthRole;
  deviceId: string;
  mode: AuthMode;
  expiresAt: string;
  authorizedAt: string;
}

export interface AuthPayload {
  session: AuthSession;
  user: AuthUser | null;
}

export interface AuthConfig {
  ttlMinutes: number;
  users: AuthUser[];
  guestAllowed: boolean;
}

export interface HistoryMessage {
  id: string;
  role: "user" | "assistant";
  content: string;
  createdAt: string;
  /** Present when the server can tie a stored turn to its request id. */
  requestId?: string;
}

export interface HistoryResult {
  conversationId: string;
  messages: HistoryMessage[];
}

const DEVICE_ID_STORAGE_KEY = "flo.deviceId";
const DEFAULT_TTL_MINUTES = 60;
const HISTORY_LIMIT = 50;

/** In-memory fallback when Web Storage is blocked (private mode). */
let memoryDeviceId: string | null = null;

function createDeviceId(): string {
  if (
    typeof crypto !== "undefined" &&
    typeof crypto.randomUUID === "function"
  ) {
    return crypto.randomUUID();
  }
  return `dev-${Date.now().toString(36)}-${Math.random()
    .toString(36)
    .slice(2, 10)}`;
}

/**
 * Stable per-browser device id. Persisted so a session survives reloads; the
 * server binds each session to this value. When storage is unavailable the id
 * is random per page load, so a stale server binding fails closed (re-auth)
 * instead of letting every blocked-storage browser share one id.
 */
export function getDeviceId(): string {
  try {
    const existing = localStorage.getItem(DEVICE_ID_STORAGE_KEY);
    if (existing) {
      return existing;
    }
    const created = createDeviceId();
    localStorage.setItem(DEVICE_ID_STORAGE_KEY, created);
    return created;
  } catch {
    if (!memoryDeviceId) {
      memoryDeviceId = createDeviceId();
    }
    return memoryDeviceId;
  }
}

/** The cookie-backed session is gone or was presented from another device. */
export class SessionExpiredError extends Error {
  readonly code: "unauthenticated" | "device_mismatch";
  readonly status: number;

  constructor(
    code: "unauthenticated" | "device_mismatch",
    message: string,
    status = 401
  ) {
    super(message);
    this.name = "SessionExpiredError";
    this.code = code;
    this.status = status;
    Object.setPrototypeOf(this, SessionExpiredError.prototype);
  }
}

/** Readable, typed failure from the auth/history API. */
export class AuthApiError extends Error {
  readonly status: number;
  readonly code?: string;
  readonly requestId?: string;

  constructor(
    message: string,
    options: { status: number; code?: string; requestId?: string }
  ) {
    super(message);
    this.name = "AuthApiError";
    this.status = options.status;
    this.code = options.code;
    this.requestId = options.requestId;
    Object.setPrototypeOf(this, AuthApiError.prototype);
  }
}

function asRecord(value: unknown): Record<string, unknown> | null {
  return value !== null && typeof value === "object"
    ? (value as Record<string, unknown>)
    : null;
}

function asString(value: unknown): string | undefined {
  return typeof value === "string" ? value : undefined;
}

function readableAuthMessage(error: AuthApiError): string {
  switch (error.code) {
    case "too_many_attempts": {
      if (
        error.message &&
        !/try again|wait|tenta de novo|espera/i.test(error.message)
      ) {
        return `${error.message} ${pt.errors.tooManySuffix}`;
      }
      return error.message || pt.errors.tooMany;
    }
    case "invalid_pin":
      return pt.errors.invalidPin;
    case "unauthenticated":
      return pt.errors.sessionEnded;
    case "device_mismatch":
      return pt.errors.deviceMismatch;
    case "guest_history_denied":
      return pt.errors.guestHistory;
    default:
      return error.message.trim() || pt.errors.requestIncomplete;
  }
}

function readableError(error: unknown): string {
  if (error instanceof AuthApiError) {
    return readableAuthMessage(error);
  }
  if (error instanceof SessionExpiredError) {
    return error.code === "device_mismatch"
      ? pt.errors.deviceMismatch
      : pt.errors.sessionEnded;
  }
  if (error instanceof Error && error.message.trim()) {
    return error.message;
  }
  return pt.errors.unreachable;
}

function extractErrorFields(
  payload: unknown,
  status: number
): { code?: string; message: string; requestId?: string } {
  const root = asRecord(payload);
  const rawError = root?.error;

  // Canonical Go typed error: { error: { code, message, requestId } }
  const typed = asRecord(rawError);
  if (typed) {
    return {
      message:
        asString(typed.message)?.trim() ||
        fmt(pt.errors.requestFailed, { status }),
      code: asString(typed.code)?.trim() || undefined,
      requestId: asString(typed.requestId) ?? asString(root?.requestId),
    };
  }

  // Legacy string error: { error: "..." }
  const legacy = asString(rawError)?.trim();
  if (legacy) {
    return { message: legacy, requestId: asString(root?.requestId) };
  }

  return {
    message:
      asString(root?.message)?.trim() ||
      fmt(pt.errors.requestFailed, { status }),
    requestId: asString(root?.requestId),
  };
}

function authErrorFrom(payload: unknown, status: number): AuthApiError {
  const { code, message, requestId } = extractErrorFields(payload, status);
  return new AuthApiError(message, { status, code, requestId });
}

function assertOk(response: Response, payload: unknown): void {
  if (response.ok) {
    return;
  }
  const error = authErrorFrom(payload, response.status);
  if (error.code === "unauthenticated" || error.code === "device_mismatch") {
    throw new SessionExpiredError(
      error.code,
      readableAuthMessage(error),
      response.status
    );
  }
  throw error;
}

function parseUser(value: unknown): AuthUser | null {
  const record = asRecord(value);
  if (!record) {
    return null;
  }
  const id = asString(record.id)?.trim();
  const displayName = asString(record.displayName)?.trim();
  const role =
    record.role === "owner" || record.role === "wife" ? record.role : null;
  if (!id || !displayName || !role) {
    return null;
  }
  return { id, displayName, role };
}

function parseSession(value: unknown): AuthSession | null {
  const record = asRecord(value);
  if (!record) {
    return null;
  }
  const role =
    record.role === "owner" ||
    record.role === "wife" ||
    record.role === "guest"
      ? record.role
      : null;
  if (!role) {
    return null;
  }
  const id = asString(record.id);
  return {
    ...(id ? { id } : {}),
    userId: asString(record.userId) ?? "",
    role,
    deviceId: asString(record.deviceId) ?? "",
    mode: record.mode === "open" ? "open" : "dialogue",
    expiresAt: asString(record.expiresAt) ?? "",
    authorizedAt: asString(record.authorizedAt) ?? "",
  };
}

function parseAuthPayload(payload: unknown, status: number): AuthPayload {
  const root = asRecord(payload);
  const session = parseSession(root?.session);
  if (!session) {
    throw new AuthApiError(pt.errors.signInRead, {
      status,
      code: "invalid_response",
      requestId: asString(root?.requestId),
    });
  }
  return { session, user: parseUser(root?.user) };
}

function parseAuthConfig(payload: unknown): AuthConfig {
  const root = asRecord(payload);
  const candidate = root?.users;
  const rawUsers: unknown[] = Array.isArray(candidate) ? candidate : [];
  const users: AuthUser[] = [];
  for (const entry of rawUsers) {
    const user = parseUser(entry);
    if (user) {
      users.push(user);
    }
  }
  const ttl = root?.ttlMinutes;
  return {
    ttlMinutes:
      typeof ttl === "number" && Number.isFinite(ttl) && ttl > 0
        ? ttl
        : DEFAULT_TTL_MINUTES,
    users,
    guestAllowed: root?.guestAllowed === true,
  };
}

function parseHistory(payload: unknown): HistoryResult {
  const root = asRecord(payload);
  const candidate = root?.messages;
  const rawMessages: unknown[] = Array.isArray(candidate) ? candidate : [];
  const messages: HistoryMessage[] = [];
  for (const entry of rawMessages) {
    const record = asRecord(entry);
    if (!record) {
      continue;
    }
    const id = asString(record.id);
    const content = asString(record.content);
    const role =
      record.role === "user" || record.role === "assistant"
        ? record.role
        : null;
    if (!id || content === undefined || !role) {
      continue;
    }
    const requestId = asString(record.requestId)?.trim();
    messages.push({
      id,
      role,
      content,
      createdAt: asString(record.createdAt) ?? "",
      ...(requestId ? { requestId } : {}),
    });
  }
  return {
    conversationId: asString(root?.conversationId) ?? "",
    messages,
  };
}

async function requestJson(
  path: string,
  init: RequestInit = {}
): Promise<{ response: Response; payload: unknown }> {
  const headers = new Headers(init.headers);
  headers.set("X-Flo-Device", getDeviceId());
  if (
    init.body !== undefined &&
    init.body !== null &&
    !headers.has("Content-Type")
  ) {
    headers.set("Content-Type", "application/json");
  }

  const response = await fetch(path, {
    ...init,
    headers,
    credentials: "same-origin",
  });

  const raw = await response.text();
  let payload: unknown = null;
  if (raw.trim()) {
    try {
      payload = JSON.parse(raw);
    } catch {
      payload = null;
    }
  }
  return { response, payload };
}

export async function getAuthConfig(): Promise<AuthConfig> {
  const { response, payload } = await requestJson("/api/auth/config");
  if (!response.ok) {
    throw authErrorFrom(payload, response.status);
  }
  return parseAuthConfig(payload);
}

export async function requestPinLogin(
  userId: string,
  pin: string,
  mode: AuthMode
): Promise<AuthPayload> {
  const { response, payload } = await requestJson("/api/auth/pin", {
    method: "POST",
    body: JSON.stringify({ userId, deviceId: getDeviceId(), pin, mode }),
  });
  assertOk(response, payload);
  return parseAuthPayload(payload, response.status);
}

export async function requestGuestEntry(
  mode: AuthMode
): Promise<AuthPayload> {
  const { response, payload } = await requestJson("/api/auth/guest", {
    method: "POST",
    body: JSON.stringify({ deviceId: getDeviceId(), mode }),
  });
  assertOk(response, payload);
  return parseAuthPayload(payload, response.status);
}

/** Returns null on 401 instead of throwing, so callers can show the lock screen. */
export async function requestCurrentSession(): Promise<AuthPayload | null> {
  const { response, payload } = await requestJson("/api/auth/session");
  if (response.status === 401) {
    return null;
  }
  assertOk(response, payload);
  return parseAuthPayload(payload, response.status);
}

export async function requestLock(): Promise<void> {
  const { response, payload } = await requestJson("/api/auth/lock", {
    method: "POST",
  });
  if (!response.ok && response.status !== 401) {
    throw authErrorFrom(payload, response.status);
  }
}

export async function fetchHistory(
  limit: number = HISTORY_LIMIT
): Promise<HistoryResult> {
  const safeLimit = Math.max(
    1,
    Math.min(200, Math.trunc(limit) || HISTORY_LIMIT)
  );
  const { response, payload } = await requestJson(
    `/api/history?limit=${safeLimit}`
  );
  assertOk(response, payload);
  return parseHistory(payload);
}

/** Drops today's conversation on the server so a stuck thread is abandoned. */
export async function resetHistory(): Promise<void> {
  const { response, payload } = await requestJson("/api/history", {
    method: "DELETE",
  });
  if (!response.ok) {
    throw authErrorFrom(payload, response.status);
  }
}

export interface UseAuthSessionResult {
  status: AuthStatus;
  session: AuthSession | null;
  user: AuthUser | null;
  config: AuthConfig | null;
  error: string | null;
  loginWithPin: (
    userId: string,
    pin: string,
    mode: AuthMode
  ) => Promise<boolean>;
  enterAsGuest: (mode: AuthMode) => Promise<boolean>;
  lock: () => Promise<void>;
  refresh: () => Promise<void>;
}

/**
 * Owns the cookie-backed auth session. 401 is a normal state (`locked`), not
 * an error. Callbacks and in-flight responses are guarded by refs so a stale
 * request can never overwrite a newer state.
 */
export function useAuthSession(): UseAuthSessionResult {
  const [status, setStatus] = useState<AuthStatus>("loading");
  const [session, setSession] = useState<AuthSession | null>(null);
  const [user, setUser] = useState<AuthUser | null>(null);
  const [config, setConfig] = useState<AuthConfig | null>(null);
  const [error, setError] = useState<string | null>(null);

  const mountedRef = useRef(true);
  const requestRef = useRef(0);
  const configRef = useRef<AuthConfig | null>(null);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  const isCurrent = useCallback(
    (requestId: number) =>
      mountedRef.current && requestRef.current === requestId,
    []
  );

  const clearIdentity = useCallback(() => {
    setSession(null);
    setUser(null);
    setStatus("locked");
  }, []);

  const applyPayload = useCallback((payload: AuthPayload) => {
    setSession(payload.session);
    setUser(payload.user);
    setStatus(payload.session.role === "guest" ? "guest" : "authorized");
    setError(null);
  }, []);

  const refresh = useCallback(async () => {
    const requestId = ++requestRef.current;
    try {
      if (!configRef.current) {
        const nextConfig = await getAuthConfig();
        if (!isCurrent(requestId)) {
          return;
        }
        configRef.current = nextConfig;
        setConfig(nextConfig);
      }

      const payload = await requestCurrentSession();
      if (!isCurrent(requestId)) {
        return;
      }
      if (!payload) {
        clearIdentity();
        setError(null);
        return;
      }
      applyPayload(payload);
    } catch (err: unknown) {
      if (!isCurrent(requestId)) {
        return;
      }
      clearIdentity();
      setError(readableError(err));
    }
  }, [applyPayload, clearIdentity, isCurrent]);

  useEffect(() => {
    void refresh();
  }, [refresh]);

  const loginWithPin = useCallback(
    async (
      userId: string,
      pin: string,
      mode: AuthMode
    ): Promise<boolean> => {
      const requestId = ++requestRef.current;
      setError(null);
      try {
        const payload = await requestPinLogin(userId, pin, mode);
        if (!isCurrent(requestId)) {
          return false;
        }
        applyPayload(payload);
        return true;
      } catch (err: unknown) {
        if (!isCurrent(requestId)) {
          return false;
        }
        setError(readableError(err));
        return false;
      }
    },
    [applyPayload, isCurrent]
  );

  const enterAsGuest = useCallback(
    async (mode: AuthMode): Promise<boolean> => {
      const requestId = ++requestRef.current;
      setError(null);
      try {
        const payload = await requestGuestEntry(mode);
        if (!isCurrent(requestId)) {
          return false;
        }
        applyPayload(payload);
        return true;
      } catch (err: unknown) {
        if (!isCurrent(requestId)) {
          return false;
        }
        setError(readableError(err));
        return false;
      }
    },
    [applyPayload, isCurrent]
  );

  const lock = useCallback(async (): Promise<void> => {
    requestRef.current += 1;
    clearIdentity();
    setError(null);
    try {
      await requestLock();
    } catch {
      // The local lock stands even when the network call fails.
    }
  }, [clearIdentity]);

  return {
    status,
    session,
    user,
    config,
    error,
    loginWithPin,
    enterAsGuest,
    lock,
    refresh,
  };
}
