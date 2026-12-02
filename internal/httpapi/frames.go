package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
)

const (
	defaultAuthTimeout     = 5 * time.Second
	authHandshakeReadLimit = 8192
	authenticatedReadLimit = 1 << 20
)

// ClientFrame is the canonical WebSocket frame sent from the PWA to Go /live.
type ClientFrame struct {
	Type      string `json:"type"`
	SessionID string `json:"sessionId,omitempty"`
	DeviceID  string `json:"deviceId,omitempty"`
	Mode      string `json:"mode,omitempty"`
	Data      string `json:"data,omitempty"`
	Text      string `json:"text,omitempty"`
}

// ServerFrame is the canonical WebSocket frame sent from Go /live to the PWA.
type ServerFrame struct {
	Type      string `json:"type"`
	SessionID string `json:"sessionId,omitempty"`
	Mode      string `json:"mode,omitempty"`
	Data      string `json:"data,omitempty"`
	Text      string `json:"text,omitempty"`
	SpeakerID string `json:"speakerId,omitempty"`
	RequestID string `json:"requestId,omitempty"`
	Prompt    string `json:"prompt,omitempty"`
	Tool      string `json:"tool,omitempty"`
	Code      string `json:"code,omitempty"`
	Message   string `json:"message,omitempty"`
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
	Reply          string `json:"reply"`
	AudioWavBase64 string `json:"audioWavBase64,omitempty"`
	RequestID      string `json:"requestId"`
	Model          string `json:"model"`
}

// AuthValidator validates an incoming WS auth frame against session storage.
type AuthValidator func(ctx context.Context, frame ClientFrame) error

// LiveSessionHandler runs after the WebSocket auth handshake succeeds.
type LiveSessionHandler func(ctx context.Context, conn *websocket.Conn, authFrame ClientFrame)

// ValidateAuthFrame checks that frame is a well-formed initial WS auth frame.
func ValidateAuthFrame(frame ClientFrame) error {
	if frame.Type != "auth" {
		return errors.New("first frame must have type \"auth\"")
	}
	if strings.TrimSpace(frame.SessionID) == "" {
		return errors.New("sessionId is required")
	}
	if strings.TrimSpace(frame.DeviceID) == "" {
		return errors.New("deviceId is required")
	}
	if frame.Mode != auth.ModeDialogue && frame.Mode != auth.ModeOpen {
		return errors.New("mode must be \"dialogue\" or \"open\"")
	}
	return nil
}

// HandshakeHandler upgrades to WebSocket and enforces that the first message is
// a valid auth frame received within authTimeout. On failure it writes a typed
// ServerFrame error, closes the socket, and never invokes onAuthenticated.
func HandshakeHandler(authTimeout time.Duration, validate AuthValidator, onAuthenticated LiveSessionHandler) gin.HandlerFunc {
	if authTimeout <= 0 {
		authTimeout = defaultAuthTimeout
	}
	upgrader := websocket.Upgrader{
		CheckOrigin: func(*http.Request) bool { return true },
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
