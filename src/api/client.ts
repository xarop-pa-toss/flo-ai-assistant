import {
  ChatApiResponse,
  ChatErrorDetail,
  Confirmation,
  MCPSettings,
  Message,
  ProviderFallbackState,
  ProviderId,
  ProviderModel,
  ProviderPlan,
  ProviderPlanId,
  ProviderSettings,
  ProviderFunction,
  ProviderGeminiModel,
  ProviderSettingsPatch,
  ProviderUsage,
  ProviderUsageRow,
  ProviderUsageTotals,
  ProviderUsageWindow,
  SettingsElevation,
  TelemetryDay,
  TelemetryErrorRow,
  TelemetryModelRow,
  TelemetrySummary,
  TelemetryToolRow,
  ToolError,
  ToolResult,
} from "../types";
import { getDeviceId, SessionExpiredError } from "../auth/session";
import { fmt, pt } from "../ui/strings";

/**
 * Hard timeout for a single typed /api/chat round trip. The server allows 30s
 * for the model turn and 30s for TTS, so a shorter client budget would abort
 * turns the server has already persisted. Shared with App.tsx so the two
 * cannot diverge.
 */
export const CHAT_TIMEOUT_MS = 75_000;

export interface SendChatOptions {
  withAudio?: boolean;
  signal?: AbortSignal;
  /**
   * Called as soon as the model turn is ready, before any speech exists.
   * Supplying it switches the request to the streamed NDJSON contract, so the
   * text can be read while TTS is still being synthesized; the promise still
   * resolves with the complete response once the audio frame arrives.
   */
  onReply?: (reply: ChatApiResponse) => void;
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

/** Parse one NDJSON line; a malformed frame is skipped, not fatal. */
function parseJsonLine(line: string): unknown {
  try {
    return JSON.parse(line);
  } catch {
    return null;
  }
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
      asNonEmptyString(typedError.message) ??
      fmt(pt.errors.requestFailed, { status });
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
    asNonEmptyString(root?.message) ??
    fmt(pt.errors.requestFailed, { status });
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
      // Streaming is opt-in per call: without a reply callback the client keeps
      // the single-JSON contract.
      Accept: options?.onReply ? "application/x-ndjson" : "application/json",
    },
    body: JSON.stringify({
      // Tool entries are display-only history; never send them back to the model.
      messages: messages
        .filter(({ role }) => role === "user" || role === "assistant")
        .map(({ role, content }) => ({ role, content })),
      withAudio: options?.withAudio ?? true,
    }),
    signal: options?.signal,
    credentials: "same-origin",
  });

  // The body may be read exactly once: an error is always plain JSON, a
  // successful call is either NDJSON (streaming) or one JSON document. Reading
  // eagerly for both branches locked the stream and broke every streamed reply.
  if (!response.ok) {
    const error = extractChatError(
      await parseJsonSafely(response),
      response.status
    );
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

  if (options?.onReply) {
    return readChatStream(response, options.onReply);
  }

  const data = asRecord(await parseJsonSafely(response));
  if (!data) {
    throw new ChatApiError(pt.errors.invalidChatResponse, {
      status: response.status,
      code: "invalid_response",
    });
  }

  const reply = data.reply;
  if (typeof reply !== "string") {
    throw new ChatApiError(pt.errors.invalidChatResponse, {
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
    toolResults: normalizeToolResults(data.toolResults),
  };
}

/**
 * Read the NDJSON chat stream. The `reply` frame is handed to `onReply` the
 * moment it lands; `audio` fills in the speech; `done` closes. A stream that
 * ends without a reply frame is a protocol failure, not a silent empty answer.
 */
async function readChatStream(
  response: Response,
  onReply: (reply: ChatApiResponse) => void
): Promise<ChatApiResponse> {
  const body = response.body;
  if (!body) {
    throw new ChatApiError(pt.errors.invalidChatResponse, {
      status: response.status,
      code: "invalid_response",
    });
  }

  const reader = body.getReader();
  const decoder = new TextDecoder();
  let buffer = "";
  let result: ChatApiResponse | null = null;
  let finished = false;

  while (!finished) {
    const chunk = await reader.read();
    if (chunk.done) {
      break;
    }
    buffer += decoder.decode(chunk.value, { stream: true });

    let newline = buffer.indexOf("\n");
    while (newline >= 0) {
      const line = buffer.slice(0, newline).trim();
      buffer = buffer.slice(newline + 1);
      newline = buffer.indexOf("\n");
      if (!line) {
        continue;
      }

      const frame = asRecord(parseJsonLine(line));
      if (!frame) {
        continue;
      }
      switch (frame.type) {
        case "reply": {
          const reply = typeof frame.reply === "string" ? frame.reply : "";
          result = {
            reply,
            audioWavBase64: undefined,
            requestId: asNonEmptyString(frame.requestId),
            model: asNonEmptyString(frame.model),
            toolResults: normalizeToolResults(frame.toolResults),
          };
          onReply(result);
          break;
        }
        case "audio": {
          if (result && typeof frame.audioWavBase64 === "string") {
            result = { ...result, audioWavBase64: frame.audioWavBase64 };
          }
          break;
        }
        case "done":
          finished = true;
          break;
        default:
          break;
      }
    }
  }

  if (!result) {
    throw new ChatApiError(pt.errors.invalidChatResponse, {
      status: response.status,
      code: "invalid_response",
    });
  }
  return result;
}

/**
 * Defensive mapping for the fixed backend contract. Missing fields degrade to
 * empty strings instead of throwing so one malformed result cannot blank the
 * transcript.
 */
function normalizeToolResult(value: unknown): ToolResult | null {
  const record = asRecord(value);
  if (!record) {
    return null;
  }

  const result: ToolResult = {
    requestId: asNonEmptyString(record.requestId) ?? "",
    tool: asNonEmptyString(record.tool) ?? "",
    spoken: asNonEmptyString(record.spoken) ?? "",
    detail: record.detail,
  };

  const rawError = asRecord(record.error);
  if (rawError) {
    const error: ToolError = {
      code: asNonEmptyString(rawError.code) ?? "tool_error",
      message: asNonEmptyString(rawError.message) ?? pt.errors.toolFailed,
    };
    result.error = error;
  }

  const rawConfirmation = asRecord(record.confirmation);
  if (rawConfirmation) {
    const confirmation: Confirmation = {
      requestId:
        asNonEmptyString(rawConfirmation.requestId) ?? result.requestId,
      prompt:
        asNonEmptyString(rawConfirmation.prompt) ??
        pt.confirmation.fallbackPrompt,
      tool: asNonEmptyString(rawConfirmation.tool) ?? result.tool,
    };
    result.confirmation = confirmation;
  }

  return result;
}

function normalizeToolResults(value: unknown): ToolResult[] | undefined {
  if (!Array.isArray(value)) {
    return undefined;
  }
  const results: ToolResult[] = [];
  for (const item of value) {
    const result = normalizeToolResult(item);
    if (result) {
      results.push(result);
    }
  }
  return results;
}

function asFiniteNumber(value: unknown): number {
  return typeof value === "number" && Number.isFinite(value) ? value : 0;
}

function normalizeTelemetryDay(value: unknown): TelemetryDay | null {
  const record = asRecord(value);
  if (!record) {
    return null;
  }
  return {
    day: asNonEmptyString(record.day) ?? "",
    events: asFiniteNumber(record.events),
    inputTokens: asFiniteNumber(record.inputTokens),
    outputTokens: asFiniteNumber(record.outputTokens),
    latencyP50Ms: asFiniteNumber(record.latencyP50Ms),
    latencyP95Ms: asFiniteNumber(record.latencyP95Ms),
  };
}

function normalizeTelemetryModel(value: unknown): TelemetryModelRow | null {
  const record = asRecord(value);
  if (!record) {
    return null;
  }
  return {
    model: asNonEmptyString(record.model) ?? "",
    events: asFiniteNumber(record.events),
    inputTokens: asFiniteNumber(record.inputTokens),
    outputTokens: asFiniteNumber(record.outputTokens),
    latencyP50Ms: asFiniteNumber(record.latencyP50Ms),
    latencyP95Ms: asFiniteNumber(record.latencyP95Ms),
  };
}

function normalizeTelemetryTool(value: unknown): TelemetryToolRow | null {
  const record = asRecord(value);
  if (!record) {
    return null;
  }
  return {
    tool: asNonEmptyString(record.tool) ?? "",
    events: asFiniteNumber(record.events),
    failures: asFiniteNumber(record.failures),
    latencyP50Ms: asFiniteNumber(record.latencyP50Ms),
    latencyP95Ms: asFiniteNumber(record.latencyP95Ms),
  };
}

function normalizeTelemetryError(value: unknown): TelemetryErrorRow | null {
  const record = asRecord(value);
  if (!record) {
    return null;
  }
  return {
    code: asNonEmptyString(record.code) ?? "",
    events: asFiniteNumber(record.events),
  };
}

function normalizeTelemetryList<T>(
  value: unknown,
  normalize: (item: unknown) => T | null
): T[] {
  if (!Array.isArray(value)) {
    return [];
  }
  const rows: T[] = [];
  for (const item of value) {
    const row = normalize(item);
    if (row) {
      rows.push(row);
    }
  }
  return rows;
}

/**
 * Household usage aggregates for the telemetry panel. Guests get 403
 * `guest_forbidden`; every other typed failure keeps its code so the panel can
 * show a quiet caption instead of a toast.
 */
export async function fetchTelemetry(
  days: 1 | 7 | 15
): Promise<TelemetrySummary> {
  const response = await fetch(`/api/telemetry/summary?days=${days}`, {
    method: "GET",
    headers: { "X-Flo-Device": getDeviceId() },
    credentials: "same-origin",
  });

  const payload = await parseJsonSafely(response);

  if (!response.ok) {
    const error = extractChatError(payload, response.status);
    if (error.code === "unauthenticated" || error.code === "device_mismatch") {
      throw new SessionExpiredError(error.code, error.message, response.status);
    }
    throw error;
  }

  const data = asRecord(payload);
  if (!data) {
    throw new ChatApiError(pt.errors.invalidTelemetryResponse, {
      status: response.status,
      code: "invalid_response",
    });
  }

  return {
    generatedAt: asNonEmptyString(data.generatedAt) ?? "",
    windowDays: asFiniteNumber(data.windowDays),
    windowStart: asNonEmptyString(data.windowStart) ?? "",
    totalEvents: asFiniteNumber(data.totalEvents),
    householdEvents: asFiniteNumber(data.householdEvents),
    guestEvents: asFiniteNumber(data.guestEvents),
    days: normalizeTelemetryList(data.days, normalizeTelemetryDay),
    models: normalizeTelemetryList(data.models, normalizeTelemetryModel),
    tools: normalizeTelemetryList(data.tools, normalizeTelemetryTool),
    errors: normalizeTelemetryList(data.errors, normalizeTelemetryError),
  };
}

async function postToolRequest(
  path: string,
  body: Record<string, unknown>
): Promise<ToolResult> {
  const response = await fetch(path, {
    method: "POST",
    headers: {
      "Content-Type": "application/json",
      "X-Flo-Device": getDeviceId(),
    },
    body: JSON.stringify(body),
    credentials: "same-origin",
  });

  const payload = await parseJsonSafely(response);

  if (!response.ok) {
    const error = extractChatError(payload, response.status);
    if (error.code === "unauthenticated" || error.code === "device_mismatch") {
      throw new SessionExpiredError(error.code, error.message, response.status);
    }
    throw error;
  }

  const data = asRecord(payload);
  const result = normalizeToolResult(data?.result);
  if (!result) {
    throw new ChatApiError(pt.errors.invalidToolResponse, {
      status: response.status,
      code: "invalid_response",
      requestId: asNonEmptyString(data?.requestId),
    });
  }
  return result;
}

/**
 * Invoke a tool directly by name. Used by the tool-result lists, which must
 * reach the same server contract as a model-issued call. The response is
 * normalized exactly like /api/chat tool results so one handler can consume
 * both.
 */
export async function invokeTool(
  name: string,
  input: Record<string, unknown>
): Promise<ToolResult> {
  return postToolRequest("/api/tools", { tool: name, input });
}

/** Approve or decline a destructive tool request awaiting confirmation. */
export async function confirmTool(
  requestId: string,
  approve: boolean
): Promise<ToolResult> {
  return postToolRequest("/api/tools/confirm", { requestId, approve });
}

/**
 * Persist the member's music volume. The server owns the level, so the
 * confirmed gain — not the requested one — is returned to the caller.
 */
export async function setMusicGain(gain: number): Promise<number> {
  const response = await fetch("/api/music/gain", {
    method: "POST",
    headers: {
      "Content-Type": "application/json",
      "X-Flo-Device": getDeviceId(),
    },
    body: JSON.stringify({ gain }),
    credentials: "same-origin",
  });

  const payload = await parseJsonSafely(response);

  if (!response.ok) {
    const error = extractChatError(payload, response.status);
    if (error.code === "unauthenticated" || error.code === "device_mismatch") {
      throw new SessionExpiredError(error.code, error.message, response.status);
    }
    throw error;
  }

  const data = asRecord(payload);
  const stored = data?.gain;
  if (typeof stored !== "number" || !Number.isFinite(stored)) {
    throw new ChatApiError(pt.errors.invalidToolResponse, {
      status: response.status,
      code: "invalid_response",
      requestId: asNonEmptyString(data?.requestId),
    });
  }
  return Math.min(1, Math.max(0, stored));
}

/** One audio file in the member's library, as the server reports it. */
export interface MusicTrackRow {
  id: string;
  title: string;
  artist: string;
  album: string;
  sizeBytes: number;
}

/** One album row inside the library tree; `name` is empty for untagged files. */
export interface MusicAlbum {
  name: string;
  tracks: MusicTrackRow[];
}

/** One artist row inside the library tree; `name` is empty for untagged files. */
export interface MusicArtist {
  name: string;
  albums: MusicAlbum[];
}

/** One page of the library plus the limits the panel needs to render itself. */
export interface MusicLibraryPage {
  artists: MusicArtist[];
  total: number;
  uploadMaxBytes: number;
  canManage: boolean;
}

/** A saved station/stream, keyed by its source id. */
export interface MusicFavourite {
  source: string;
  label: string;
}

/** A station the server has configured, without its stream URL. */
export interface MusicStation {
  id: string;
  label: string;
}

/** A labelled band of stations (a radio network, SOMA FM, the library). */
export interface MusicSourceGroup {
  id: string;
  label: string;
  sources: MusicStation[];
}

/**
 * Typed failures keep their server code (`file_too_large`, `admin_forbidden`, …)
 * so the panel can caption the exact reason; an expired session still crosses
 * into `SessionExpiredError` like every other call.
 */
function throwMusicError(payload: unknown, status: number): never {
  const error = extractChatError(payload, status);
  if (error.code === "unauthenticated" || error.code === "device_mismatch") {
    throw new SessionExpiredError(error.code, error.message, status);
  }
  throw error;
}

function normalizeMusicTrack(value: unknown): MusicTrackRow | null {
  const record = asRecord(value);
  const id = asNonEmptyString(record?.id);
  if (!id) {
    return null;
  }
  return {
    id,
    title: asNonEmptyString(record?.title) ?? id,
    artist: asNonEmptyString(record?.artist) ?? "",
    album: asNonEmptyString(record?.album) ?? "",
    sizeBytes: asFiniteNumber(record?.sizeBytes),
  };
}

function normalizeMusicAlbum(value: unknown): MusicAlbum | null {
  const record = asRecord(value);
  if (!record || !Array.isArray(record.tracks)) {
    return null;
  }
  return {
    name: asNonEmptyString(record.name) ?? "",
    tracks: normalizeMusicTracks(record.tracks),
  };
}

function normalizeMusicArtist(value: unknown): MusicArtist | null {
  const record = asRecord(value);
  if (!record || !Array.isArray(record.albums)) {
    return null;
  }
  const albums: MusicAlbum[] = [];
  for (const item of record.albums) {
    const album = normalizeMusicAlbum(item);
    if (album) {
      albums.push(album);
    }
  }
  return {
    name: asNonEmptyString(record.name) ?? "",
    albums,
  };
}

/**
 * Fold a flat track list into the artist → album tree. Used only as a
 * fallback for an older server that still answers `{tracks: [...]}`: the panel
 * then gets the same shape instead of a blank library.
 */
function groupTracksIntoArtists(tracks: MusicTrackRow[]): MusicArtist[] {
  const artists: MusicArtist[] = [];
  for (const track of tracks) {
    let artist = artists.find((entry) => entry.name === track.artist);
    if (!artist) {
      artist = { name: track.artist, albums: [] };
      artists.push(artist);
    }
    let album = artist.albums.find((entry) => entry.name === track.album);
    if (!album) {
      album = { name: track.album, tracks: [] };
      artist.albums.push(album);
    }
    album.tracks.push(track);
  }
  return artists;
}

function normalizeMusicStations(value: unknown): MusicStation[] {
  if (!Array.isArray(value)) {
    return [];
  }
  const stations: MusicStation[] = [];
  for (const item of value) {
    const record = asRecord(item);
    const id = asNonEmptyString(record?.id);
    if (!id) {
      continue;
    }
    stations.push({ id, label: asNonEmptyString(record?.label) ?? id });
  }
  return stations;
}

function normalizeMusicGroups(value: unknown): MusicSourceGroup[] {
  if (!Array.isArray(value)) {
    return [];
  }
  const groups: MusicSourceGroup[] = [];
  for (const item of value) {
    const record = asRecord(item);
    const id = asNonEmptyString(record?.id);
    if (!id) {
      continue;
    }
    groups.push({
      id,
      label: asNonEmptyString(record?.label) ?? id,
      sources: normalizeMusicStations(record?.sources),
    });
  }
  return groups;
}

function normalizeMusicFavourite(value: unknown): MusicFavourite | null {
  const record = asRecord(value);
  const source = asNonEmptyString(record?.source);
  if (!source) {
    return null;
  }
  return {
    source,
    label: asNonEmptyString(record?.label) ?? source,
  };
}

function normalizeMusicTracks(value: unknown): MusicTrackRow[] {
  if (!Array.isArray(value)) {
    return [];
  }
  const rows: MusicTrackRow[] = [];
  for (const item of value) {
    const row = normalizeMusicTrack(item);
    if (row) {
      rows.push(row);
    }
  }
  return rows;
}

/** The member's audio library. Guests get 403 `guest_forbidden`. */
export async function listMusicLibrary(): Promise<MusicLibraryPage> {
  const response = await fetch("/api/music/library", {
    method: "GET",
    headers: { "X-Flo-Device": getDeviceId() },
    credentials: "same-origin",
  });

  const payload = await parseJsonSafely(response);

  if (!response.ok) {
    throwMusicError(payload, response.status);
  }

  const data = asRecord(payload);
  const hasArtists = Array.isArray(data?.artists);
  const legacyTracks = data?.tracks;
  if (!data || (!hasArtists && !Array.isArray(legacyTracks))) {
    throw new ChatApiError(pt.errors.invalidToolResponse, {
      status: response.status,
      code: "invalid_response",
    });
  }

  const artists: MusicArtist[] = [];
  if (Array.isArray(data.artists)) {
    for (const item of data.artists) {
      const artist = normalizeMusicArtist(item);
      if (artist) {
        artists.push(artist);
      }
    }
  } else {
    artists.push(...groupTracksIntoArtists(normalizeMusicTracks(legacyTracks)));
  }

  return {
    artists,
    total: asFiniteNumber(data.total),
    uploadMaxBytes: asFiniteNumber(data.uploadMaxBytes),
    canManage: asBoolean(data.canManage),
  };
}

export interface MusicUploadOptions {
  artist?: string;
  album?: string;
}

/**
 * Upload one audio file. The browser sets the multipart boundary, so no
 * `Content-Type` header is written here; the device header keeps the session
 * binding the same as every other member call. Blank artist/album fields are
 * not sent at all, so the server keeps its own metadata for them.
 */
export async function uploadMusicTrack(
  file: File,
  options?: MusicUploadOptions
): Promise<MusicTrackRow> {
  const body = new FormData();
  body.append("file", file);
  const artist = options?.artist?.trim();
  const album = options?.album?.trim();
  if (artist) {
    body.append("artist", artist);
  }
  if (album) {
    body.append("album", album);
  }

  const response = await fetch("/api/music/library", {
    method: "POST",
    headers: { "X-Flo-Device": getDeviceId() },
    body,
    credentials: "same-origin",
  });

  const payload = await parseJsonSafely(response);

  if (!response.ok) {
    throwMusicError(payload, response.status);
  }

  const track = normalizeMusicTrack(asRecord(payload)?.track);
  if (!track) {
    throw new ChatApiError(pt.errors.invalidToolResponse, {
      status: response.status,
      code: "invalid_response",
    });
  }
  return track;
}

/** Remove one owned track; 204 carries no body. */
export async function deleteMusicTrack(id: string): Promise<void> {
  const response = await fetch(
    `/api/music/library/${encodeURIComponent(id)}`,
    {
      method: "DELETE",
      headers: { "X-Flo-Device": getDeviceId() },
      credentials: "same-origin",
    }
  );

  if (!response.ok) {
    const payload = await parseJsonSafely(response);
    throwMusicError(payload, response.status);
  }
}

/**
 * The stations the server may play, grouped by network. Older servers answered
 * a bare `{sources: [...]}`; that is wrapped in one radio group so the drawer
 * still has a section to render.
 */
export async function listMusicStations(): Promise<MusicSourceGroup[]> {
  const response = await fetch("/api/music/sources", {
    method: "GET",
    headers: { "X-Flo-Device": getDeviceId() },
    credentials: "same-origin",
  });
  const payload = await parseJsonSafely(response);
  if (!response.ok) {
    throwMusicError(payload, response.status);
  }
  const data = asRecord(payload);
  if (Array.isArray(data?.groups)) {
    return normalizeMusicGroups(data.groups);
  }
  if (Array.isArray(data?.sources)) {
    return [
      {
        id: "radio-pt",
        label: pt.music.radioFallback,
        sources: normalizeMusicStations(data.sources),
      },
    ];
  }
  return [];
}

export async function listMusicFavourites(): Promise<MusicFavourite[]> {
  const response = await fetch("/api/music/favourites", {
    method: "GET",
    headers: { "X-Flo-Device": getDeviceId() },
    credentials: "same-origin",
  });

  const payload = await parseJsonSafely(response);

  if (!response.ok) {
    throwMusicError(payload, response.status);
  }

  const data = asRecord(payload);
  if (!data || !Array.isArray(data.favourites)) {
    throw new ChatApiError(pt.errors.invalidToolResponse, {
      status: response.status,
      code: "invalid_response",
    });
  }

  const favourites: MusicFavourite[] = [];
  for (const item of data.favourites) {
    const favourite = normalizeMusicFavourite(item);
    if (favourite) {
      favourites.push(favourite);
    }
  }
  return favourites;
}

/** Save a station/stream; 400 `unknown_source` keeps its code. */
export async function addMusicFavourite(source: string): Promise<void> {
  const response = await fetch("/api/music/favourites", {
    method: "POST",
    headers: {
      "Content-Type": "application/json",
      "X-Flo-Device": getDeviceId(),
    },
    body: JSON.stringify({ source }),
    credentials: "same-origin",
  });

  if (!response.ok) {
    const payload = await parseJsonSafely(response);
    throwMusicError(payload, response.status);
  }
}

/** Remove a saved station/stream; the server treats a repeat as success. */
export async function removeMusicFavourite(source: string): Promise<void> {
  const response = await fetch(
    `/api/music/favourites/${encodeURIComponent(source)}`,
    {
      method: "DELETE",
      headers: { "X-Flo-Device": getDeviceId() },
      credentials: "same-origin",
    }
  );

  if (!response.ok) {
    const payload = await parseJsonSafely(response);
    throwMusicError(payload, response.status);
  }
}

export function buildLiveWebSocketUrl(
  loc: Pick<Location, "protocol" | "host"> = window.location
): string {
  const protocol = loc.protocol === "https:" ? "wss:" : "ws:";
  return `${protocol}//${loc.host}/live`;
}

/**
 * One owner-only settings request. Elevation is a normal typed failure (401
 * `elevation_required`) so the panel can ask for the PIN, while an expired
 * session still crosses into `SessionExpiredError` like every other call.
 */
async function settingsRequest(
  path: string,
  method: "GET" | "POST" | "PUT" | "PATCH",
  body?: Record<string, unknown>
): Promise<unknown> {
  const headers: Record<string, string> = { "X-Flo-Device": getDeviceId() };
  if (body) {
    headers["Content-Type"] = "application/json";
  }

  const response = await fetch(path, {
    method,
    headers,
    body: body ? JSON.stringify(body) : undefined,
    credentials: "same-origin",
  });

  const payload = await parseJsonSafely(response);

  if (!response.ok) {
    const error = extractChatError(payload, response.status);
    if (error.code === "unauthenticated" || error.code === "device_mismatch") {
      throw new SessionExpiredError(error.code, error.message, response.status);
    }
    throw error;
  }

  return payload;
}

function asBoolean(value: unknown): boolean {
  return value === true;
}

function asStringList(value: unknown): string[] {
  if (!Array.isArray(value)) {
    return [];
  }
  const list: string[] = [];
  for (const item of value) {
    const entry = asNonEmptyString(item);
    if (entry) {
      list.push(entry);
    }
  }
  return list;
}

function asProviderId(value: unknown): ProviderId {
  return value === "opencode" ? "opencode" : "gemini";
}

function asProviderPlanId(value: unknown): ProviderPlanId {
  switch (value) {
    case "go":
    case "go-plus":
    case "go-teams":
      return value;
    default:
      return "go";
  }
}

function normalizeProviderPlan(value: unknown): ProviderPlan | null {
  const record = asRecord(value);
  if (!record) {
    return null;
  }
  const id = asNonEmptyString(record.id);
  if (!id) {
    return null;
  }
  return {
    id: asProviderPlanId(id),
    label: asNonEmptyString(record.label) ?? id,
    monthlyUsd: asFiniteNumber(record.monthlyUsd),
  };
}

function normalizeProviderModel(value: unknown): ProviderModel | null {
  const record = asRecord(value);
  if (!record) {
    return null;
  }
  const id = asNonEmptyString(record.id);
  if (!id) {
    return null;
  }
  return {
    id,
    name: asNonEmptyString(record.name) ?? id,
    family: asNonEmptyString(record.family) ?? "",
    contextLimit: asFiniteNumber(record.contextLimit),
    outputLimit: asFiniteNumber(record.outputLimit),
    monthlyUsd: asFiniteNumber(record.monthlyUsd),
    featured: asBoolean(record.featured),
    toolsSupported: asBoolean(record.toolsSupported),
  };
}

function normalizeFallbackState(value: unknown): ProviderFallbackState {
  const record = asRecord(value);
  if (!record || !asBoolean(record.active)) {
    return { active: false };
  }
  const state: ProviderFallbackState = { active: true };
  const from = asNonEmptyString(record.from);
  const to = asNonEmptyString(record.to);
  const reason = asNonEmptyString(record.reason);
  if (from) {
    state.from = from;
  }
  if (to) {
    state.to = to;
  }
  if (reason) {
    state.reason = reason;
  }
  return state;
}

function normalizeProviderSettings(payload: unknown, status: number): ProviderSettings {
  const data = asRecord(payload);
  if (!data) {
    throw new ChatApiError(pt.errors.invalidSettingsResponse, {
      status,
      code: "invalid_response",
    });
  }

  const selected = asRecord(data.selected) ?? {};
  const plans: ProviderPlan[] = [];
  if (Array.isArray(data.plans)) {
    for (const item of data.plans) {
      const plan = normalizeProviderPlan(item);
      if (plan) {
        plans.push(plan);
      }
    }
  }

  return {
    provider: asProviderId(data.provider),
    keyConfigured: asBoolean(data.keyConfigured),
    plan: asProviderPlanId(data.plan),
    plans,
    selected: {
      chat: asNonEmptyString(selected.chat) ?? "",
      guest: asNonEmptyString(selected.guest) ?? "",
    },
    fallback: asStringList(data.fallback),
    models: normalizeTelemetryList(data.models, normalizeProviderModel),
    functions: normalizeProviderFunctions(data.functions),
    geminiModels: normalizeGeminiModels(data.geminiModels),
    geminiCatalogError: asNonEmptyString(data.geminiCatalogError) ?? undefined,
    fallbackState: normalizeFallbackState(data.fallbackState),
  };
}

function normalizeProviderFunctions(payload: unknown): ProviderFunction[] {
  if (!Array.isArray(payload)) {
    return [];
  }
  const rows: ProviderFunction[] = [];
  for (const item of payload) {
    const record = asRecord(item);
    if (!record) {
      continue;
    }
    const id = asNonEmptyString(record.id);
    if (!id) {
      continue;
    }
    rows.push({
      id: id as ProviderFunction["id"],
      provider: asProviderId(record.provider),
      model: asNonEmptyString(record.model) ?? "",
      defaultModel: asNonEmptyString(record.defaultModel) ?? "",
      choiceOf: record.choiceOf === "gemini" ? "gemini" : "provider",
    });
  }
  return rows;
}

function normalizeGeminiModels(payload: unknown): ProviderGeminiModel[] {
  if (!Array.isArray(payload)) {
    return [];
  }
  const models: ProviderGeminiModel[] = [];
  for (const item of payload) {
    const record = asRecord(item);
    if (!record) {
      continue;
    }
    const id = asNonEmptyString(record.id);
    if (!id) {
      continue;
    }
    models.push({ id, name: asNonEmptyString(record.name) ?? id });
  }
  return models;
}

function normalizeUsageWindow(value: unknown): ProviderUsageWindow {
  const record = asRecord(value) ?? {};
  return {
    used: asFiniteNumber(record.used),
    limit: asFiniteNumber(record.limit),
  };
}

function normalizeUsageRow(value: unknown): ProviderUsageRow | null {
  const record = asRecord(value);
  if (!record) {
    return null;
  }
  return {
    day: asNonEmptyString(record.day) ?? "",
    model: asNonEmptyString(record.model) ?? "",
    requests: asFiniteNumber(record.requests),
    inputTokens: asFiniteNumber(record.inputTokens),
    outputTokens: asFiniteNumber(record.outputTokens),
    cacheRead: asFiniteNumber(record.cacheRead),
    costUsd: asFiniteNumber(record.costUsd),
  };
}

function normalizeUsageTotals(value: unknown): ProviderUsageTotals {
  const record = asRecord(value) ?? {};
  return {
    requests: asFiniteNumber(record.requests),
    costUsd: asFiniteNumber(record.costUsd),
    inputTokens: asFiniteNumber(record.inputTokens),
    outputTokens: asFiniteNumber(record.outputTokens),
    cacheRead: asFiniteNumber(record.cacheRead),
  };
}

function normalizeProviderUsage(payload: unknown, status: number): ProviderUsage {
  const data = asRecord(payload);
  if (!data) {
    throw new ChatApiError(pt.errors.invalidSettingsResponse, {
      status,
      code: "invalid_response",
    });
  }

  const spent = asRecord(data.spent) ?? {};
  const windows = asRecord(data.windows) ?? {};
  const rows: ProviderUsageRow[] = [];
  if (Array.isArray(data.rows)) {
    for (const item of data.rows) {
      const row = normalizeUsageRow(item);
      if (row) {
        rows.push(row);
      }
    }
  }

  // The design doc calls the allowance `monthlyAllowance`; the frozen panel
  // contract calls it `monthlyUsd`. Accept either and prefer the panel key.
  const monthlyUsd =
    typeof data.monthlyUsd === "number"
      ? asFiniteNumber(data.monthlyUsd)
      : asFiniteNumber(data.monthlyAllowance);

  return {
    asOf: asNonEmptyString(data.asOf) ?? "",
    plan: asNonEmptyString(data.plan) ?? "",
    monthlyUsd,
    spent: {
      month: asFiniteNumber(spent.month),
      week: asFiniteNumber(spent.week),
      fiveHour: asFiniteNumber(spent.fiveHour),
    },
    windows: {
      fiveHour: normalizeUsageWindow(windows.fiveHour),
      week: normalizeUsageWindow(windows.week),
      month: normalizeUsageWindow(windows.month),
    },
    rows,
    totals: normalizeUsageTotals(data.totals),
  };
}

/**
 * Owner-only: the household music server link state. Answers
 * `configured:false` when the integration is off, so the card can say so
 * instead of failing. Never carries a token.
 */
export async function fetchMCPStatus(): Promise<MCPSettings> {
  const payload = await settingsRequest("/api/mcp/status", "GET");
  const data = asRecord(asRecord(payload)?.mcp);
  if (!data) {
    throw new ChatApiError(pt.errors.invalidSettingsResponse, {
      status: 200,
      code: "invalid_response",
    });
  }
  return {
    configured: asBoolean(data.configured),
    connected: asBoolean(data.connected),
    serverUrl: asNonEmptyString(data.serverUrl),
    scope: asNonEmptyString(data.scope),
    expiresAt: asNonEmptyString(data.expiresAt),
    lastError: asNonEmptyString(data.lastError),
    needsAuth: asBoolean(data.needsAuth),
  };
}

/** Owner+PIN-elevated: start the consent flight, returning the URL to visit. */
export async function connectMCP(): Promise<string> {
  const payload = await settingsRequest("/api/mcp/connect", "POST");
  const url = asNonEmptyString(asRecord(payload)?.authorizationUrl);
  if (!url) {
    throw new ChatApiError(pt.errors.invalidSettingsResponse, {
      status: 200,
      code: "invalid_response",
    });
  }
  return url;
}

/** Owner+PIN-elevated: drop the grant. Idempotent server-side. */
export async function disconnectMCP(): Promise<void> {
  await settingsRequest("/api/mcp/disconnect", "POST");
}

/** Owner-only: whether an admin PIN exists yet. The drawer draws "choose"
 * instead of "unlock" from this answer alone, because the owner session is the
 * only proof of identity the household has before the PIN exists. */
export async function fetchAdminState(): Promise<{ adminPinSet: boolean }> {
  const payload = await settingsRequest("/api/admin/state", "GET");
  const data = asRecord(payload);
  if (!data) {
    throw new ChatApiError(pt.errors.invalidSettingsResponse, {
      status: 200,
      code: "invalid_response",
    });
  }
  return { adminPinSet: asBoolean(data.adminPinSet) };
}

/** Owner-only: unlock the settings surface for the elevation TTL. When the
 * household has no admin PIN yet, the same call defines it: `confirm` is the
 * second entry, and the server stores only the hash. */
export async function elevateSettings(
  pin: string,
  confirm?: string
): Promise<SettingsElevation> {
  const payload = await settingsRequest("/api/admin/elevate", "POST", {
    pin,
    ...(confirm === undefined ? {} : { confirm }),
  });
  const data = asRecord(payload);
  if (!data) {
    throw new ChatApiError(pt.errors.invalidSettingsResponse, {
      status: 200,
      code: "invalid_response",
    });
  }
  return { elevatedUntil: asNonEmptyString(data.elevatedUntil) ?? "" };
}

export async function fetchProviderSettings(): Promise<ProviderSettings> {
  const payload = await settingsRequest("/api/admin/provider", "GET");
  return normalizeProviderSettings(payload, 200);
}

export async function saveProviderKey(
  key: string
): Promise<{ keyConfigured: boolean }> {
  const payload = await settingsRequest("/api/admin/provider/key", "PUT", {
    key,
  });
  const data = asRecord(payload);
  if (!data) {
    throw new ChatApiError(pt.errors.invalidSettingsResponse, {
      status: 200,
      code: "invalid_response",
    });
  }
  return { keyConfigured: asBoolean(data.keyConfigured) };
}

export async function updateProviderSettings(
  patch: ProviderSettingsPatch
): Promise<ProviderSettings> {
  const payload = await settingsRequest(
    "/api/admin/provider",
    "PATCH",
    patch as Record<string, unknown>
  );
  return normalizeProviderSettings(payload, 200);
}

export async function fetchProviderUsage(): Promise<ProviderUsage> {
  const payload = await settingsRequest("/api/admin/usage", "GET");
  return normalizeProviderUsage(payload, 200);
}

/** What discovery knows: whether it is configured, the hosts, and the last error. */
export interface HubServices {
  enabled: boolean;
  hosts: string[];
  error: string | null;
}

/**
 * The hostnames the Caddy box publishes for the service hub.
 *
 * Discovery is a convenience: the drawer's hand-written list must keep working
 * when the exporter is unset, offline or broken. So neither call throws — an
 * unreachable endpoint is reported in `error` and the caller keeps showing the
 * previous list.
 */
async function requestHubServices(method: "GET" | "POST"): Promise<HubServices> {
  const path = method === "GET" ? "/api/hub/services" : "/api/hub/refresh";
  try {
    const response = await fetch(path, {
      method,
      headers: { "X-Flo-Device": getDeviceId() },
      credentials: "same-origin",
    });
    if (!response.ok) {
      return { enabled: false, hosts: [], error: `http_${response.status}` };
    }
    const data = asRecord(await parseJsonSafely(response));
    const hosts = data?.hosts;
    const error = data?.error;
    return {
      enabled: data?.enabled === true,
      hosts: Array.isArray(hosts)
        ? hosts.filter((host): host is string => typeof host === "string")
        : [],
      error: typeof error === "string" && error !== "" ? error : null,
    };
  } catch {
    return { enabled: false, hosts: [], error: "unreachable" };
  }
}

/** Read the last known list; never contacts the Caddy box. */
export function fetchHubServices(): Promise<HubServices> {
  return requestHubServices("GET");
}

/** Ask the server to fetch the list right now (the drawer's refresh button). */
export function refreshHubServices(): Promise<HubServices> {
  return requestHubServices("POST");
}

/**
 * Ask the server to probe the hosts the drawer is about to draw.
 *
 * The list travels in the body because only the browser knows it: captions live
 * in src/hub/services.ts and discovery adds hosts the server never sees. Never
 * throws — an unreachable endpoint means "no marks", which is how the list
 * looked before health checks existed, so a broken Flo cannot break the drawer.
 */
export async function checkHubHealth(
  hosts: readonly string[]
): Promise<Record<string, boolean>> {
  if (hosts.length === 0) {
    return {};
  }
  try {
    const response = await fetch("/api/hub/health", {
      method: "POST",
      headers: {
        "Content-Type": "application/json",
        "X-Flo-Device": getDeviceId(),
      },
      credentials: "same-origin",
      body: JSON.stringify({ hosts }),
    });
    if (!response.ok) {
      return {};
    }
    const data = asRecord(await parseJsonSafely(response));
    const rows = data?.hosts;
    if (!Array.isArray(rows)) {
      return {};
    }
    const health: Record<string, boolean> = {};
    for (const entry of rows) {
      const row = asRecord(entry);
      const host = row?.host;
      if (typeof host === "string" && typeof row?.up === "boolean") {
        health[host] = row.up;
      }
    }
    return health;
  } catch {
    return {};
  }
}
