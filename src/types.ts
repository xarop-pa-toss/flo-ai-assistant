export type AvatarMode = "idle" | "listening" | "thinking" | "speaking";

export type AvatarFrameKey =
  | "base"
  | "talk_mid"
  | "talk_open"
  | "talk_o"
  | "listening"
  | "thinking";

export type LiveConnectionStatus =
  | "disconnected"
  | "connecting"
  | "connected"
  | "error";

export interface Message {
  id: string;
  role: "user" | "assistant" | "tool";
  content: string;
  timestamp: string;
  /** Server conversation this turn belongs to, when known. */
  conversationId?: string;
  /** Server request id for the turn, when known. */
  requestId?: string;
  /** Present only on `role: "tool"` entries. */
  toolResult?: ToolResult;
}

export interface ToolError {
  code: string;
  message: string;
}

export interface Confirmation {
  requestId: string;
  prompt: string;
  tool: string;
}

export interface ToolResult {
  requestId: string;
  tool: string;
  spoken: string;
  detail: unknown;
  error?: ToolError;
  confirmation?: Confirmation;
}

export interface ChatErrorDetail {
  code?: string;
  message: string;
  requestId?: string;
  spoken?: string;
}

/** One UTC day of usage inside the telemetry window. */
export interface TelemetryDay {
  day: string;
  events: number;
  inputTokens: number;
  outputTokens: number;
  latencyP50Ms: number;
  latencyP95Ms: number;
}

/** One model's totals inside the telemetry window. */
export interface TelemetryModelRow {
  model: string;
  events: number;
  inputTokens: number;
  outputTokens: number;
  latencyP50Ms: number;
  latencyP95Ms: number;
}

/** One tool's totals inside the telemetry window. */
export interface TelemetryToolRow {
  tool: string;
  events: number;
  failures: number;
  latencyP50Ms: number;
  latencyP95Ms: number;
}

/** One error code's count inside the telemetry window. */
export interface TelemetryErrorRow {
  code: string;
  events: number;
}

/**
 * Household usage aggregates from `GET /api/telemetry/summary`. Contains no
 * message text; guests receive 403 `guest_forbidden` instead of this shape.
 */
export interface TelemetrySummary {
  generatedAt: string;
  windowDays: number;
  windowStart: string;
  totalEvents: number;
  householdEvents: number;
  guestEvents: number;
  days: TelemetryDay[];
  models: TelemetryModelRow[];
  tools: TelemetryToolRow[];
  errors: TelemetryErrorRow[];
}

export interface ChatApiResponse {
  reply: string;
  audioWavBase64?: string | null;
  requestId?: string;
  model?: string;
  toolResults?: ToolResult[];
}
