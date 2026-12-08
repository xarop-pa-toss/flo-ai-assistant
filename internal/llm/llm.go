// Package llm defines the provider-neutral shapes behind Flo's text chat and
// tool loop. A provider turns a Request into a Reply; the tool loop in
// internal/httpapi executes the returned calls and feeds the results back as
// RoleTool messages. Gemini and OpenCode Go both implement Provider, and the
// Opaque fields let a provider keep its own native turn representation without
// leaking provider types into callers.
package llm

import (
	"context"
	"encoding/json"
)

// Role is the author of a message in a provider-neutral conversation.
type Role string

const (
	RoleSystem    Role = "system"
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool"
)

// Message is one turn of a conversation as handed to a provider.
type Message struct {
	Role       Role
	Content    string
	ToolCallID string     // set on RoleTool messages
	ToolCalls  []ToolCall // set on assistant turns that requested tools
	Opaque     any        // provider-native turn payload, echoed back untouched
}

// ToolCall is one function call requested by the model.
type ToolCall struct {
	ID        string
	Name      string
	Arguments json.RawMessage
}

// ToolSpec is the provider-neutral declaration of a callable tool.
type ToolSpec struct {
	Name        string
	Description string
	Parameters  json.RawMessage // JSON Schema object
}

// Usage reports what one completion consumed.
type Usage struct {
	InputTokens  int
	OutputTokens int
	CostUSD      float64
}

// Request is one completion request.
type Request struct {
	Model       string
	System      string
	SessionID   string // stable per conversation; required by OpenCode Go
	Messages    []Message
	Tools       []ToolSpec
	Temperature float64
	MaxTokens   int
}

// Reply is one completion result.
type Reply struct {
	Text      string
	Calls     []ToolCall
	Usage     Usage
	Model     string
	Opaque    any // provider-native assistant turn, echoed via Message.Opaque
	Untrusted bool
}

// Provider is implemented by every text-chat backend Flo can run.
type Provider interface {
	// Name is the provider identifier used in settings ("gemini", "opencode").
	Name() string
	Complete(ctx context.Context, req Request) (Reply, error)
}
