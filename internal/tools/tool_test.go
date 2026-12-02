package tools

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
)

type sampleDeleteInput struct {
	ItemID string `json:"itemId"`
}

type sampleDeleteTool struct{}

func (sampleDeleteTool) Name() string { return "todo.delete" }

func (sampleDeleteTool) Run(_ context.Context, in sampleDeleteInput, actor auth.AuthSession) (ToolResult, error) {
	if !actor.Allows(true) {
		return ToolResult{
			RequestID: "req_denied",
			Tool:      "todo.delete",
			Spoken:    "I need you to confirm your PIN before changing your tasks.",
			Detail:    json.RawMessage(`{"itemId":"` + in.ItemID + `"}`),
			Error: &ToolError{
				Code:    "unauthorized",
				Message: "private tool access requires an authorized session",
			},
		}, nil
	}

	return ToolResult{
		RequestID: "req_confirm",
		Tool:      "todo.delete",
		Spoken:    "Should I delete task " + in.ItemID + "?",
		Detail:    json.RawMessage(`{"itemId":"` + in.ItemID + `"}`),
		Confirmation: &Confirmation{
			RequestID: "req_confirm",
			Prompt:    "Delete task " + in.ItemID + "?",
			Tool:      "todo.delete",
		},
	}, nil
}

func TestToolResultGoldenJSON(t *testing.T) {
	tests := []struct {
		name   string
		result ToolResult
		want   string
	}{
		{
			name: "success",
			result: ToolResult{
				RequestID: "req_100",
				Tool:      "search.web",
				Spoken:    "I found two results for sourdough starter.",
				Detail:    json.RawMessage(`{"results":[{"title":"Starter Guide"}]}`),
			},
			want: `{"requestId":"req_100","tool":"search.web","spoken":"I found two results for sourdough starter.","detail":{"results":[{"title":"Starter Guide"}]}}`,
		},
		{
			name: "failure",
			result: ToolResult{
				RequestID: "req_101",
				Tool:      "calendar.list",
				Spoken:    "I could not reach your calendar right now.",
				Detail:    json.RawMessage(`{"provider":"infomaniak"}`),
				Error: &ToolError{
					Code:    "upstream_timeout",
					Message: "calendar API timed out after 5s",
				},
			},
			want: `{"requestId":"req_101","tool":"calendar.list","spoken":"I could not reach your calendar right now.","detail":{"provider":"infomaniak"},"error":{"code":"upstream_timeout","message":"calendar API timed out after 5s"}}`,
		},
		{
			name: "confirmation_gate",
			result: ToolResult{
				RequestID: "req_102",
				Tool:      "todo.delete",
				Spoken:    "Should I delete Buy milk from your list?",
				Detail:    json.RawMessage(`{"taskId":"t1"}`),
				Confirmation: &Confirmation{
					RequestID: "req_102",
					Prompt:    "Delete 'Buy milk'?",
					Tool:      "todo.delete",
				},
			},
			want: `{"requestId":"req_102","tool":"todo.delete","spoken":"Should I delete Buy milk from your list?","detail":{"taskId":"t1"},"confirmation":{"requestId":"req_102","prompt":"Delete 'Buy milk'?","tool":"todo.delete"}}`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(tc.result)
			if err != nil {
				t.Fatalf("marshal failed: %v", err)
			}
			if string(raw) != tc.want {
				t.Fatalf("json =\n%s\nwant:\n%s", string(raw), tc.want)
			}
		})
	}
}

func TestToolInterfaceContract(t *testing.T) {
	var tool Tool[sampleDeleteInput] = sampleDeleteTool{}
	if tool.Name() != "todo.delete" {
		t.Fatalf("Name() = %q, want todo.delete", tool.Name())
	}

	guest := auth.AuthSession{Role: auth.RoleGuest}
	deniedRes, err := tool.Run(context.Background(), sampleDeleteInput{ItemID: "t1"}, guest)
	if err != nil {
		t.Fatalf("Run returned unexpected error: %v", err)
	}
	if deniedRes.Error == nil || deniedRes.Error.Code != "unauthorized" || deniedRes.RequestID == "" || deniedRes.Spoken == "" {
		t.Fatalf("expected typed spoken+readable error for guest, got %+v", deniedRes)
	}

	now := time.Now()
	owner := auth.AuthSession{
		ID:           "s1",
		UserID:       "u_owner",
		Role:         auth.RoleOwner,
		ExpiresAt:    now.Add(time.Hour),
		AuthorizedAt: now,
	}
	confirmRes, err := tool.Run(context.Background(), sampleDeleteInput{ItemID: "t1"}, owner)
	if err != nil {
		t.Fatalf("Run returned unexpected error: %v", err)
	}
	if confirmRes.Confirmation == nil || confirmRes.Confirmation.Tool != "todo.delete" {
		t.Fatalf("expected confirmation gate, got %+v", confirmRes)
	}
}
