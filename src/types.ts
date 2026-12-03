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

export interface ChatApiResponse {
  reply: string;
  audioWavBase64?: string | null;
  requestId?: string;
  model?: string;
  toolResults?: ToolResult[];
}
