// Package mcp implements the client half of the Model Context Protocol over
// Streamable HTTP, plus the OAuth flow a remote server needs before it will
// answer. It knows nothing about Flo's tools or policy: callers decide which
// remote tools exist and who may invoke them.
package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// ProtocolVersion is the revision Flo speaks. Soulbeet implements it; older
// servers answer 400 and the caller reports a readable failure instead of
// guessing a downgrade.
const ProtocolVersion = "2026-07-28"

// ClientName and ClientVersion travel in initialize.clientInfo, so a server's
// connection list names Flo rather than an anonymous client.
const (
	ClientName    = "flo"
	ClientVersion = "1.0"
)

// ErrNoGrant means the actor never connected this server.
var ErrNoGrant = errors.New("mcp: no grant")

// ErrReauthRequired means the refresh token is gone or was rejected; the only
// recovery is a new consent flow.
var ErrReauthRequired = errors.New("mcp: reauthorization required")

// Tool is one tools/list entry, reduced to what Flo's registry needs.
type Tool struct {
	Name        string
	Title       string
	Description string
	InputSchema json.RawMessage
	ReadOnly    bool
	Destructive bool
	Idempotent  bool
	OpenWorld   bool
}

// CallResult is one tools/call answer. Document holds the single JSON document
// every Soulbeet tool returns; Text is the raw text content as a fallback.
type CallResult struct {
	IsError  bool
	Text     string
	Document json.RawMessage
}

// RPCError is a JSON-RPC level failure (transport succeeded, the method did
// not). It preserves the numeric code so callers can distinguish auth from
// protocol mistakes.
type RPCError struct {
	Code    int
	Message string
	Data    json.RawMessage
}

func (e *RPCError) Error() string {
	return fmt.Sprintf("mcp: rpc %d: %s", e.Code, e.Message)
}

// IsUnauthorized reports whether the error means the bearer token is missing,
// expired, or rejected. Callers refresh once before giving up.
func IsUnauthorized(err error) bool {
	var rpc *RPCError
	if errors.As(err, &rpc) {
		return rpc.Code == -32001 || rpc.Code == 401
	}
	var httpErr *HTTPError
	if errors.As(err, &httpErr) {
		return httpErr.Status == 401
	}
	return false
}

// HTTPError is a non-JSON HTTP failure from the endpoint.
type HTTPError struct {
	Status int
	Body   string
}

func (e *HTTPError) Error() string {
	body := e.Body
	if len(body) > 300 {
		body = body[:300] + "…"
	}
	return fmt.Sprintf("mcp: http %d: %s", e.Status, body)
}

// Token is the OAuth token response. RefreshToken is optional because some
// servers rotate it only on every other exchange.
type Token struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
	Scope        string `json:"scope"`
}

// Expiry converts the relative lifetime into an absolute time. A response
// without expires_in is treated as one hour, the Soulbeet default.
func (t Token) Expiry(now time.Time) time.Time {
	lifetime := time.Duration(t.ExpiresIn) * time.Second
	if lifetime <= 0 {
		lifetime = time.Hour
	}
	return now.Add(lifetime)
}

// Metadata is the subset of RFC 8414 / RFC 9728 the client needs.
type Metadata struct {
	Issuer                      string
	AuthorizationEndpoint       string
	TokenEndpoint               string
	RegistrationEndpoint        string
	RevocationEndpoint          string
	ScopesSupported             []string
	CodeChallengeMethods        []string
	Resource                    string
	AuthorizationServerMetadata bool
}

// ServerConfig names one configured MCP server. Name is Flo's own slug (tool
// prefix); URL is the root endpoint, no trailing slash.
type ServerConfig struct {
	Name string
	URL  string
}

// normalizeURL strips a trailing slash so endpoint joins never double one.
func normalizeURL(raw string) string {
	for len(raw) > 1 && raw[len(raw)-1] == '/' {
		raw = raw[:len(raw)-1]
	}
	return raw
}
