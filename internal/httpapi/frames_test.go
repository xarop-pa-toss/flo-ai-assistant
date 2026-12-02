package httpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/httpapi"
)

func TestGoldenJSONContracts(t *testing.T) {
	tests := []struct {
		name string
		val  any
		want string
	}{
		{
			name: "client_auth",
			val:  httpapi.ClientFrame{Type: "auth", SessionID: "s1", DeviceID: "d1", Mode: "dialogue"},
			want: `{"type":"auth","sessionId":"s1","deviceId":"d1","mode":"dialogue"}`,
		},
		{
			name: "client_audio",
			val:  httpapi.ClientFrame{Type: "audio", Data: "AAAA"},
			want: `{"type":"audio","data":"AAAA"}`,
		},
		{
			name: "server_connected",
			val:  httpapi.ServerFrame{Type: "connected", SessionID: "s1", Mode: "open"},
			want: `{"type":"connected","sessionId":"s1","mode":"open"}`,
		},
		{
			name: "server_input_transcript",
			val:  httpapi.ServerFrame{Type: "input_transcript", Text: "Hey Flo", SpeakerID: "u_owner"},
			want: `{"type":"input_transcript","text":"Hey Flo","speakerId":"u_owner"}`,
		},
		{
			name: "server_confirmation",
			val:  httpapi.ServerFrame{Type: "confirmation", RequestID: "req_1", Prompt: "Delete task?", Tool: "todo.delete"},
			want: `{"type":"confirmation","requestId":"req_1","prompt":"Delete task?","tool":"todo.delete"}`,
		},
		{
			name: "server_error",
			val:  httpapi.ServerFrame{Type: "error", RequestID: "req_2", Code: "unauthorized", Message: "session expired"},
			want: `{"type":"error","requestId":"req_2","code":"unauthorized","message":"session expired"}`,
		},
		{
			name: "chat_request",
			val: httpapi.ChatRequest{
				Messages:  []httpapi.ChatMessage{{Role: "user", Content: "Hello"}},
				WithAudio: boolPtr(true),
			},
			want: `{"messages":[{"role":"user","content":"Hello"}],"withAudio":true}`,
		},
		{
			name: "chat_response",
			val: httpapi.ChatResponse{
				Reply:          "Hi there.",
				AudioWavBase64: "UklGRg==",
				RequestID:      "req_3",
				Model:          "gemini-3.8-flash-lite",
			},
			want: `{"reply":"Hi there.","audioWavBase64":"UklGRg==","requestId":"req_3","model":"gemini-3.8-flash-lite"}`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(tc.val)
			if err != nil {
				t.Fatalf("marshal failed: %v", err)
			}
			if string(raw) != tc.want {
				t.Fatalf("json =\n%s\nwant:\n%s", string(raw), tc.want)
			}
		})
	}
}

func TestChatRequestAudioRequested(t *testing.T) {
	tests := []struct {
		name string
		val  httpapi.ChatRequest
		want bool
	}{
		{name: "omitted_defaults_true", val: httpapi.ChatRequest{}, want: true},
		{name: "explicit_true", val: httpapi.ChatRequest{WithAudio: boolPtr(true)}, want: true},
		{name: "explicit_false", val: httpapi.ChatRequest{WithAudio: boolPtr(false)}, want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.val.AudioRequested(); got != tc.want {
				t.Fatalf("AudioRequested() = %v, want %v", got, tc.want)
			}
		})
	}

	var decoded httpapi.ChatRequest
	if err := json.Unmarshal([]byte(`{"messages":[{"role":"user","content":"hi"}]}`), &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !decoded.AudioRequested() {
		t.Fatal("omitted withAudio must default to audio requested")
	}
}

func boolPtr(v bool) *bool { return &v }

func TestValidateAuthFrameBrowserFrameHasNoSessionID(t *testing.T) {
	// Exact shape the PWA sends until Phase 5 issues a session token.
	frame := httpapi.ClientFrame{Type: "auth", DeviceID: "dev-abc", Mode: "dialogue"}
	if err := httpapi.ValidateAuthFrame(frame); err != nil {
		t.Fatalf("browser auth frame rejected: %v", err)
	}
}

func TestValidateAuthFrameStrictness(t *testing.T) {
	tests := []struct {
		name    string
		frame   httpapi.ClientFrame
		wantErr string
	}{
		{
			name:    "missing_device_id",
			frame:   httpapi.ClientFrame{Type: "auth", Mode: "dialogue"},
			wantErr: "deviceId is required",
		},
		{
			name:    "blank_device_id",
			frame:   httpapi.ClientFrame{Type: "auth", DeviceID: "   ", Mode: "dialogue"},
			wantErr: "deviceId is required",
		},
		{
			name:    "missing_mode",
			frame:   httpapi.ClientFrame{Type: "auth", DeviceID: "dev-abc"},
			wantErr: "mode must be dialogue or open",
		},
		{
			name:    "bad_mode",
			frame:   httpapi.ClientFrame{Type: "auth", DeviceID: "dev-abc", Mode: "broadcast"},
			wantErr: "mode must be dialogue or open",
		},
		{
			name:    "not_auth",
			frame:   httpapi.ClientFrame{Type: "text", DeviceID: "dev-abc", Mode: "dialogue"},
			wantErr: `first frame must have type "auth"`,
		},
		{
			name:    "device_id_too_long",
			frame:   httpapi.ClientFrame{Type: "auth", DeviceID: strings.Repeat("d", 257), Mode: "dialogue"},
			wantErr: "deviceId is too long",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := httpapi.ValidateAuthFrame(tc.frame)
			if err == nil || err.Error() != tc.wantErr {
				t.Fatalf("ValidateAuthFrame error = %v, want %q", err, tc.wantErr)
			}
		})
	}
}

func TestOriginAllowed(t *testing.T) {
	tests := []struct {
		name     string
		origin   string
		allowed  []string
		wantBool bool
	}{
		{name: "no_origin_header", origin: "", wantBool: true},
		{name: "same_host", origin: "http://flo.home:3000", wantBool: true},
		{name: "same_host_case_insensitive", origin: "http://FLO.HOME:3000", wantBool: true},
		{name: "different_host", origin: "http://evil.example", wantBool: false},
		{name: "different_port", origin: "http://flo.home:5173", wantBool: false},
		{name: "allowlisted", origin: "http://localhost:5173", allowed: []string{"http://localhost:5173"}, wantBool: true},
		{name: "allowlisted_trailing_slash", origin: "http://localhost:5173", allowed: []string{"http://localhost:5173/"}, wantBool: true},
		{name: "allowlisted_case_insensitive", origin: "http://LOCALHOST:5173", allowed: []string{"http://localhost:5173/"}, wantBool: true},
		{name: "not_allowlisted", origin: "https://evil.example", allowed: []string{"http://localhost:5173/"}, wantBool: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", "/live", nil)
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			if got := httpapi.OriginAllowed("flo.home:3000", req, tc.allowed...); got != tc.wantBool {
				t.Fatalf("OriginAllowed(%q) = %v, want %v", tc.origin, got, tc.wantBool)
			}
		})
	}
}

func dialTestWS(t *testing.T, srv *httptest.Server) *websocket.Conn {
	t.Helper()
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/live"
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dial ws %s: %v", wsURL, err)
	}
	return conn
}

func TestHandshakeHandlerRejectsInvalidOrMissingAuth(t *testing.T) {
	var proceeded atomic.Bool
	r := gin.New()
	r.GET("/live", httpapi.HandshakeHandler(
		150*time.Millisecond,
		func(_ context.Context, frame httpapi.ClientFrame) error {
			if frame.SessionID == "bad_sess" {
				return errors.New("unknown session")
			}
			return nil
		},
		func(_ context.Context, _ *websocket.Conn, _ httpapi.ClientFrame) {
			proceeded.Store(true)
		},
	))
	srv := httptest.NewServer(r)
	defer srv.Close()

	cases := []struct {
		name     string
		send     func(t *testing.T, conn *websocket.Conn)
		wantCode string
	}{
		{
			name:     "timeout_no_first_frame",
			send:     func(_ *testing.T, _ *websocket.Conn) {},
			wantCode: "auth_required",
		},
		{
			name: "non_auth_first_frame",
			send: func(t *testing.T, conn *websocket.Conn) {
				if err := conn.WriteJSON(httpapi.ClientFrame{Type: "audio", Data: "AAAA"}); err != nil {
					t.Fatalf("write frame: %v", err)
				}
			},
			wantCode: "invalid_auth_frame",
		},
		{
			name: "invalid_mode",
			send: func(t *testing.T, conn *websocket.Conn) {
				if err := conn.WriteJSON(httpapi.ClientFrame{
					Type:      "auth",
					SessionID: "s1",
					DeviceID:  "d1",
					Mode:      "broadcast",
				}); err != nil {
					t.Fatalf("write frame: %v", err)
				}
			},
			wantCode: "invalid_auth_frame",
		},
		{
			name: "validator_rejected",
			send: func(t *testing.T, conn *websocket.Conn) {
				if err := conn.WriteJSON(httpapi.ClientFrame{
					Type:      "auth",
					SessionID: "bad_sess",
					DeviceID:  "d1",
					Mode:      "dialogue",
				}); err != nil {
					t.Fatalf("write frame: %v", err)
				}
			},
			wantCode: "unauthorized",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			conn := dialTestWS(t, srv)
			defer func() { _ = conn.Close() }()

			tc.send(t, conn)

			_ = conn.SetReadDeadline(time.Now().Add(time.Second))
			var frame httpapi.ServerFrame
			if err := conn.ReadJSON(&frame); err != nil {
				t.Fatalf("expected typed error frame, got read err: %v", err)
			}
			if frame.Type != "error" || frame.Code != tc.wantCode || frame.RequestID == "" || frame.Message == "" {
				t.Fatalf("unexpected error frame: %+v", frame)
			}

			// Socket must close immediately after error frame.
			if _, _, err := conn.ReadMessage(); err == nil {
				t.Fatalf("expected socket to close after error frame")
			}
		})
	}

	if proceeded.Load() {
		t.Fatal("onAuthenticated must never be invoked when auth fails")
	}
}

func TestHandshakeHandlerFailsClosedWhenValidatorNil(t *testing.T) {
	var proceeded atomic.Bool
	r := gin.New()
	r.GET("/live", httpapi.HandshakeHandler(
		time.Second,
		nil,
		func(_ context.Context, _ *websocket.Conn, _ httpapi.ClientFrame) {
			proceeded.Store(true)
		},
	))
	srv := httptest.NewServer(r)
	defer srv.Close()

	conn := dialTestWS(t, srv)
	defer func() { _ = conn.Close() }()

	_ = conn.WriteJSON(httpapi.ClientFrame{
		Type:      "auth",
		SessionID: "sess_123",
		DeviceID:  "surface-4",
		Mode:      "dialogue",
	})

	_ = conn.SetReadDeadline(time.Now().Add(time.Second))
	var frame httpapi.ServerFrame
	if err := conn.ReadJSON(&frame); err != nil {
		t.Fatalf("expected typed error frame, got read err: %v", err)
	}
	if frame.Type != "error" || frame.Code != "auth_unavailable" || frame.RequestID == "" || frame.Message == "" {
		t.Fatalf("unexpected error frame: %+v", frame)
	}
	if _, _, err := conn.ReadMessage(); err == nil {
		t.Fatal("expected socket to close after auth_unavailable error frame")
	}
	if proceeded.Load() {
		t.Fatal("onAuthenticated must never be invoked when validator is nil")
	}
}

func TestHandshakeHandlerRejectsOversizedUnauthenticatedFrame(t *testing.T) {
	var proceeded atomic.Bool
	r := gin.New()
	r.GET("/live", httpapi.HandshakeHandler(
		time.Second,
		func(_ context.Context, _ httpapi.ClientFrame) error { return nil },
		func(_ context.Context, _ *websocket.Conn, _ httpapi.ClientFrame) {
			proceeded.Store(true)
		},
	))
	srv := httptest.NewServer(r)
	defer srv.Close()

	conn := dialTestWS(t, srv)
	defer func() { _ = conn.Close() }()

	oversized := httpapi.ClientFrame{
		Type:      "auth",
		SessionID: "sess_123",
		DeviceID:  "surface-4",
		Mode:      "dialogue",
		Data:      strings.Repeat("A", 16*1024),
	}
	if err := conn.WriteJSON(oversized); err != nil {
		t.Fatalf("write oversized frame: %v", err)
	}

	_ = conn.SetReadDeadline(time.Now().Add(time.Second))
	var frame httpapi.ServerFrame
	err := conn.ReadJSON(&frame)
	if err == nil {
		if frame.Type == "connected" {
			t.Fatalf("oversized unauthenticated frame must not be accepted: %+v", frame)
		}
		if _, _, closeErr := conn.ReadMessage(); closeErr == nil {
			t.Fatal("expected socket to close after oversized frame rejection")
		}
	} else if !websocket.IsCloseError(err, websocket.CloseMessageTooBig, websocket.ClosePolicyViolation) {
		t.Fatalf("expected close error for oversized frame, got: %v", err)
	}

	if proceeded.Load() {
		t.Fatal("onAuthenticated must never be invoked for oversized unauthenticated frame")
	}
}

func TestHandshakeHandlerAcceptsValidAuth(t *testing.T) {
	gotAuth := make(chan httpapi.ClientFrame, 1)
	r := gin.New()
	r.GET("/live", httpapi.HandshakeHandler(
		time.Second,
		func(_ context.Context, _ httpapi.ClientFrame) error { return nil },
		func(_ context.Context, conn *websocket.Conn, authFrame httpapi.ClientFrame) {
			gotAuth <- authFrame
			_ = conn.WriteJSON(httpapi.ServerFrame{Type: "turn_complete", RequestID: "req_ok"})
		},
	))
	srv := httptest.NewServer(r)
	defer srv.Close()

	conn := dialTestWS(t, srv)
	defer func() { _ = conn.Close() }()

	sent := httpapi.ClientFrame{
		Type:      "auth",
		SessionID: "sess_123",
		DeviceID:  "surface-4",
		Mode:      "open",
	}
	if err := conn.WriteJSON(sent); err != nil {
		t.Fatalf("write auth frame: %v", err)
	}

	_ = conn.SetReadDeadline(time.Now().Add(time.Second))
	var connected httpapi.ServerFrame
	if err := conn.ReadJSON(&connected); err != nil {
		t.Fatalf("read connected frame: %v", err)
	}
	if connected.Type != "connected" || connected.SessionID != "sess_123" || connected.Mode != "open" {
		t.Fatalf("unexpected connected frame: %+v", connected)
	}

	var done httpapi.ServerFrame
	if err := conn.ReadJSON(&done); err != nil {
		t.Fatalf("read turn_complete frame: %v", err)
	}
	if done.Type != "turn_complete" || done.RequestID != "req_ok" {
		t.Fatalf("unexpected turn_complete frame: %+v", done)
	}

	select {
	case frame := <-gotAuth:
		if frame != sent {
			t.Fatalf("handler received %+v, want %+v", frame, sent)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for onAuthenticated")
	}
}
