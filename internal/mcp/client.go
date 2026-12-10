package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
	"sync/atomic"
)

// RPCError is a JSON-RPC level failure from the MCP endpoint.
type RPCError struct {
	Code    int
	Message string
}

func (e *RPCError) Error() string {
	if e == nil {
		return "mcp: rpc error"
	}
	return fmt.Sprintf("mcp: rpc error %d: %s", e.Code, e.Message)
}

// CallResult is one tool invocation. Text is the server's JSON document; it is
// passed to the UI unchanged so a failure envelope keeps its fields.
type CallResult struct {
	Text    string
	IsError bool
}

// Client speaks JSON-RPC 2.0 over the MCP Streamable HTTP transport. The
// transport is stateless, so each call is one POST and the server may answer
// with JSON or with a single-event SSE stream.
type Client struct {
	Endpoint string
	HTTP     *http.Client

	nextID atomic.Int64
}

// Initialize negotiates the protocol version and returns the server's choice.
func (c *Client) Initialize(ctx context.Context, token string) (string, error) {
	params := map[string]any{
		"protocolVersion": protocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": ClientName, "version": "1"},
	}
	raw, err := c.call(ctx, token, "", "initialize", params)
	if err != nil {
		return "", err
	}
	var result struct {
		ProtocolVersion string `json:"protocolVersion"`
		ServerInfo      struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"serverInfo"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return "", fmt.Errorf("mcp: decode initialize: %w", err)
	}
	// The initialized notification has no response; the stateless transport
	// does not need it, and a failure here must not fail the connection.
	_, _ = c.call(ctx, token, firstNonEmpty(result.ProtocolVersion, protocolVersion), "notifications/initialized", map[string]any{})
	return firstNonEmpty(result.ProtocolVersion, protocolVersion), nil
}

// CallTool invokes one tool by name. version is the negotiated protocol
// version returned by Initialize.
func (c *Client) CallTool(ctx context.Context, token, version, name string, args map[string]any) (CallResult, error) {
	if strings.TrimSpace(name) == "" {
		return CallResult{}, errors.New("mcp: tool name is required")
	}
	if args == nil {
		args = map[string]any{}
	}
	raw, err := c.call(ctx, token, version, "tools/call", map[string]any{"name": name, "arguments": args})
	if err != nil {
		return CallResult{}, err
	}
	var result struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		StructuredContent json.RawMessage `json:"structuredContent"`
		IsError           bool            `json:"isError"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return CallResult{}, fmt.Errorf("mcp: decode tool result: %w", err)
	}
	text := ""
	for _, block := range result.Content {
		if block.Type == "text" && block.Text != "" {
			text = block.Text
			break
		}
	}
	if text == "" && len(result.StructuredContent) > 0 {
		text = string(result.StructuredContent)
	}
	return CallResult{Text: text, IsError: result.IsError}, nil
}

func (c *Client) call(ctx context.Context, token, version, method string, params any) (json.RawMessage, error) {
	if strings.TrimSpace(c.Endpoint) == "" {
		return nil, ErrDisabled
	}
	body, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      c.nextID.Add(1),
		"method":  method,
		"params":  params,
	})
	if err != nil {
		return nil, fmt.Errorf("mcp: encode %s: %w", method, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("mcp: %s request: %w", method, err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if version != "" {
		req.Header.Set("MCP-Protocol-Version", version)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("mcp: %s: %w", method, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusUnauthorized {
		return nil, unauthorizedError(resp)
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusAccepted {
		return nil, responseError(resp, method)
	}

	mediaType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if mediaType == "text/event-stream" {
		return readSSEResult(resp.Body, method)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	if err != nil {
		return nil, fmt.Errorf("mcp: read %s response: %w", method, err)
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		// A notification has no response body, which is success for it.
		return json.RawMessage("null"), nil
	}
	return decodeRPCPayload(raw, method)
}

func unauthorizedError(resp *http.Response) error {
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxBodyBytes))
	description := resp.Header.Get("WWW-Authenticate")
	if description == "" {
		description = "the server rejected the access token"
	}
	return fmt.Errorf("%w: %s", ErrUnauthorized, description)
}

func responseError(resp *http.Response, method string) error {
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	var payload struct {
		Error       string `json:"error"`
		Message     string `json:"message"`
		Description string `json:"error_description"`
	}
	_ = json.Unmarshal(raw, &payload)
	code := firstNonEmpty(payload.Error, payload.Message, method+"_failed")
	return &HTTPError{Status: resp.StatusCode, Code: code, Description: payload.Description}
}

func readSSEResult(body io.Reader, method string) (json.RawMessage, error) {
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 0, 64*1024), maxBodyBytes)
	var data []string
	for scanner.Scan() {
		line := scanner.Text()
		switch {
		case line == "":
			if len(data) == 0 {
				continue
			}
			payload := strings.Join(data, "\n")
			data = data[:0]
			result, done, err := decodeSSEEvent(payload, method)
			if err != nil || done {
				return result, err
			}
		case strings.HasPrefix(line, ":"):
			// Comment or keep-alive.
		case strings.HasPrefix(line, "data:"):
			data = append(data, strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
		default:
			// event:, id:, retry: carry no result payload.
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("mcp: read %s stream: %w", method, err)
	}
	if len(data) > 0 {
		if result, done, err := decodeSSEEvent(strings.Join(data, "\n"), method); done || err != nil {
			return result, err
		}
	}
	return nil, fmt.Errorf("mcp: %s returned no result event", method)
}

func decodeSSEEvent(payload, method string) (json.RawMessage, bool, error) {
	payload = strings.TrimSpace(payload)
	if payload == "" {
		return nil, false, nil
	}
	// Notifications (progress, log) have no id and are ignored.
	var probe struct {
		ID json.RawMessage `json:"id"`
	}
	if err := json.Unmarshal([]byte(payload), &probe); err != nil || len(probe.ID) == 0 {
		return nil, false, nil
	}
	result, err := decodeRPCPayload([]byte(payload), method)
	return result, true, err
}

func decodeRPCPayload(raw []byte, method string) (json.RawMessage, error) {
	var envelope struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code    int             `json:"code"`
			Message string          `json:"message"`
			Data    json.RawMessage `json:"data"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return nil, fmt.Errorf("mcp: decode %s response: %w", method, err)
	}
	if envelope.Error != nil {
		return nil, &RPCError{Code: envelope.Error.Code, Message: envelope.Error.Message}
	}
	return envelope.Result, nil
}
