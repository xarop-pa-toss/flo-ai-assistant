// Package opencode implements the HTTP client for the OpenCode Go inference
// API. Chat is OpenAI-compatible and requires the x-opencode-session header;
// the catalog and the usage CSV live under the console host.
//
// The API key is only ever sent in the Authorization header: it is never
// logged, embedded in an error, or echoed back in an error body.
package opencode

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	defaultBaseURL    = "https://opencode.ai/inference/go"
	defaultConsoleURL = "https://opencode.ai"
	defaultTimeout    = 90 * time.Second
	maxBodyBytes      = 4 << 20
	sessionHeader     = "x-opencode-session"
)

// Config configures a Client. Zero values fall back to the verified defaults,
// and a nil HTTPClient gets a client with a 90 second timeout.
type Config struct {
	BaseURL    string // default "https://opencode.ai/inference/go"
	ConsoleURL string // default "https://opencode.ai"
	APIKey     string
	HTTPClient *http.Client // optional; default with 90s timeout
}

// Client is safe for concurrent use as long as its HTTPClient is.
type Client struct {
	baseURL    string
	consoleURL string
	apiKey     string
	httpClient *http.Client
}

// New builds a Client from cfg, applying defaults for empty fields.
func New(cfg Config) *Client {
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		base = defaultBaseURL
	}
	console := strings.TrimRight(strings.TrimSpace(cfg.ConsoleURL), "/")
	if console == "" {
		console = defaultConsoleURL
	}
	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: defaultTimeout}
	}
	return &Client{
		baseURL:    base,
		consoleURL: console,
		apiKey:     strings.TrimSpace(cfg.APIKey),
		httpClient: hc,
	}
}

// Message is one conversation turn in the OpenAI-compatible wire shape.
type Message struct {
	Role       string // "system" | "user" | "assistant" | "tool"
	Content    string
	ToolCallID string
	ToolCalls  []ToolCall
}

// ToolCall is one function call requested by the model.
type ToolCall struct {
	ID        string
	Name      string
	Arguments string // raw JSON as returned by the provider
}

// ToolSpec declares one callable tool.
type ToolSpec struct {
	Name        string
	Description string
	Parameters  json.RawMessage // JSON Schema object
}

// Request is one chat completion request.
type Request struct {
	Model       string
	SessionID   string
	Messages    []Message
	Tools       []ToolSpec
	Temperature float64
	MaxTokens   int
}

// Usage reports what one completion consumed. On the Go plan Cost is covered
// by the subscription, so Allowance is the meaningful number: the part of the
// plan allowance this turn used, in USD.
type Usage struct {
	InputTokens  int
	OutputTokens int
	TotalTokens  int
	CacheRead    int
	ListCost     float64
	Allowance    float64
}

// Completion is one successful model reply.
type Completion struct {
	Model        string
	Text         string
	Calls        []ToolCall
	FinishReason string
	Usage        Usage
}

// Complete posts one OpenAI-compatible chat completion to the Go endpoint.
// It fails locally with CodeUpstreamError when SessionID is empty because the
// provider would reject the call anyway, and with CodeUnauthorized when no
// key is configured.
func (c *Client) Complete(ctx context.Context, req Request) (Completion, error) {
	if req.SessionID == "" {
		return Completion{}, &Error{Code: codeUpstreamError, Message: "missing x-opencode-session id"}
	}
	if c.apiKey == "" {
		return Completion{}, &Error{Code: codeUnauthorized, Message: "OpenCode API key is not configured"}
	}

	payload := chatPayload{
		Model:       req.Model,
		Messages:    make([]wireMessage, 0, len(req.Messages)),
		Temperature: req.Temperature,
	}
	if req.MaxTokens > 0 {
		payload.MaxTokens = req.MaxTokens
	}
	for _, m := range req.Messages {
		payload.Messages = append(payload.Messages, outboundMessage(m))
	}
	for _, tool := range req.Tools {
		params := tool.Parameters
		if len(params) == 0 {
			params = json.RawMessage("{}")
		}
		payload.Tools = append(payload.Tools, wireTool{
			Type: "function",
			Function: wireToolFunction{
				Name:        tool.Name,
				Description: tool.Description,
				Parameters:  params,
			},
		})
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return Completion{}, &Error{Code: codeUpstreamError, Message: "encode chat request: " + err.Error()}
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/openai/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		return Completion{}, &Error{Code: codeUpstreamError, Message: "build chat request: " + err.Error()}
	}
	c.authorize(httpReq)
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")
	httpReq.Header.Set(sessionHeader, req.SessionID)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return Completion{}, transportError(err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	if err != nil {
		return Completion{}, transportError(err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return Completion{}, newHTTPError(resp.StatusCode, raw)
	}

	var wire chatResponse
	if err := json.Unmarshal(raw, &wire); err != nil {
		return Completion{}, &Error{
			Status:  resp.StatusCode,
			Code:    codeUpstreamError,
			Message: "decode chat completion: " + err.Error(),
			Body:    truncateBody(raw),
		}
	}
	return wire.completion(), nil
}

// authorize sets the bearer token when one is configured. Catalog reads are
// public, so Models still works without a key.
func (c *Client) authorize(req *http.Request) {
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
}

func outboundMessage(m Message) wireMessage {
	wire := wireMessage{
		Role:       m.Role,
		Content:    m.Content,
		ToolCallID: m.ToolCallID,
	}
	for _, call := range m.ToolCalls {
		typ := "function"
		wire.ToolCalls = append(wire.ToolCalls, wireToolCall{
			ID:   call.ID,
			Type: typ,
			Function: wireFunction{
				Name:      call.Name,
				Arguments: call.Arguments,
			},
		})
	}
	return wire
}

type chatPayload struct {
	Model       string        `json:"model"`
	Messages    []wireMessage `json:"messages"`
	Tools       []wireTool    `json:"tools,omitempty"`
	Temperature float64       `json:"temperature"`
	MaxTokens   int           `json:"max_tokens,omitempty"`
}

type wireMessage struct {
	Role       string         `json:"role"`
	Content    string         `json:"content,omitempty"`
	ToolCallID string         `json:"tool_call_id,omitempty"`
	ToolCalls  []wireToolCall `json:"tool_calls,omitempty"`
}

type wireToolCall struct {
	ID       string       `json:"id"`
	Type     string       `json:"type"`
	Function wireFunction `json:"function"`
}

type wireFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type wireTool struct {
	Type     string           `json:"type"`
	Function wireToolFunction `json:"function"`
}

type wireToolFunction struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
}

type chatResponse struct {
	Model   string `json:"model"`
	Choices []struct {
		Message struct {
			Role      string  `json:"role"`
			Content   *string `json:"content"`
			ToolCalls []struct {
				ID       string `json:"id"`
				Type     string `json:"type"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"message"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage struct {
		PromptTokens        int     `json:"prompt_tokens"`
		CompletionTokens    int     `json:"completion_tokens"`
		TotalTokens         int     `json:"total_tokens"`
		Cost                float64 `json:"cost"`
		PromptTokensDetails struct {
			CachedTokens int `json:"cached_tokens"`
		} `json:"prompt_tokens_details"`
		OpenCode *struct {
			BillingSource string  `json:"billing_source"`
			ListCost      float64 `json:"list_cost"`
			Allowance     float64 `json:"allowance"`
			Tokens        struct {
				Input     int `json:"input"`
				Output    int `json:"output"`
				Reasoning int `json:"reasoning"`
				CacheRead int `json:"cache_read"`
			} `json:"tokens"`
		} `json:"opencode"`
	} `json:"usage"`
}

func (r chatResponse) completion() Completion {
	out := Completion{Model: r.Model}
	if len(r.Choices) > 0 {
		choice := r.Choices[0]
		if choice.Message.Content != nil {
			out.Text = *choice.Message.Content
		}
		out.FinishReason = choice.FinishReason
		for _, call := range choice.Message.ToolCalls {
			out.Calls = append(out.Calls, ToolCall{
				ID:        call.ID,
				Name:      call.Function.Name,
				Arguments: call.Function.Arguments,
			})
		}
		// DeepSeek may leave its tool-call markup in the content instead of the
		// structured field. Strip it from the text, and recover the calls when
		// the provider did not parse them itself.
		text, dsmlCalls := ExtractDSML(out.Text)
		out.Text = text
		if len(out.Calls) == 0 && len(dsmlCalls) > 0 {
			out.Calls = dsmlCalls
		}
	}

	out.Usage = Usage{
		InputTokens:  r.Usage.PromptTokens,
		OutputTokens: r.Usage.CompletionTokens,
		TotalTokens:  r.Usage.TotalTokens,
		CacheRead:    r.Usage.PromptTokensDetails.CachedTokens,
	}
	if oc := r.Usage.OpenCode; oc != nil {
		out.Usage.ListCost = oc.ListCost
		out.Usage.Allowance = oc.Allowance
		out.Usage.CacheRead = oc.Tokens.CacheRead
	} else {
		out.Usage.ListCost = r.Usage.Cost
	}
	return out
}

// truncateBody keeps error bodies bounded when they are attached to errors.
func truncateBody(raw []byte) string {
	const limit = 8 << 10
	s := strings.TrimSpace(string(raw))
	if len(s) > limit {
		return s[:limit]
	}
	return s
}
