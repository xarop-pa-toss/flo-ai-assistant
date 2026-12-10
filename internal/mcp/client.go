package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Client speaks JSON-RPC 2.0 to one Streamable HTTP endpoint. It is safe for
// concurrent use; initialize is cached for initTTL so a restarted server is
// re-handshaked without a process restart.
type Client struct {
	URL  string
	HTTP *http.Client

	mu          sync.Mutex
	initialized bool
	initAt      time.Time
	initResult  json.RawMessage
	nextID      int64
}

// NewClient returns a client for one endpoint. A nil HTTP client gets a
// conservative default: 60 s per call, no redirect following (a bearer token
// must not be forwarded to a different host by a 30x).
func NewClient(url string, hc *http.Client) *Client {
	if hc == nil {
		hc = &http.Client{
			Timeout: 60 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}
	return &Client{URL: normalizeURL(url), HTTP: hc}
}

const initTTL = 10 * time.Minute

// Initialize performs the MCP handshake.
func (c *Client) Initialize(ctx context.Context, token string) error {
	_, err := c.initialize(ctx, token, false)
	return err
}

// ServerInfo names the server and the protocol revision it chose.
type ServerInfo struct {
	Name            string
	Version         string
	ProtocolVersion string
}

// Info runs the handshake and decodes the server identity.
func (c *Client) Info(ctx context.Context, token string) (ServerInfo, error) {
	raw, err := c.initialize(ctx, token, false)
	if err != nil {
		return ServerInfo{}, err
	}
	var payload struct {
		ProtocolVersion string `json:"protocolVersion"`
		ServerInfo      struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"serverInfo"`
	}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &payload)
	}
	return ServerInfo{
		Name:            payload.ServerInfo.Name,
		Version:         payload.ServerInfo.Version,
		ProtocolVersion: payload.ProtocolVersion,
	}, nil
}

func (c *Client) initialize(ctx context.Context, token string, force bool) (json.RawMessage, error) {
	c.mu.Lock()
	if !force && c.initialized && time.Since(c.initAt) < initTTL {
		cached := append(json.RawMessage(nil), c.initResult...)
		c.mu.Unlock()
		return cached, nil
	}
	c.mu.Unlock()

	params := map[string]any{
		"protocolVersion": ProtocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo": map[string]any{
			"name":    ClientName,
			"version": ClientVersion,
		},
	}
	result, err := c.do(ctx, "initialize", params, token)
	if err != nil {
		return nil, err
	}
	// A stateless server accepts the next request without a session id, but
	// the notification is cheap and required by servers that do keep one.
	if err := c.notify(ctx, "notifications/initialized", token); err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.initialized = true
	c.initAt = time.Now()
	c.initResult = append(json.RawMessage(nil), result...)
	c.mu.Unlock()
	return result, nil
}

// ListTools returns every tool the server advertises. Flo still filters this
// through its allowlist; the call exists so a mismatch is visible, not silent.
func (c *Client) ListTools(ctx context.Context, token string) ([]Tool, error) {
	if _, err := c.initialize(ctx, token, false); err != nil {
		return nil, err
	}
	raw, err := c.do(ctx, "tools/list", map[string]any{}, token)
	if err != nil {
		return nil, err
	}
	var payload struct {
		Tools []struct {
			Name        string          `json:"name"`
			Title       string          `json:"title"`
			Description string          `json:"description"`
			InputSchema json.RawMessage `json:"inputSchema"`
			Annotations struct {
				ReadOnlyHint    bool `json:"readOnlyHint"`
				DestructiveHint bool `json:"destructiveHint"`
				IdempotentHint  bool `json:"idempotentHint"`
				OpenWorldHint   bool `json:"openWorldHint"`
			} `json:"annotations"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, fmt.Errorf("mcp: decode tools/list: %w", err)
	}
	out := make([]Tool, 0, len(payload.Tools))
	for _, t := range payload.Tools {
		if strings.TrimSpace(t.Name) == "" {
			continue
		}
		out = append(out, Tool{
			Name:        t.Name,
			Title:       t.Title,
			Description: t.Description,
			InputSchema: t.InputSchema,
			ReadOnly:    t.Annotations.ReadOnlyHint,
			Destructive: t.Annotations.DestructiveHint,
			Idempotent:  t.Annotations.IdempotentHint,
			OpenWorld:   t.Annotations.OpenWorldHint,
		})
	}
	return out, nil
}

// Call invokes one tool. arguments must be a JSON object; a nil value becomes
// {} because Soulbeet rejects a missing arguments field.
func (c *Client) Call(ctx context.Context, token, name string, arguments json.RawMessage) (CallResult, error) {
	if _, err := c.initialize(ctx, token, false); err != nil {
		return CallResult{}, err
	}
	if len(arguments) == 0 {
		arguments = json.RawMessage(`{}`)
	}
	raw, err := c.do(ctx, "tools/call", map[string]any{
		"name":      name,
		"arguments": arguments,
	}, token)
	if err != nil {
		return CallResult{}, err
	}
	return decodeCallResult(raw)
}

func decodeCallResult(raw json.RawMessage) (CallResult, error) {
	var payload struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		StructuredContent json.RawMessage `json:"structuredContent"`
		IsError           bool            `json:"isError"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return CallResult{}, fmt.Errorf("mcp: decode tools/call: %w", err)
	}
	result := CallResult{IsError: payload.IsError}
	if len(payload.StructuredContent) > 0 && !bytes.Equal(payload.StructuredContent, []byte("null")) {
		result.Document = payload.StructuredContent
	}
	for _, content := range payload.Content {
		if content.Type != "text" {
			continue
		}
		if result.Text != "" {
			result.Text += "\n"
		}
		result.Text += content.Text
	}
	if len(result.Document) == 0 && json.Valid([]byte(result.Text)) {
		result.Document = json.RawMessage(result.Text)
	}
	return result, nil
}

func (c *Client) notify(ctx context.Context, method string, token string) error {
	_, err := c.post(ctx, map[string]any{
		"jsonrpc": "2.0",
		"method":  method,
		"params":  map[string]any{},
	}, token)
	return err
}

// do sends one request and returns its result object. A dropped handshake is
// retried once after forcing initialize again.
func (c *Client) do(ctx context.Context, method string, params any, token string) (json.RawMessage, error) {
	raw, err := c.post(ctx, map[string]any{
		"jsonrpc": "2.0",
		"id":      c.nextRequestID(),
		"method":  method,
		"params":  params,
	}, token)
	if err == nil || method == "initialize" || !isNotInitialized(err) {
		return raw, err
	}
	if _, initErr := c.initialize(ctx, token, true); initErr != nil {
		return nil, err
	}
	return c.post(ctx, map[string]any{
		"jsonrpc": "2.0",
		"id":      c.nextRequestID(),
		"method":  method,
		"params":  params,
	}, token)
}

func (c *Client) nextRequestID() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.nextID++
	return c.nextID
}

// post performs the HTTP exchange and extracts the matching JSON-RPC result.
// The endpoint may answer with JSON or with an SSE event stream.
func (c *Client) post(ctx context.Context, payload any, token string) (json.RawMessage, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", ProtocolVersion)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	// No Origin header on purpose: Soulbeet rejects http origins and rejects
	// null, and a server-to-server call has none.

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("mcp: request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return nil, &HTTPError{Status: resp.StatusCode, Body: strings.TrimSpace(string(snippet))}
	}
	// A notification is answered with an empty 202/204: success by definition.
	if resp.StatusCode == http.StatusAccepted || resp.StatusCode == http.StatusNoContent {
		return json.RawMessage("{}"), nil
	}

	contentType := resp.Header.Get("Content-Type")
	if strings.Contains(contentType, "text/event-stream") {
		return readSSE(resp.Body)
	}
	return readJSON(resp.Body)
}

func readJSON(r io.Reader) (json.RawMessage, error) {
	var envelope struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code    int             `json:"code"`
			Message string          `json:"message"`
			Data    json.RawMessage `json:"data"`
		} `json:"error"`
	}
	if err := json.NewDecoder(r).Decode(&envelope); err != nil {
		if errors.Is(err, io.EOF) {
			return json.RawMessage("{}"), nil
		}
		return nil, fmt.Errorf("mcp: decode response: %w", err)
	}
	return envelopeResult(envelope.Error, envelope.Result)
}

func readSSE(r io.Reader) (json.RawMessage, error) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 4<<20)
	var data []string
	flush := func() (json.RawMessage, bool, error) {
		if len(data) == 0 {
			return nil, false, nil
		}
		payload := strings.Join(data, "\n")
		data = data[:0]
		var envelope struct {
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Code    int             `json:"code"`
				Message string          `json:"message"`
				Data    json.RawMessage `json:"data"`
			} `json:"error"`
		}
		if err := json.Unmarshal([]byte(payload), &envelope); err != nil {
			return nil, false, fmt.Errorf("mcp: decode sse event: %w", err)
		}
		// Notifications and progress events carry no result; keep reading.
		if len(envelope.Result) == 0 && envelope.Error == nil {
			return nil, false, nil
		}
		raw, err := envelopeResult(envelope.Error, envelope.Result)
		return raw, true, err
	}
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			raw, done, err := flush()
			if err != nil {
				return nil, err
			}
			if done {
				return raw, nil
			}
			continue
		}
		if strings.HasPrefix(line, "data:") {
			data = append(data, strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("mcp: read sse: %w", err)
	}
	if raw, done, err := flush(); done || err != nil {
		return raw, err
	}
	return nil, errors.New("mcp: stream ended without a response")
}

func envelopeResult(rpcErr *struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}, result json.RawMessage) (json.RawMessage, error) {
	if rpcErr != nil {
		return nil, &RPCError{Code: rpcErr.Code, Message: rpcErr.Message, Data: rpcErr.Data}
	}
	if len(result) == 0 {
		result = json.RawMessage("{}")
	}
	return result, nil
}

func isNotInitialized(err error) bool {
	var rpc *RPCError
	if errors.As(err, &rpc) {
		msg := strings.ToLower(rpc.Message)
		return strings.Contains(msg, "initializ") || strings.Contains(msg, "session")
	}
	var httpErr *HTTPError
	if errors.As(err, &httpErr) {
		return httpErr.Status == http.StatusBadRequest && strings.Contains(strings.ToLower(httpErr.Body), "initializ")
	}
	return false
}
