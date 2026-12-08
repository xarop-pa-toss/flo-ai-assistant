package llm

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/opencode"
)

// openCodeCaller is the OpenCode surface the adapter needs. Tests substitute a
// fake; production passes *opencode.Client.
type openCodeCaller interface {
	Complete(ctx context.Context, req opencode.Request) (opencode.Completion, error)
}

// openCodeTurn is the native assistant turn kept in Reply.Opaque so a tool
// round can be re-sent with the provider's own call ids and raw arguments.
type openCodeTurn struct {
	Content string
	Calls   []opencode.ToolCall
}

// OpenCodeProvider adapts the OpenCode Go chat-completions API to the
// provider-neutral Provider contract. sessionID is stable per conversation:
// the provider rejects requests without x-opencode-session.
type OpenCodeProvider struct {
	client    openCodeCaller
	sessionID string
	model     string
	onUsage   func(model string, allowance, listCost float64)
}

// NewOpenCodeProvider builds a Provider over client. onUsage, when non-nil, is
// called once per successful completion with the allowance and list cost the
// provider reported, so the caller can record the 5-hour window locally.
func NewOpenCodeProvider(client openCodeCaller, sessionID, model string, onUsage func(model string, allowance, listCost float64)) *OpenCodeProvider {
	return &OpenCodeProvider{client: client, sessionID: strings.TrimSpace(sessionID), model: model, onUsage: onUsage}
}

// Name reports the provider identifier used in settings.
func (p *OpenCodeProvider) Name() string { return "opencode" }

// Complete sends one OpenAI-compatible chat completion and maps the wire shape
// into the neutral Reply.
func (p *OpenCodeProvider) Complete(ctx context.Context, req Request) (Reply, error) {
	model := strings.TrimSpace(req.Model)
	if model == "" {
		model = p.model
	}
	completion, err := p.client.Complete(ctx, opencode.Request{
		Model:       model,
		SessionID:   p.sessionID,
		Messages:    p.messages(req),
		Tools:       p.tools(req.Tools),
		Temperature: req.Temperature,
		MaxTokens:   req.MaxTokens,
	})
	if err != nil {
		return Reply{}, err
	}
	if p.onUsage != nil {
		p.onUsage(completion.Model, completion.Usage.Allowance, completion.Usage.ListCost)
	}

	reply := Reply{
		Text:  strings.TrimSpace(completion.Text),
		Model: completion.Model,
		Usage: Usage{
			InputTokens:  completion.Usage.InputTokens,
			OutputTokens: completion.Usage.OutputTokens,
			CostUSD:      completion.Usage.ListCost,
		},
		Opaque: &openCodeTurn{Content: completion.Text, Calls: completion.Calls},
	}
	for _, call := range completion.Calls {
		reply.Calls = append(reply.Calls, ToolCall{
			ID:        call.ID,
			Name:      call.Name,
			Arguments: json.RawMessage(call.Arguments),
		})
	}
	return reply, nil
}

// messages renders the neutral conversation into the OpenAI wire shape. A
// RoleTool message expands to one tool message per executed call, because the
// API answers each tool_call_id individually.
func (p *OpenCodeProvider) messages(req Request) []opencode.Message {
	out := make([]opencode.Message, 0, len(req.Messages)+2)
	if system := strings.TrimSpace(req.System); system != "" {
		out = append(out, opencode.Message{Role: "system", Content: system})
	}
	for _, msg := range req.Messages {
		switch msg.Role {
		case RoleTool:
			if results, ok := msg.Opaque.(ToolResults); ok {
				for _, result := range results {
					out = append(out, opencode.Message{
						Role:       "tool",
						ToolCallID: result.ToolCallID,
						Content:    toolPayloadString(result.Payload),
					})
				}
				continue
			}
			out = append(out, opencode.Message{Role: "tool", ToolCallID: msg.ToolCallID, Content: msg.Content})
		case RoleAssistant:
			turn, _ := msg.Opaque.(*openCodeTurn)
			if turn == nil {
				wire := opencode.Message{Role: "assistant", Content: msg.Content}
				for _, call := range msg.ToolCalls {
					wire.ToolCalls = append(wire.ToolCalls, opencode.ToolCall{
						ID:        call.ID,
						Name:      call.Name,
						Arguments: string(call.Arguments),
					})
				}
				out = append(out, wire)
				continue
			}
			out = append(out, opencode.Message{Role: "assistant", Content: turn.Content, ToolCalls: turn.Calls})
		default:
			out = append(out, opencode.Message{Role: "user", Content: msg.Content})
		}
	}
	return out
}

// tools converts neutral specs to the wire declaration list.
func (p *OpenCodeProvider) tools(specs []ToolSpec) []opencode.ToolSpec {
	if len(specs) == 0 {
		return nil
	}
	out := make([]opencode.ToolSpec, 0, len(specs))
	for _, spec := range specs {
		out = append(out, opencode.ToolSpec{
			Name:        spec.Name,
			Description: spec.Description,
			Parameters:  spec.Parameters,
		})
	}
	return out
}

// toolPayloadString renders a bounded tool payload as the JSON string the
// provider expects; an empty payload becomes an empty JSON object.
func toolPayloadString(payload map[string]any) string {
	if len(payload) == 0 {
		return "{}"
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return "{}"
	}
	return string(encoded)
}
