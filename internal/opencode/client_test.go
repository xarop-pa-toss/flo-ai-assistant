package opencode_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/opencode"
)

const testAPIKey = "oc_sk_test_do_not_log"

func newTestClient(t *testing.T, handler http.HandlerFunc) *opencode.Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return opencode.New(opencode.Config{
		BaseURL:    srv.URL,
		ConsoleURL: srv.URL,
		APIKey:     testAPIKey,
	})
}

type capturedChatRequest struct {
	Model       string  `json:"model"`
	Temperature float64 `json:"temperature"`
	MaxTokens   int     `json:"max_tokens"`
	Messages    []struct {
		Role       string `json:"role"`
		Content    string `json:"content"`
		ToolCallID string `json:"tool_call_id"`
		ToolCalls  []struct {
			ID       string `json:"id"`
			Type     string `json:"type"`
			Function struct {
				Name      string `json:"name"`
				Arguments string `json:"arguments"`
			} `json:"function"`
		} `json:"tool_calls"`
	} `json:"messages"`
	Tools []struct {
		Type     string `json:"type"`
		Function struct {
			Name        string          `json:"name"`
			Description string          `json:"description"`
			Parameters  json.RawMessage `json:"parameters"`
		} `json:"function"`
	} `json:"tools"`
}

func TestCompleteSendsSessionAndParsesToolCalls(t *testing.T) {
	const toolArguments = `{ "a" : 1,  "b": [2, 3] }`
	const response = `{
		"id": "chatcmpl_1",
		"object": "chat.completion",
		"model": "claude-haiku-5-5",
		"choices": [{
			"message": {
				"role": "assistant",
				"content": null,
				"tool_calls": [{
					"id": "toolu_1",
					"type": "function",
					"function": {"name": "todo_list", "arguments": "{ \"a\" : 1,  \"b\": [2, 3] }"}
				}]
			},
			"finish_reason": "tool_calls"
		}],
		"usage": {
			"prompt_tokens": 39,
			"completion_tokens": 21,
			"total_tokens": 60,
			"prompt_tokens_details": {"cached_tokens": 0, "cache_write_tokens": 0},
			"completion_tokens_details": {"reasoning_tokens": 0},
			"cost": 0,
			"opencode": {
				"billing_source": "go",
				"list_cost": 1.44e-05,
				"allowance": 5.76e-05,
				"tokens": {"input": 39, "output": 21, "reasoning": 0, "cache_read": 0, "cache_write_5m": 0, "cache_write_1h": 0}
			}
		}
	}`

	var gotPath, gotSession, gotAuth string
	var gotBody capturedChatRequest
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotSession = r.Header.Get("x-opencode-session")
		gotAuth = r.Header.Get("Authorization")
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("decode request body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, response)
	})

	completion, err := client.Complete(context.Background(), opencode.Request{
		Model:       "claude-haiku-5-5",
		SessionID:   "sess-abc",
		Temperature: 0.2,
		MaxTokens:   256,
		Messages: []opencode.Message{
			{Role: "system", Content: "You are Flo."},
			{Role: "user", Content: "list todos"},
			{Role: "assistant", ToolCalls: []opencode.ToolCall{{ID: "toolu_1", Name: "todo_list", Arguments: "{}"}}},
			{Role: "tool", Content: `{"items":[]}`, ToolCallID: "toolu_1"},
		},
		Tools: []opencode.ToolSpec{{
			Name:        "todo_list",
			Description: "List todos",
			Parameters:  json.RawMessage(`{"type":"object"}`),
		}},
	})
	if err != nil {
		t.Fatalf("Complete error: %v", err)
	}

	if gotPath != "/openai/v1/chat/completions" {
		t.Errorf("path = %q, want /openai/v1/chat/completions", gotPath)
	}
	if gotSession != "sess-abc" {
		t.Errorf("x-opencode-session = %q, want sess-abc", gotSession)
	}
	if gotAuth != "Bearer "+testAPIKey {
		t.Errorf("Authorization = %q, want bearer test key", gotAuth)
	}
	if gotBody.Model != "claude-haiku-5-5" || gotBody.Temperature != 0.2 || gotBody.MaxTokens != 256 {
		t.Errorf("model/temperature/max_tokens = %q/%v/%d", gotBody.Model, gotBody.Temperature, gotBody.MaxTokens)
	}
	if len(gotBody.Messages) != 4 {
		t.Fatalf("len(messages) = %d, want 4", len(gotBody.Messages))
	}
	if gotBody.Messages[0].Role != "system" || gotBody.Messages[0].Content != "You are Flo." {
		t.Errorf("first message = %+v, want system Flo", gotBody.Messages[0])
	}
	if len(gotBody.Messages[2].ToolCalls) != 1 || gotBody.Messages[2].ToolCalls[0].Function.Name != "todo_list" {
		t.Errorf("assistant tool_calls = %+v", gotBody.Messages[2].ToolCalls)
	}
	if gotBody.Messages[3].ToolCallID != "toolu_1" {
		t.Errorf("tool result tool_call_id = %q, want toolu_1", gotBody.Messages[3].ToolCallID)
	}
	if len(gotBody.Tools) != 1 || gotBody.Tools[0].Type != "function" || gotBody.Tools[0].Function.Name != "todo_list" {
		t.Errorf("tools = %+v", gotBody.Tools)
	}
	if string(gotBody.Tools[0].Function.Parameters) != `{"type":"object"}` {
		t.Errorf("tool parameters = %s", gotBody.Tools[0].Function.Parameters)
	}

	if completion.Model != "claude-haiku-5-5" {
		t.Errorf("completion.Model = %q", completion.Model)
	}
	if completion.Text != "" {
		t.Errorf("completion.Text = %q, want empty for null content", completion.Text)
	}
	if completion.FinishReason != "tool_calls" {
		t.Errorf("finish reason = %q", completion.FinishReason)
	}
	if len(completion.Calls) != 1 {
		t.Fatalf("len(calls) = %d, want 1", len(completion.Calls))
	}
	call := completion.Calls[0]
	if call.ID != "toolu_1" || call.Name != "todo_list" {
		t.Errorf("call = %+v", call)
	}
	if call.Arguments != toolArguments {
		t.Errorf("arguments = %q, want byte-for-byte %q", call.Arguments, toolArguments)
	}

	wantUsage := opencode.Usage{
		InputTokens:  39,
		OutputTokens: 21,
		TotalTokens:  60,
		CacheRead:    0,
		ListCost:     1.44e-05,
		Allowance:    5.76e-05,
	}
	if completion.Usage != wantUsage {
		t.Errorf("usage = %+v, want %+v", completion.Usage, wantUsage)
	}
}

func TestCompleteUsageFallsBackToCost(t *testing.T) {
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{
			"model": "m",
			"choices": [{"message": {"role": "assistant", "content": "hi"}, "finish_reason": "stop"}],
			"usage": {"prompt_tokens": 7, "completion_tokens": 3, "total_tokens": 10, "cost": 0.0042}
		}`)
	})

	completion, err := client.Complete(context.Background(), opencode.Request{
		Model:     "m",
		SessionID: "sess-1",
		Messages:  []opencode.Message{{Role: "user", Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("Complete error: %v", err)
	}
	if completion.Text != "hi" {
		t.Errorf("Text = %q, want hi", completion.Text)
	}
	if completion.Usage.ListCost != 0.0042 || completion.Usage.Allowance != 0 {
		t.Errorf("usage = %+v, want ListCost 0.0042 from usage.cost", completion.Usage)
	}
}

func TestCompleteMissingSessionIDFailsBeforeHTTP(t *testing.T) {
	var calls int32
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		_, _ = io.WriteString(w, `{}`)
	})

	_, err := client.Complete(context.Background(), opencode.Request{
		Model:    "m",
		Messages: []opencode.Message{{Role: "user", Content: "hi"}},
	})
	if err == nil {
		t.Fatal("Complete succeeded without a session id")
	}
	code, retryable := opencode.ClassifyError(err)
	if code != "upstream_error" || !retryable {
		t.Errorf("ClassifyError = %q/%v, want upstream_error/true", code, retryable)
	}
	if got := atomic.LoadInt32(&calls); got != 0 {
		t.Errorf("HTTP calls = %d, want 0", got)
	}
}

func TestCompleteWithoutAPIKeyIsUnauthorizedBeforeHTTP(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
	}))
	defer srv.Close()

	client := opencode.New(opencode.Config{BaseURL: srv.URL})
	_, err := client.Complete(context.Background(), opencode.Request{
		Model:     "m",
		SessionID: "sess-1",
		Messages:  []opencode.Message{{Role: "user", Content: "hi"}},
	})
	if code, retryable := opencode.ClassifyError(err); code != "unauthorized" || retryable {
		t.Fatalf("ClassifyError = %q/%v, want unauthorized/false", code, retryable)
	}
	if got := atomic.LoadInt32(&calls); got != 0 {
		t.Errorf("HTTP calls = %d, want 0", got)
	}
}

func TestCompleteErrorClassification(t *testing.T) {
	const modelUnavailableBody = `{"error":{"type":"server_error","message":"Model claude-gone isn't included in OpenCode Go. See the models it includes at https://opencode.ai/console/go."}}`

	tests := []struct {
		name        string
		status      int
		body        string
		wantCode    string
		wantRetry   bool
		wantMessage string
	}{
		{
			name:        "removed model",
			status:      http.StatusBadRequest,
			body:        modelUnavailableBody,
			wantCode:    "model_unavailable",
			wantRetry:   true,
			wantMessage: "isn't included in OpenCode Go",
		},
		{
			name:      "rate limited",
			status:    http.StatusTooManyRequests,
			body:      `{"error":{"message":"slow down"}}`,
			wantCode:  "rate_limited",
			wantRetry: true,
		},
		{
			name:      "quota exceeded",
			status:    http.StatusPaymentRequired,
			body:      `{"error":{"message":"pay up"}}`,
			wantCode:  "quota_exceeded",
			wantRetry: false,
		},
		{
			name:      "unauthorized",
			status:    http.StatusUnauthorized,
			body:      `{"error":{"message":"bad key"}}`,
			wantCode:  "unauthorized",
			wantRetry: false,
		},
		{
			name:      "forbidden",
			status:    http.StatusForbidden,
			body:      `{"error":{"message":"no"}}`,
			wantCode:  "unauthorized",
			wantRetry: false,
		},
		{
			name:      "gateway timeout",
			status:    http.StatusGatewayTimeout,
			body:      ``,
			wantCode:  "timeout",
			wantRetry: true,
		},
		{
			name:      "server error",
			status:    http.StatusInternalServerError,
			body:      `{"error":{"message":"boom"}}`,
			wantCode:  "upstream_error",
			wantRetry: true,
		},
		{
			name:      "generic bad request",
			status:    http.StatusBadRequest,
			body:      `{"error":{"message":"bad request"}}`,
			wantCode:  "upstream_error",
			wantRetry: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = io.WriteString(w, tt.body)
			})

			_, err := client.Complete(context.Background(), opencode.Request{
				Model:     "m",
				SessionID: "sess-1",
				Messages:  []opencode.Message{{Role: "user", Content: "hi"}},
			})
			if err == nil {
				t.Fatal("Complete succeeded, want error")
			}

			var apiErr *opencode.Error
			if !errors.As(err, &apiErr) {
				t.Fatalf("error type = %T, want *opencode.Error", err)
			}
			if apiErr.Status != tt.status {
				t.Errorf("Status = %d, want %d", apiErr.Status, tt.status)
			}
			if tt.wantMessage != "" && !strings.Contains(apiErr.Message, tt.wantMessage) {
				t.Errorf("Message = %q, want contains %q", apiErr.Message, tt.wantMessage)
			}
			if strings.Contains(err.Error(), testAPIKey) {
				t.Errorf("error leaks the API key: %v", err)
			}

			code, retryable := opencode.ClassifyError(err)
			if code != tt.wantCode || retryable != tt.wantRetry {
				t.Errorf("ClassifyError = %q/%v, want %q/%v", code, retryable, tt.wantCode, tt.wantRetry)
			}
		})
	}
}

func TestCompleteContextDeadlineIsTimeout(t *testing.T) {
	client := opencode.New(opencode.Config{
		BaseURL: "https://example.invalid",
		APIKey:  testAPIKey,
		HTTPClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			<-r.Context().Done()
			return nil, r.Context().Err()
		})},
	})

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	_, err := client.Complete(ctx, opencode.Request{
		Model:     "m",
		SessionID: "sess-1",
		Messages:  []opencode.Message{{Role: "user", Content: "hi"}},
	})
	if err == nil {
		t.Fatal("Complete succeeded, want timeout")
	}
	if code, retryable := opencode.ClassifyError(err); code != "timeout" || !retryable {
		t.Errorf("ClassifyError = %q/%v, want timeout/true", code, retryable)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
