package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools"
)

const (
	defaultAuthTimeout     = 5 * time.Second
	authHandshakeReadLimit = 8192
	authenticatedReadLimit = 1 << 20
	maxAuthDeviceIDLength  = 256
	maxAuthSessionIDLength = 256
)

// ClientFrame is the canonical WebSocket frame sent from the PWA to Go /live.
type ClientFrame struct {
	Type      string `json:"type"`
	SessionID string `json:"sessionId,omitempty"`
	DeviceID  string `json:"deviceId,omitempty"`
	Mode      string `json:"mode,omitempty"`
	Data      string `json:"data,omitempty"`
	Text      string `json:"text,omitempty"`
	RequestID string `json:"requestId,omitempty"`
	Approve   *bool  `json:"approve,omitempty"`
}

// ServerFrame is the canonical WebSocket frame sent from Go /live to the PWA.
//
// Frame types: connected, audio, input_transcript, output_transcript,
// tool_result, interrupted, turn_complete, error, and confirmation_cancelled
// (an acknowledgement for a cancelled action, never a prompt).
//
// "confirmation" (with a non-empty Prompt) is RESERVED FOR FUTURE USE: no Go
// code emits it today. The /live bridge only advertises live-safe tools and
// never a destructive call that needs an approval surface; destructive calls
// go through POST /api/tools, whose result carries a `confirmation` object.
// The frame stays in the wire contract so a future live confirmation design
// can prompt without a protocol change, and isControlFrame already treats it
// as undroppable. Do not remove it from the PWA's switch.
type ServerFrame struct {
	Type      string          `json:"type"`
	SessionID string          `json:"sessionId,omitempty"`
	Mode      string          `json:"mode,omitempty"`
	Data      string          `json:"data,omitempty"`
	Text      string          `json:"text,omitempty"`
	SpeakerID string          `json:"speakerId,omitempty"`
	RequestID string          `json:"requestId,omitempty"`
	Prompt    string          `json:"prompt,omitempty"`
	Tool      string          `json:"tool,omitempty"`
	Detail    json.RawMessage `json:"detail,omitempty"`
	Code      string          `json:"code,omitempty"`
	Message   string          `json:"message,omitempty"`
}

// ChatMessage is a single turn in POST /api/chat.
type ChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// ChatRequest is the canonical request payload for POST /api/chat.
// WithAudio is a pointer so an omitted field defaults to true, matching the PWA
// which requests spoken replies unless it explicitly opts out.
type ChatRequest struct {
	Messages  []ChatMessage `json:"messages"`
	WithAudio *bool         `json:"withAudio,omitempty"`
}

// AudioRequested reports whether a spoken reply was requested. Omitting
// withAudio defaults to true.
func (r ChatRequest) AudioRequested() bool {
	return r.WithAudio == nil || *r.WithAudio
}

// ChatResponse is the canonical response payload for POST /api/chat.
type ChatResponse struct {
	Reply          string             `json:"reply"`
	AudioWavBase64 string             `json:"audioWavBase64,omitempty"`
	RequestID      string             `json:"requestId"`
	Model          string             `json:"model"`
	ToolResults    []tools.ToolResult `json:"toolResults,omitempty"`
}

// ChatStreamFrame is one NDJSON frame of a streamed POST /api/chat response.
// The `reply` frame carries everything the reader needs to render the answer,
// and arrives before any speech exists; the `audio` frame follows when TTS is
// ready; `done` closes the stream.
type ChatStreamFrame struct {
	Type           string             `json:"type"` // reply | audio | done
	Reply          string             `json:"reply,omitempty"`
	RequestID      string             `json:"requestId,omitempty"`
	Model          string             `json:"model,omitempty"`
	ToolResults    []tools.ToolResult `json:"toolResults,omitempty"`
	AudioWavBase64 string             `json:"audioWavBase64,omitempty"`
}

// AuthValidator validates an incoming WS auth frame against session storage.
type AuthValidator func(ctx context.Context, frame ClientFrame) error

// LiveSessionHandler runs after the WebSocket auth handshake succeeds.
type LiveSessionHandler func(ctx context.Context, conn *websocket.Conn, authFrame ClientFrame)

// ValidateAuthFrame checks that frame is a well-formed initial WS auth frame.
// sessionId is optional until Phase 5 supplies a server-issued session token;
// the browser currently sends only deviceId and mode.
func ValidateAuthFrame(frame ClientFrame) error {
	if frame.Type != "auth" {
		return errors.New("first frame must have type \"auth\"")
	}
	if strings.TrimSpace(frame.DeviceID) == "" {
		return errors.New("deviceId is required")
	}
	if len(frame.DeviceID) > maxAuthDeviceIDLength {
		return errors.New("deviceId is too long")
	}
	if len(frame.SessionID) > maxAuthSessionIDLength {
		return errors.New("sessionId is too long")
	}
	if frame.Mode != auth.ModeDialogue && frame.Mode != auth.ModeOpen {
		return errors.New("mode must be dialogue or open")
	}
	return nil
}

// OriginAllowed reports whether a websocket upgrade for r is permitted when the
// socket was served from host. Requests without an Origin header (native
// clients and tests) are allowed. Otherwise the Origin host must match host, or
// the full origin must equal one of allowedOrigins (FLO_ALLOWED_ORIGINS:
// comma-separated, case-insensitive, trailing slash tolerated).
func OriginAllowed(host string, r *http.Request, allowedOrigins ...string) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return true
	}

	parsed, err := url.Parse(origin)
	if err != nil || parsed.Host == "" {
		return false
	}
	if strings.EqualFold(parsed.Host, strings.TrimSpace(host)) {
		return true
	}

	normalized := normalizeOrigin(origin)
	for _, allowed := range allowedOrigins {
		if entry := normalizeOrigin(allowed); entry != "" && entry == normalized {
			return true
		}
	}
	return false
}

// normalizeOrigin lowercases a scheme://host origin and drops the trailing
// slash. Values without a parseable scheme/host fall back to a trimmed,
// lowercased comparison form.
func normalizeOrigin(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if parsed, err := url.Parse(raw); err == nil && parsed.Host != "" {
		return strings.ToLower(parsed.Scheme) + "://" + strings.ToLower(parsed.Host)
	}
	return strings.ToLower(strings.TrimSuffix(raw, "/"))
}

// HandshakeHandler upgrades to WebSocket and enforces that the first message is
// a valid auth frame received within authTimeout. On failure it writes a typed
// ServerFrame error, closes the socket, and never invokes onAuthenticated.
func HandshakeHandler(authTimeout time.Duration, validate AuthValidator, onAuthenticated LiveSessionHandler) gin.HandlerFunc {
	if authTimeout <= 0 {
		authTimeout = defaultAuthTimeout
	}
	upgrader := websocket.Upgrader{
		CheckOrigin: func(r *http.Request) bool { return OriginAllowed(r.Host, r) },
	}

	return func(c *gin.Context) {
		conn, err := upgrader.Upgrade(c.Writer, c.Request, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()

		if validate == nil {
			writeWSErrorAndClose(conn, "auth_unavailable", "authentication validator is not configured")
			return
		}

		conn.SetReadLimit(authHandshakeReadLimit)

		if err := conn.SetReadDeadline(time.Now().Add(authTimeout)); err != nil {
			writeWSErrorAndClose(conn, "auth_error", "failed to configure auth deadline")
			return
		}

		var frame ClientFrame
		if err := conn.ReadJSON(&frame); err != nil {
			writeWSErrorAndClose(conn, "auth_required", "valid auth frame required as first message")
			return
		}

		if err := ValidateAuthFrame(frame); err != nil {
			writeWSErrorAndClose(conn, "invalid_auth_frame", err.Error())
			return
		}

		if err := validate(c.Request.Context(), frame); err != nil {
			writeWSErrorAndClose(conn, "unauthorized", err.Error())
			return
		}

		if err := conn.SetReadDeadline(time.Time{}); err != nil {
			writeWSErrorAndClose(conn, "internal_error", "failed to clear auth deadline")
			return
		}
		conn.SetReadLimit(authenticatedReadLimit)

		if err := conn.WriteJSON(ServerFrame{
			Type:      "connected",
			SessionID: frame.SessionID,
			Mode:      frame.Mode,
		}); err != nil {
			return
		}

		if onAuthenticated != nil {
			onAuthenticated(c.Request.Context(), conn, frame)
		}
	}
}

func writeWSErrorAndClose(conn *websocket.Conn, code, message string) {
	_ = conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
	_ = conn.WriteJSON(ServerFrame{
		Type:      "error",
		RequestID: newRequestID(),
		Code:      code,
		Message:   message,
	})
	_ = conn.WriteMessage(
		websocket.CloseMessage,
		websocket.FormatCloseMessage(websocket.ClosePolicyViolation, code),
	)
}

func newRequestID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "req_fallback"
	}
	return "req_" + hex.EncodeToString(b[:])
}
