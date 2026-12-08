package llm

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/opencode"
)

type fakeOpenCode struct {
	requests []opencode.Request
	reply    opencode.Completion
	err      error
}

func (f *fakeOpenCode) Complete(_ context.Context, req opencode.Request) (opencode.Completion, error) {
	f.requests = append(f.requests, req)
	return f.reply, f.err
}

func TestOpenCodeProviderRendersSystemAndToolResults(t *testing.T) {
	fake := &fakeOpenCode{reply: opencode.Completion{Model: "m", Text: "feito"}}
	provider := NewOpenCodeProvider(fake, "flo-u_owner", "m", nil)

	reply, err := provider.Complete(context.Background(), Request{
		Model:  "m",
		System: "system rules",
		Messages: []Message{
			{Role: RoleUser, Content: "lista as tarefas"},
			{Role: RoleAssistant, Content: "", ToolCalls: []ToolCall{{ID: "call_1", Name: "todo_list", Arguments: json.RawMessage(`{}`)}}},
			{Role: RoleTool, Opaque: ToolResults{{ToolCallID: "call_1", Name: "todo_list", Payload: map[string]any{"items": []any{}}}}},
		},
		Tools: []ToolSpec{{Name: "todo_list", Description: "list", Parameters: json.RawMessage(`{"type":"object","properties":{}}`)}},
	})
	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if reply.Text != "feito" || reply.Model != "m" {
		t.Fatalf("reply = %+v", reply)
	}

	req := fake.requests[0]
	if req.SessionID != "flo-u_owner" {
		t.Fatalf("session = %q", req.SessionID)
	}
	if len(req.Messages) != 4 {
		t.Fatalf("messages = %d, want system + user + assistant + tool", len(req.Messages))
	}
	if req.Messages[0].Role != "system" || req.Messages[0].Content != "system rules" {
		t.Fatalf("system message = %+v", req.Messages[0])
	}
	assistant := req.Messages[2]
	if assistant.Role != "assistant" || len(assistant.ToolCalls) != 1 || assistant.ToolCalls[0].ID != "call_1" {
		t.Fatalf("assistant message = %+v", assistant)
	}
	tool := req.Messages[3]
	if tool.Role != "tool" || tool.ToolCallID != "call_1" {
		t.Fatalf("tool message = %+v", tool)
	}
	if tool.Content != `{"items":[]}` {
		t.Fatalf("tool content = %q, want compact JSON payload", tool.Content)
	}
	if len(req.Tools) != 1 || req.Tools[0].Name != "todo_list" {
		t.Fatalf("tools = %+v", req.Tools)
	}
}

func TestOpenCodeProviderEchoesNativeToolTurn(t *testing.T) {
	// A reply carrying calls keeps the provider's raw arguments and ids, and
	// resending the turn uses them verbatim rather than re-encoding.
	calls := []opencode.ToolCall{{ID: "toolu_1", Name: "todo_add", Arguments: `{"title": "pão"}`}}
	fake := &fakeOpenCode{reply: opencode.Completion{Model: "m", Calls: calls}}
	provider := NewOpenCodeProvider(fake, "s", "m", nil)

	first, err := provider.Complete(context.Background(), Request{Model: "m", Messages: []Message{{Role: RoleUser, Content: "add"}}})
	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if len(first.Calls) != 1 || string(first.Calls[0].Arguments) != `{"title": "pão"}` {
		t.Fatalf("calls = %+v", first.Calls)
	}

	_, err = provider.Complete(context.Background(), Request{
		Model: "m",
		Messages: []Message{
			{Role: RoleUser, Content: "add"},
			{Role: RoleAssistant, ToolCalls: first.Calls, Opaque: first.Opaque},
			{Role: RoleTool, Opaque: ToolResults{{ToolCallID: "toolu_1", Name: "todo_add", Payload: map[string]any{"ok": true}}}},
		},
	})
	if err != nil {
		t.Fatalf("second Complete: %v", err)
	}
	assistant := fake.requests[1].Messages[1]
	if assistant.Role != "assistant" || len(assistant.ToolCalls) != 1 {
		t.Fatalf("assistant = %+v", assistant)
	}
	if assistant.ToolCalls[0].ID != "toolu_1" || assistant.ToolCalls[0].Arguments != `{"title": "pão"}` {
		t.Fatalf("native turn not echoed: %+v", assistant.ToolCalls[0])
	}
}

func TestOpenCodeProviderReportsUsage(t *testing.T) {
	fake := &fakeOpenCode{reply: opencode.Completion{
		Model: "m",
		Text:  "ok",
		Usage: opencode.Usage{InputTokens: 40, OutputTokens: 9, ListCost: 0.000038, Allowance: 0.000152},
	}}
	var (
		gotModel     string
		gotAllowance float64
		gotListCost  float64
		called       bool
	)
	provider := NewOpenCodeProvider(fake, "s", "m", func(model string, allowance, listCost float64) {
		called = true
		gotModel, gotAllowance, gotListCost = model, allowance, listCost
	})
	reply, err := provider.Complete(context.Background(), Request{Model: "m"})
	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if !called || gotAllowance != 0.000152 || gotListCost != 0.000038 || gotModel != "m" {
		t.Fatalf("usage hook = %+v/%v/%v called=%v", gotModel, gotAllowance, gotListCost, called)
	}
	if reply.Usage.InputTokens != 40 || reply.Usage.OutputTokens != 9 || reply.Usage.CostUSD != 0.000038 {
		t.Fatalf("usage = %+v", reply.Usage)
	}
}

func TestOpenCodeProviderReturnsTransportErrors(t *testing.T) {
	fake := &fakeOpenCode{err: errors.New("boom")}
	provider := NewOpenCodeProvider(fake, "s", "m", nil)
	if _, err := provider.Complete(context.Background(), Request{Model: "m"}); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err = %v, want the transport error", err)
	}
}

func TestOpenCodeProviderName(t *testing.T) {
	if got := NewOpenCodeProvider(&fakeOpenCode{}, "s", "m", nil).Name(); got != "opencode" {
		t.Fatalf("Name = %q", got)
	}
}
