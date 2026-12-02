package tools

import (
	"context"
	"encoding/json"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
)

// ToolError is a structured, readable error surfaced alongside a spoken summary.
type ToolError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Confirmation gates destructive tool writes until explicitly approved by the actor.
type Confirmation struct {
	RequestID string `json:"requestId"`
	Prompt    string `json:"prompt"`
	Tool      string `json:"tool"`
}

// ToolResult is the canonical output of every Flo tool execution.
type ToolResult struct {
	RequestID    string          `json:"requestId"`
	Tool         string          `json:"tool"`
	Spoken       string          `json:"spoken"` // 1-3 sentences
	Detail       json.RawMessage `json:"detail"` // readable UI payload
	Error        *ToolError      `json:"error,omitempty"`
	Confirmation *Confirmation   `json:"confirmation,omitempty"`
}

// Tool is the typed contract implemented by every server-side tool adapter.
type Tool[I any] interface {
	Name() string
	Run(ctx context.Context, in I, actor auth.AuthSession) (ToolResult, error)
}
