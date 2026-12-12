export type AvatarMode = "idle" | "listening" | "thinking" | "speaking";

export type AvatarFrameKey =
  | "base"
  | "talk_mid"
  | "talk_open"
  | "talk_o"
  | "listening"
  | "thinking"
  | "metal_1"
  | "metal_2"
  | "metal_3"
  | "metal_4"
  | "metal_5"
  | "prodigy_base"
  | "prodigy_talk_mid"
  | "prodigy_talk_open";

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

export type ProviderId = "opencode" | "gemini";

export type ProviderPlanId = "go" | "go-plus" | "go-teams";

/** One purchasable plan of the selected provider. */
export interface ProviderPlan {
  id: ProviderPlanId;
  label: string;
  monthlyUsd: number;
}

/** One chat model in the provider catalog. */
export interface ProviderModel {
  id: string;
  name: string;
  family: string;
  contextLimit: number;
  outputLimit: number;
  monthlyUsd: number;
  featured: boolean;
  toolsSupported: boolean;
}

/** Provider chosen per audience: household and guests. */
export interface ProviderSelection {
  chat: string;
  guest: string;
}

/** One Gemini-only model the key can call, for the per-function pickers. */
export interface ProviderGeminiModel {
  id: string;
  name: string;
}

/** One row of the "model per function" table. */
export interface ProviderFunction {
  id: "chat" | "guest" | "live" | "guest_live" | "search" | "image" | "tts";
  provider: ProviderId;
  model: string;
  defaultModel: string;
  choiceOf: "provider" | "gemini";
  pinned?: boolean;
}

/** Set while the server is serving a fallback model instead of the chosen one. */
export interface ProviderFallbackState {
  active: boolean;
  from?: string;
  to?: string;
  reason?: string;
}

/** `GET/PATCH /api/settings/provider` payload. */
export interface ProviderSettings {
  provider: ProviderId;
  keyConfigured: boolean;
  plan: ProviderPlanId;
  plans: ProviderPlan[];
  selected: ProviderSelection;
  functions: ProviderFunction[];
  geminiModels: ProviderGeminiModel[];
  geminiCatalogError?: string;
  fallback: string[];
  models: ProviderModel[];
  fallbackState: ProviderFallbackState;
}

/** Partial update accepted by `PATCH /api/settings/provider`. */
export interface ProviderSettingsPatch {
  provider?: ProviderId;
  modelChat?: string;
  modelGuest?: string;
  plan?: ProviderPlanId;
  fallback?: string[];
  functions?: Record<string, string>;
  functionProviders?: Record<string, string>;
}

/** Owner's link to the household music server (`GET /api/mcp/status`). No
 * token is ever included: the card only reports link state. */
export interface MCPSettings {
  configured: boolean;
  connected: boolean;
  serverUrl?: string;
  scope?: string;
  expiresAt?: string;
  lastError?: string;
  needsAuth?: boolean;
}

/** Response of `POST /api/settings/elevate`. */
export interface SettingsElevation {
  elevatedUntil: string;
}

/** One day/model spend row of `GET /api/settings/usage`. */
export interface ProviderUsageRow {
  day: string;
  model: string;
  requests: number;
  inputTokens: number;
  outputTokens: number;
  cacheRead: number;
  costUsd: number;
}

/** Used-vs-limit pair for one spending window. */
export interface ProviderUsageWindow {
  used: number;
  limit: number;
}

/** Spend already booked in each rolling window. */
export interface ProviderSpent {
  month: number;
  week: number;
  fiveHour: number;
}

/** Totals of the 30-day usage rows. */
export interface ProviderUsageTotals {
  requests: number;
  costUsd: number;
  inputTokens: number;
  outputTokens: number;
  cacheRead: number;
}

/** `GET /api/settings/usage` payload: allowance, gauges, 30-day rows. */
export interface ProviderUsage {
  asOf: string;
  plan: string;
  monthlyUsd: number;
  spent: ProviderSpent;
  windows: {
    fiveHour: ProviderUsageWindow;
    week: ProviderUsageWindow;
    month: ProviderUsageWindow;
  };
  rows: ProviderUsageRow[];
  totals: ProviderUsageTotals;
}

export interface ChatApiResponse {
  reply: string;
  audioWavBase64?: string | null;
  requestId?: string;
  model?: string;
  toolResults?: ToolResult[];
}
