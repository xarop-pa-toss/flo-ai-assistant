package httpapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/config"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/gemini"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/testutil"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools"
	"google.golang.org/genai"
)

func mockLiveServer(t *testing.T, cfg config.Config, dialer gemini.LiveDialer, validate LiveAuthValidator, timeout time.Duration) *httptest.Server {
	t.Helper()
	gin.SetMode(gin.TestMode)
	if validate == nil {
		validate = func(context.Context, *http.Request, ClientFrame) (auth.AuthSession, error) {
			return auth.AuthSession{UserID: "guest", Role: auth.RoleGuest, Mode: auth.ModeDialogue}, nil
		}
	}
	r := gin.New()
	r.GET("/live", UpgradeLiveHandlerWithTimeout(cfg, dialer, validate, timeout))
	server := httptest.NewServer(r)
	t.Cleanup(server.Close)
	return server
}

func dialMockLive(t *testing.T, server *httptest.Server) *websocket.Conn {
	t.Helper()
	conn, _, err := websocket.DefaultDialer.Dial(liveWSURL(server), nil)
	if err != nil {
		t.Fatalf("dial /live: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func liveWSURL(server *httptest.Server) string {
	return "ws" + strings.TrimPrefix(server.URL, "http") + "/live"
}

func liveAuthFrame(mode string) ClientFrame {
	return ClientFrame{Type: "auth", SessionID: "sess-1", DeviceID: "device-1", Mode: mode}
}

func writeLiveFrame(t *testing.T, conn *websocket.Conn, frame ClientFrame) {
	t.Helper()
	if err := conn.WriteJSON(frame); err != nil {
		t.Fatalf("write frame %q: %v", frame.Type, err)
	}
}

func readLiveFrame(t *testing.T, conn *websocket.Conn) ServerFrame {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	var frame ServerFrame
	if err := conn.ReadJSON(&frame); err != nil {
		t.Fatalf("read server frame: %v", err)
	}
	return frame
}

func expectLiveError(t *testing.T, conn *websocket.Conn, code string) ServerFrame {
	t.Helper()
	frame := readLiveFrame(t, conn)
	if frame.Type != "error" || frame.Code != code {
		t.Fatalf("frame = %+v, want error code %q", frame, code)
	}
	return frame
}

func waitForSession(t *testing.T, dialer *testutil.ScriptedLiveDialer) *testutil.ScriptedLiveSession {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		sessions := dialer.Sessions()
		if len(sessions) > 0 {
			return sessions[0]
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("scripted session was not dialed")
	return nil
}

func waitForSend(t *testing.T, session *testutil.ScriptedLiveSession, kind string) testutil.LiveSend {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		for _, send := range session.Sends() {
			if send.Kind == kind {
				return send
			}
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("no %q send recorded; sends=%+v", kind, session.Sends())
	return testutil.LiveSend{}
}

func ownerAuth(context.Context, *http.Request, ClientFrame) (auth.AuthSession, error) {
	return auth.AuthSession{UserID: "local", Role: auth.RoleOwner, Mode: auth.ModeDialogue}, nil
}

func TestLiveAuthTimeout(t *testing.T) {
	server := mockLiveServer(t, testutil.TestConfig(t.TempDir()), &testutil.ScriptedLiveDialer{}, nil, 100*time.Millisecond)
	conn := dialMockLive(t, server)

	frame := expectLiveError(t, conn, "auth_timeout")
	if frame.RequestID == "" {
		t.Fatal("auth_timeout frame missing requestId")
	}
}

func TestLiveBadJSONIsAuthFailure(t *testing.T) {
	server := mockLiveServer(t, testutil.TestConfig(t.TempDir()), &testutil.ScriptedLiveDialer{}, nil, time.Second)
	conn := dialMockLive(t, server)

	if err := conn.WriteMessage(websocket.TextMessage, []byte("{")); err != nil {
		t.Fatalf("write malformed frame: %v", err)
	}
	expectLiveError(t, conn, "auth_failed")
}

func TestLiveValidatorErrorIsAuthFailure(t *testing.T) {
	validate := func(context.Context, *http.Request, ClientFrame) (auth.AuthSession, error) {
		return auth.AuthSession{}, errors.New("database password leaked")
	}
	server := mockLiveServer(t, testutil.TestConfig(t.TempDir()), &testutil.ScriptedLiveDialer{}, validate, time.Second)
	conn := dialMockLive(t, server)

	writeLiveFrame(t, conn, liveAuthFrame(auth.ModeDialogue))
	frame := expectLiveError(t, conn, "auth_failed")
	if strings.Contains(frame.Message, "database password") {
		t.Fatalf("validator error leaked: %q", frame.Message)
	}
}

func TestLiveConnectedModeComesFromSessionNotFrame(t *testing.T) {
	dialer := &testutil.ScriptedLiveDialer{}
	server := mockLiveServer(t, testutil.TestConfig(t.TempDir()), dialer, ownerAuth, time.Second)
	conn := dialMockLive(t, server)

	// The authenticated session is dialogue; the frame tries to claim open.
	writeLiveFrame(t, conn, liveAuthFrame(auth.ModeOpen))
	frame := readLiveFrame(t, conn)
	if frame.Type != "connected" {
		t.Fatalf("frame type = %q, want connected", frame.Type)
	}
	if frame.Mode != auth.ModeDialogue {
		t.Fatalf("mode = %q, want session mode %q", frame.Mode, auth.ModeDialogue)
	}
	if frame.SessionID == "" || frame.SessionID == "sess-1" {
		t.Fatalf("sessionId = %q, want a fresh server-generated bridge id", frame.SessionID)
	}
}

func TestLiveClientSessionIDNeverBecomesIdentity(t *testing.T) {
	const evil = "evil\nlog"
	var captured auth.AuthSession
	validate := func(_ context.Context, _ *http.Request, _ ClientFrame) (auth.AuthSession, error) {
		captured = auth.AuthSession{
			UserID: "u_owner", Role: auth.RoleOwner, DeviceID: "device-1", Mode: auth.ModeDialogue,
		}
		return captured, nil
	}
	dialer := &testutil.ScriptedLiveDialer{}
	server := mockLiveServer(t, testutil.TestConfig(t.TempDir()), dialer, validate, time.Second)
	conn := dialMockLive(t, server)

	writeLiveFrame(t, conn, ClientFrame{Type: "auth", SessionID: evil, DeviceID: "device-1", Mode: auth.ModeOpen})
	frame := readLiveFrame(t, conn)
	if frame.Type != "connected" {
		t.Fatalf("frame = %+v, want connected", frame)
	}
	if frame.Mode != auth.ModeDialogue {
		t.Fatalf("mode = %q, want session mode", frame.Mode)
	}
	if strings.Contains(frame.SessionID, "evil") || strings.Contains(frame.SessionID, "\n") {
		t.Fatalf("connected sessionId adopted the client string: %q", frame.SessionID)
	}
	if got := liveActorID(captured); got != "u_owner" || strings.Contains(got, "evil") {
		t.Fatalf("actor id = %q, want authenticated u_owner", got)
	}
}

func TestLiveSessionIDEntropyFailureFailsClosed(t *testing.T) {
	original := randomRead
	randomRead = func([]byte) (int, error) { return 0, errors.New("entropy unavailable") }
	t.Cleanup(func() { randomRead = original })

	dialer := &testutil.ScriptedLiveDialer{}
	server := mockLiveServer(t, testutil.TestConfig(t.TempDir()), dialer, ownerAuth, time.Second)
	conn := dialMockLive(t, server)

	writeLiveFrame(t, conn, liveAuthFrame(auth.ModeDialogue))
	frame := expectLiveError(t, conn, "auth_failed")
	if strings.Contains(frame.Message, "sess_fallback") {
		t.Fatalf("entropy failure leaked a constant id: %+v", frame)
	}
	if got := dialer.DialCount(); got != 0 {
		t.Fatalf("DialCount = %d, want 0 after entropy failure", got)
	}
}

func TestNewSessionIDReturnsErrorWithoutEntropy(t *testing.T) {
	original := randomRead
	randomRead = func([]byte) (int, error) { return 0, errors.New("entropy unavailable") }
	t.Cleanup(func() { randomRead = original })

	if id, err := newSessionID(); err == nil || id != "" {
		t.Fatalf("newSessionID() = (%q, %v), want empty id and error", id, err)
	}
	if id, err := newLiveSessionID(); err == nil || id != "" {
		t.Fatalf("newLiveSessionID() = (%q, %v), want empty id and error", id, err)
	}
}

func TestLiveForwardsAudioToBridge(t *testing.T) {
	dialer := &testutil.ScriptedLiveDialer{}
	server := mockLiveServer(t, testutil.TestConfig(t.TempDir()), dialer, ownerAuth, time.Second)
	conn := dialMockLive(t, server)

	writeLiveFrame(t, conn, liveAuthFrame(auth.ModeDialogue))
	readLiveFrame(t, conn)
	session := waitForSession(t, dialer)

	audio := []byte{0x01, 0x02, 0x03, 0x04}
	writeLiveFrame(t, conn, ClientFrame{Type: "audio", Data: base64.StdEncoding.EncodeToString(audio)})
	send := waitForSend(t, session, "audio")
	if !bytes.Equal(send.Data, audio) {
		t.Fatalf("forwarded audio = %x, want %x", send.Data, audio)
	}
}

func TestLiveForwardsTextToBridge(t *testing.T) {
	dialer := &testutil.ScriptedLiveDialer{}
	server := mockLiveServer(t, testutil.TestConfig(t.TempDir()), dialer, ownerAuth, time.Second)
	conn := dialMockLive(t, server)

	writeLiveFrame(t, conn, liveAuthFrame(auth.ModeDialogue))
	readLiveFrame(t, conn)
	session := waitForSession(t, dialer)

	writeLiveFrame(t, conn, ClientFrame{Type: "text", Text: "what is on my calendar"})
	send := waitForSend(t, session, "text")
	if send.Text != "what is on my calendar" {
		t.Fatalf("forwarded text = %q", send.Text)
	}
}

func TestLiveUnknownFrameIsBadFrameAndSessionSurvives(t *testing.T) {
	dialer := &testutil.ScriptedLiveDialer{}
	server := mockLiveServer(t, testutil.TestConfig(t.TempDir()), dialer, ownerAuth, time.Second)
	conn := dialMockLive(t, server)

	writeLiveFrame(t, conn, liveAuthFrame(auth.ModeDialogue))
	readLiveFrame(t, conn)
	session := waitForSession(t, dialer)

	writeLiveFrame(t, conn, ClientFrame{Type: "nope"})
	expectLiveError(t, conn, "bad_frame")

	writeLiveFrame(t, conn, ClientFrame{Type: "text", Text: "still here"})
	send := waitForSend(t, session, "text")
	if send.Text != "still here" {
		t.Fatalf("session did not survive bad_frame: %q", send.Text)
	}
}

func TestLiveEndFrameClosesTurn(t *testing.T) {
	dialer := &testutil.ScriptedLiveDialer{}
	server := mockLiveServer(t, testutil.TestConfig(t.TempDir()), dialer, ownerAuth, time.Second)
	conn := dialMockLive(t, server)

	writeLiveFrame(t, conn, liveAuthFrame(auth.ModeDialogue))
	readLiveFrame(t, conn)
	session := waitForSession(t, dialer)

	writeLiveFrame(t, conn, ClientFrame{Type: "end"})
	waitForSend(t, session, "end")
}

func TestLiveBridgeAudioBecomesBase64Frame(t *testing.T) {
	dialer := &testutil.ScriptedLiveDialer{}
	server := mockLiveServer(t, testutil.TestConfig(t.TempDir()), dialer, ownerAuth, time.Second)
	conn := dialMockLive(t, server)

	writeLiveFrame(t, conn, liveAuthFrame(auth.ModeDialogue))
	readLiveFrame(t, conn)
	session := waitForSession(t, dialer)

	pcm := []byte{0xaa, 0xbb, 0xcc}
	session.Push(gemini.LiveEvent{Kind: gemini.LiveEventAudio, Data: pcm})
	frame := readLiveFrame(t, conn)
	if frame.Type != "audio" {
		t.Fatalf("frame type = %q, want audio", frame.Type)
	}
	got, err := base64.StdEncoding.DecodeString(frame.Data)
	if err != nil {
		t.Fatalf("decode audio frame: %v", err)
	}
	if !bytes.Equal(got, pcm) {
		t.Fatalf("audio = %x, want %x", got, pcm)
	}
}

func TestLiveTranscriptionsReachClient(t *testing.T) {
	dialer := &testutil.ScriptedLiveDialer{}
	server := mockLiveServer(t, testutil.TestConfig(t.TempDir()), dialer, ownerAuth, time.Second)
	conn := dialMockLive(t, server)

	writeLiveFrame(t, conn, liveAuthFrame(auth.ModeDialogue))
	readLiveFrame(t, conn)
	session := waitForSession(t, dialer)

	session.Push(gemini.LiveEvent{Kind: gemini.LiveEventInputTranscript, Text: "hello"})
	session.Push(gemini.LiveEvent{Kind: gemini.LiveEventOutputTranscript, Text: "hi there"})

	in := readLiveFrame(t, conn)
	if in.Type != "input_transcript" || in.Text != "hello" {
		t.Fatalf("input frame = %+v", in)
	}
	out := readLiveFrame(t, conn)
	if out.Type != "output_transcript" || out.Text != "hi there" {
		t.Fatalf("output frame = %+v", out)
	}
}

func TestLiveBridgeErrorUsesTypedMessage(t *testing.T) {
	dialer := &testutil.ScriptedLiveDialer{}
	server := mockLiveServer(t, testutil.TestConfig(t.TempDir()), dialer, ownerAuth, time.Second)
	conn := dialMockLive(t, server)

	writeLiveFrame(t, conn, liveAuthFrame(auth.ModeDialogue))
	readLiveFrame(t, conn)
	session := waitForSession(t, dialer)

	session.Fail(errors.New("gemini socket exploded: secret detail"))
	frame := expectLiveError(t, conn, gemini.CodeUpstreamError)
	if frame.Message != gemini.MessageUpstreamError {
		t.Fatalf("message = %q, want %q", frame.Message, gemini.MessageUpstreamError)
	}
	if frame.RequestID == "" {
		t.Fatal("error frame missing requestId")
	}
	if strings.Contains(frame.Message, "secret detail") {
		t.Fatalf("bridge detail leaked: %q", frame.Message)
	}
}

func TestLiveDialErrorUsesClassifiedCode(t *testing.T) {
	dialer := &testutil.ScriptedLiveDialer{DialErr: genai.APIError{Code: 404, Message: "model not found"}}
	server := mockLiveServer(t, testutil.TestConfig(t.TempDir()), dialer, ownerAuth, time.Second)
	conn := dialMockLive(t, server)

	writeLiveFrame(t, conn, liveAuthFrame(auth.ModeDialogue))
	if frame := readLiveFrame(t, conn); frame.Type != "connected" {
		t.Fatalf("first frame = %+v, want connected", frame)
	}
	frame := expectLiveError(t, conn, gemini.CodeModelRetired)
	if frame.Message != gemini.MessageModelRetired {
		t.Fatalf("message = %q, want %q", frame.Message, gemini.MessageModelRetired)
	}
}

func TestLiveNoDialerIsTypedError(t *testing.T) {
	server := mockLiveServer(t, testutil.TestConfig(t.TempDir()), nil, ownerAuth, time.Second)
	conn := dialMockLive(t, server)

	writeLiveFrame(t, conn, liveAuthFrame(auth.ModeDialogue))
	frame := readLiveFrame(t, conn)
	if frame.Type != "connected" {
		t.Fatalf("first frame = %+v, want connected", frame)
	}
	expectLiveError(t, conn, "live_not_configured")
}

func TestLiveOversizedPostAuthFrameCloses(t *testing.T) {
	dialer := &testutil.ScriptedLiveDialer{}
	server := mockLiveServer(t, testutil.TestConfig(t.TempDir()), dialer, ownerAuth, time.Second)
	conn := dialMockLive(t, server)

	writeLiveFrame(t, conn, liveAuthFrame(auth.ModeDialogue))
	readLiveFrame(t, conn)
	waitForSession(t, dialer)

	// A syntactically valid JSON frame whose payload alone exceeds the
	// authenticated read limit (1 MiB).
	oversized, err := json.Marshal(ClientFrame{
		Type: "text",
		Text: strings.Repeat("a", authenticatedReadLimit+1024),
	})
	if err != nil {
		t.Fatalf("marshal oversized frame: %v", err)
	}
	if len(oversized) <= authenticatedReadLimit {
		t.Fatalf("test frame is only %d bytes, want > %d", len(oversized), authenticatedReadLimit)
	}
	// The server may reset the connection mid-write, so a write error is not a
	// test failure; the close code is what matters.
	_ = conn.WriteMessage(websocket.TextMessage, oversized)

	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	for {
		if _, _, err := conn.ReadMessage(); err != nil {
			if websocket.IsCloseError(err, websocket.CloseMessageTooBig) {
				return
			}
			t.Fatalf("close error = %v, want close code %d", err, websocket.CloseMessageTooBig)
		}
	}
}

func TestLiveGuestSelectsGuestLiveModel(t *testing.T) {
	dialer := &testutil.ScriptedLiveDialer{}
	cfg := testutil.TestConfig(t.TempDir())
	cfg.GuestLiveModel = "guest-live-model"
	validate := func(context.Context, *http.Request, ClientFrame) (auth.AuthSession, error) {
		return auth.AuthSession{UserID: "guest", Role: auth.RoleGuest, Mode: auth.ModeOpen}, nil
	}
	server := mockLiveServer(t, cfg, dialer, validate, time.Second)
	conn := dialMockLive(t, server)

	writeLiveFrame(t, conn, liveAuthFrame(auth.ModeOpen))
	readLiveFrame(t, conn)
	waitForSession(t, dialer)

	configs := dialer.DialedConfigs()
	if len(configs) == 0 || configs[0].Model != "guest-live-model" {
		t.Fatalf("dialed configs = %+v, want guest-live-model", configs)
	}
}

// B1 regression: the browser sends exactly these fields until Phase 5 returns a
// server-issued session token.
func TestLiveBrowserAuthFrameWithoutSessionIDConnects(t *testing.T) {
	dialer := &testutil.ScriptedLiveDialer{}
	cfg := testutil.TestConfig(t.TempDir())
	cfg.GuestLiveModel = "guest-live-model"
	server := mockLiveServer(t, cfg, dialer, nil, time.Second)
	conn := dialMockLive(t, server)

	browserFrame := `{"type":"auth","deviceId":"dev-abc","mode":"dialogue"}`
	if err := conn.WriteMessage(websocket.TextMessage, []byte(browserFrame)); err != nil {
		t.Fatalf("write browser auth frame: %v", err)
	}

	frame := readLiveFrame(t, conn)
	if frame.Type != "connected" {
		t.Fatalf("frame = %+v, want connected", frame)
	}
	if frame.Mode != auth.ModeDialogue {
		t.Fatalf("mode = %q, want %q", frame.Mode, auth.ModeDialogue)
	}
	if frame.SessionID == "" {
		t.Fatal("connected frame missing generated sessionId")
	}

	waitForSession(t, dialer)
	// The placeholder binds the device as a guest, so the guest model is dialed.
	configs := dialer.DialedConfigs()
	if len(configs) != 1 || configs[0].Model != "guest-live-model" {
		t.Fatalf("dialed configs = %+v, want guest-live-model", configs)
	}
}

func TestLiveBadAuthFrameNeverDials(t *testing.T) {
	dialer := &testutil.ScriptedLiveDialer{}
	server := mockLiveServer(t, testutil.TestConfig(t.TempDir()), dialer, nil, time.Second)
	conn := dialMockLive(t, server)

	// Exactly the browser frame shape minus deviceId.
	writeLiveFrame(t, conn, ClientFrame{Type: "auth", Mode: auth.ModeDialogue})
	frame := expectLiveError(t, conn, "unauthorized")
	if frame.Message != "deviceId is required" {
		t.Fatalf("message = %q, want %q", frame.Message, "deviceId is required")
	}
	if got := dialer.DialCount(); got != 0 {
		t.Fatalf("DialCount = %d, want 0 before auth succeeds", got)
	}
}

func TestLiveOriginPolicy(t *testing.T) {
	cfg := testutil.TestConfig(t.TempDir())
	cfg.AllowedOrigins = []string{"http://localhost:5173/"}
	server := mockLiveServer(t, cfg, &testutil.ScriptedLiveDialer{}, ownerAuth, time.Second)
	url := liveWSURL(server)
	sameHost := server.URL // http://127.0.0.1:<port>, matching r.Host

	tests := []struct {
		name   string
		origin string
		wantOK bool
	}{
		{name: "no_origin_header", origin: "", wantOK: true},
		{name: "same_host", origin: sameHost, wantOK: true},
		{name: "allowed_origin_trailing_slash", origin: "http://localhost:5173", wantOK: true},
		{name: "foreign_origin", origin: "http://evil.example", wantOK: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			header := http.Header{}
			if tc.origin != "" {
				header.Set("Origin", tc.origin)
			}
			conn, resp, err := websocket.DefaultDialer.Dial(url, header)
			if tc.wantOK {
				if err != nil {
					t.Fatalf("dial with Origin %q: %v", tc.origin, err)
				}
				_ = conn.Close()
				return
			}
			if err == nil {
				_ = conn.Close()
				t.Fatalf("dial with Origin %q succeeded, want rejection", tc.origin)
			}
			if resp != nil {
				defer func() { _ = resp.Body.Close() }()
				if resp.StatusCode != http.StatusForbidden {
					t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusForbidden)
				}
				return
			}
			t.Fatalf("dial error %v has no HTTP response (upgrade happened?)", err)
		})
	}
}

func TestLiveMalformedJSONKeepsSession(t *testing.T) {
	dialer := &testutil.ScriptedLiveDialer{}
	server := mockLiveServer(t, testutil.TestConfig(t.TempDir()), dialer, ownerAuth, time.Second)
	conn := dialMockLive(t, server)

	writeLiveFrame(t, conn, liveAuthFrame(auth.ModeDialogue))
	readLiveFrame(t, conn)
	session := waitForSession(t, dialer)

	if err := conn.WriteMessage(websocket.TextMessage, []byte("not-json")); err != nil {
		t.Fatalf("write malformed frame: %v", err)
	}
	expectLiveError(t, conn, "bad_frame")

	writeLiveFrame(t, conn, ClientFrame{Type: "text", Text: "still here"})
	send := waitForSend(t, session, "text")
	if send.Text != "still here" {
		t.Fatalf("session did not survive malformed JSON: %q", send.Text)
	}
}

func TestLiveCleanBridgeCloseSendsNoErrorFrame(t *testing.T) {
	cases := []struct {
		name string
		fail error
	}{
		{name: "err_live_closed", fail: gemini.ErrLiveClosed},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dialer := &testutil.ScriptedLiveDialer{}
			server := mockLiveServer(t, testutil.TestConfig(t.TempDir()), dialer, ownerAuth, time.Second)
			conn := dialMockLive(t, server)

			writeLiveFrame(t, conn, liveAuthFrame(auth.ModeDialogue))
			readLiveFrame(t, conn)
			session := waitForSession(t, dialer)

			session.Fail(tc.fail)

			_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
			for {
				var frame ServerFrame
				if err := conn.ReadJSON(&frame); err != nil {
					// The socket must close; a read timeout would mean it stayed
					// open, which is a regression.
					var closeErr *websocket.CloseError
					if errors.As(err, &closeErr) {
						return
					}
					t.Fatalf("socket did not close after clean bridge close: %v", err)
				}
				if frame.Type == "error" {
					t.Fatalf("clean close produced an error frame: %+v", frame)
				}
			}
		})
	}
}

func TestLiveGoAwayIsCleanClose(t *testing.T) {
	dialer := &testutil.ScriptedLiveDialer{}
	server := mockLiveServer(t, testutil.TestConfig(t.TempDir()), dialer, ownerAuth, time.Second)
	conn := dialMockLive(t, server)

	writeLiveFrame(t, conn, liveAuthFrame(auth.ModeDialogue))
	readLiveFrame(t, conn)
	session := waitForSession(t, dialer)

	session.Push(gemini.LiveEvent{Kind: gemini.LiveEventGoAway})

	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	for {
		var frame ServerFrame
		if err := conn.ReadJSON(&frame); err != nil {
			var closeErr *websocket.CloseError
			if errors.As(err, &closeErr) {
				return
			}
			t.Fatalf("socket did not close after GoAway: %v", err)
		}
		if frame.Type == "error" {
			t.Fatalf("GoAway produced an error frame: %+v", frame)
		}
	}
}

func TestLiveSlowReaderKeepsControlFrames(t *testing.T) {
	dialer := &testutil.ScriptedLiveDialer{}
	server := mockLiveServer(t, testutil.TestConfig(t.TempDir()), dialer, ownerAuth, time.Second)
	conn := dialMockLive(t, server)

	writeLiveFrame(t, conn, liveAuthFrame(auth.ModeDialogue))
	readLiveFrame(t, conn)
	session := waitForSession(t, dialer)

	payload := bytes.Repeat([]byte{0x7f}, 32*1024)
	for i := 0; i < 200; i++ {
		session.Push(gemini.LiveEvent{Kind: gemini.LiveEventAudio, Data: payload})
	}
	session.Push(gemini.LiveEvent{Kind: gemini.LiveEventTurnComplete, InteractionID: "turn-1"})

	// One goroutine streams client audio while the main goroutine reads slowly,
	// forcing writer-channel backpressure on the server side.
	clientWriterDone := make(chan struct{})
	go func() {
		defer close(clientWriterDone)
		frame := ClientFrame{Type: "audio", Data: base64.StdEncoding.EncodeToString(payload)}
		for i := 0; i < 20; i++ {
			if err := conn.WriteJSON(frame); err != nil {
				return
			}
			time.Sleep(time.Millisecond)
		}
	}()

	deadline := time.Now().Add(10 * time.Second)
	sawTurnComplete := false
	for time.Now().Before(deadline) && !sawTurnComplete {
		_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		var frame ServerFrame
		if err := conn.ReadJSON(&frame); err != nil {
			t.Fatalf("read before turn_complete: %v", err)
		}
		switch frame.Type {
		case "turn_complete":
			if frame.RequestID != "turn-1" {
				t.Fatalf("turn_complete requestId = %q, want turn-1", frame.RequestID)
			}
			sawTurnComplete = true
		case "error":
			t.Fatalf("unexpected error frame: %+v", frame)
		}
		time.Sleep(5 * time.Millisecond) // deliberately slow reader
	}
	if !sawTurnComplete {
		t.Fatal("turn_complete was dropped under writer backpressure")
	}

	select {
	case <-clientWriterDone:
	case <-time.After(3 * time.Second):
		t.Fatal("client writer did not finish")
	}
}

func TestTrySendDropsAudioButBlocksOnControlFrames(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	bridge := &liveBridge{ctx: ctx, writes: make(chan liveWrite, 1)}

	fill := func() { bridge.writes <- liveWrite{frame: ServerFrame{Type: "audio"}} }
	fill()

	bridge.trySend(ServerFrame{Type: "audio"})
	if got := len(bridge.writes); got != 1 {
		t.Fatalf("buffer length = %d, want 1 (audio must be dropped)", got)
	}

	for _, kind := range []string{"turn_complete", "interrupted", "error", "confirmation"} {
		kind := kind
		done := make(chan struct{})
		go func() {
			bridge.trySend(ServerFrame{Type: kind})
			close(done)
		}()

		select {
		case <-done:
			t.Fatalf("%s send did not block on a full buffer", kind)
		case <-time.After(50 * time.Millisecond):
		}

		<-bridge.writes // free one slot
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatalf("%s send did not complete after space freed", kind)
		}
		<-bridge.writes // drain the delivered control frame
		fill()
	}

	// Cancellation must unblock a control send waiting for space.
	done := make(chan struct{})
	go func() {
		bridge.trySend(ServerFrame{Type: "turn_complete"})
		close(done)
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("cancelled context did not unblock the control send")
	}
}

type liveEchoInput struct {
	Text string `json:"text"`
}

type liveEchoTool struct{}

func (liveEchoTool) Name() string { return "test.live_echo" }

func (liveEchoTool) Run(_ context.Context, in liveEchoInput, _ auth.AuthSession) (tools.ToolResult, error) {
	return tools.ToolResult{
		Tool:   "test.live_echo",
		Spoken: "Echo: " + in.Text,
		Detail: json.RawMessage(`{"text":` + strconv.Quote(in.Text) + `}`),
	}, nil
}

func mockLiveServerWithRegistry(t *testing.T, cfg config.Config, dialer gemini.LiveDialer, validate LiveAuthValidator, registry *tools.Registry) *httptest.Server {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/live", UpgradeLiveHandlerWithTimeout(cfg, dialer, validate, time.Second, registry))
	server := httptest.NewServer(r)
	t.Cleanup(server.Close)
	return server
}

// TestLiveToolCallIsExecutedAndAnswered is the whole voice tool contract in one
// test: a live-safe tool is advertised at dial, the model's call is executed by
// the shared registry, and the model gets an answer for that exact call id.
func TestLiveToolCallIsExecutedAndAnswered(t *testing.T) {
	registry := tools.NewRegistry()
	tools.Register(registry, liveEchoTool{}, tools.Spec{
		Name:         "test.live_echo",
		GuestAllowed: true,
		Schema:       map[string]any{"type": "object", "properties": map[string]any{"text": map[string]any{"type": "string"}}},
	})
	tools.Register(registry, liveEchoTool{}, tools.Spec{
		Name:        "test.delete_everything",
		Destructive: true,
		Schema:      map[string]any{"type": "object", "properties": map[string]any{}},
	})

	dialer := &testutil.ScriptedLiveDialer{}
	server := mockLiveServerWithRegistry(t, testutil.TestConfig(t.TempDir()), dialer, ownerAuth, registry)
	conn := dialMockLive(t, server)

	writeLiveFrame(t, conn, liveAuthFrame(auth.ModeDialogue))
	readLiveFrame(t, conn)
	session := waitForSession(t, dialer)

	configs := dialer.DialedConfigs()
	if len(configs) != 1 {
		t.Fatalf("dial configs = %d", len(configs))
	}
	var advertised []string
	for _, decl := range configs[0].Tools {
		advertised = append(advertised, decl.Name)
	}
	if len(advertised) != 1 || advertised[0] != "test.live_echo" {
		t.Fatalf("advertised tools = %v, want only test.live_echo", advertised)
	}

	session.Push(gemini.LiveEvent{
		Kind:      gemini.LiveEventToolCall,
		ToolCalls: []gemini.LiveFunctionCall{{ID: "call-1", Name: "test.live_echo", Args: `{"text":"olá"}`}},
	})

	frame := readLiveFrame(t, conn)
	if frame.Type != "tool_result" || frame.Tool != "test.live_echo" || frame.RequestID == "" {
		t.Fatalf("frame = %+v, want a tool_result for test.live_echo", frame)
	}
	if !strings.Contains(string(frame.Detail), `"text":"olá"`) {
		t.Fatalf("detail = %s, want the live tool detail for the browser", frame.Detail)
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if got := session.ToolResponses(); len(got) > 0 {
			if len(got[0]) != 1 {
				t.Fatalf("responses = %+v, want one", got[0])
			}
			resp := got[0][0]
			if resp.ID != "call-1" || resp.Name != "test.live_echo" {
				t.Fatalf("response identity = %+v, want the call's id and name", resp)
			}
			if ok, _ := resp.Response["ok"].(bool); !ok {
				t.Fatalf("response = %+v, want ok true", resp.Response)
			}
			if spoken, _ := resp.Response["spoken"].(string); !strings.Contains(spoken, "olá") {
				t.Fatalf("spoken = %q, want the tool's spoken summary", spoken)
			}
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("no tool response was sent to the model")
}

// TestLiveToolCallsStayOffWhenDisabled proves the kill switch: with
// FLO_LIVE_TOOLS=false no declarations reach the handshake at all.
func TestLiveToolCallsStayOffWhenDisabled(t *testing.T) {
	registry := tools.NewRegistry()
	tools.Register(registry, liveEchoTool{}, tools.Spec{
		Name:   "test.live_echo",
		Schema: map[string]any{"type": "object", "properties": map[string]any{}},
	})
	cfg := testutil.TestConfig(t.TempDir())
	cfg.LiveTools = false

	dialer := &testutil.ScriptedLiveDialer{}
	server := mockLiveServerWithRegistry(t, cfg, dialer, ownerAuth, registry)
	conn := dialMockLive(t, server)
	writeLiveFrame(t, conn, liveAuthFrame(auth.ModeDialogue))
	readLiveFrame(t, conn)
	waitForSession(t, dialer)

	if decls := dialer.DialedConfigs()[0].Tools; len(decls) != 0 {
		t.Fatalf("advertised tools = %v with the bridge disabled", decls)
	}
}
