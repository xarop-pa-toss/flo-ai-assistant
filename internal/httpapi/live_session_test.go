package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/conversation"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/testutil"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools"
)

// TestLiveConfirmRejectsExpiredSession proves the socket re-validates its
// session on confirm: an expired session gets a terminal session_expired frame
// and the pending destructive call never runs.
func TestLiveConfirmRejectsExpiredSession(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx := context.Background()

	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "live-session.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	repo := store.New(db)
	hash, err := auth.HashPIN("4821")
	if err != nil {
		t.Fatalf("hash pin: %v", err)
	}
	if err := repo.CreateUser(ctx, store.User{ID: "u_owner", DisplayName: "Owner", Role: auth.RoleOwner, PINHash: hash}); err != nil {
		t.Fatalf("create user: %v", err)
	}
	conv := conversation.New(repo)

	var clockNano atomic.Int64
	clockNano.Store(time.Now().UnixNano())
	cfg := testutil.TestConfig(t.TempDir())
	cfg.AuthTTL = time.Hour
	authH := NewAuthHandlersWithConversations(cfg, repo, conv)
	authH.Now = func() time.Time { return time.Unix(0, clockNano.Load()) }

	var count int32
	registry := tools.NewRegistry()
	tools.Register(registry, liveWriteTool{count: &count}, tools.Spec{
		Name:        "test.live_write",
		Destructive: true,
		Schema:      map[string]any{"type": "object", "properties": map[string]any{}},
	})
	dialer := &testutil.ScriptedLiveDialer{}
	router := NewRouterWithDeps(cfg, RouterDeps{
		Store:         repo,
		Conversations: conv,
		Auth:          authH,
		ChatClient:    &testutil.FakeChatClient{Reply: "ok"},
		LiveDialer:    dialer,
		Tools:         registry,
	})
	server := httptest.NewServer(router)
	t.Cleanup(server.Close)

	loginBody, _ := json.Marshal(map[string]string{
		"userId": "u_owner", "pin": "4821", "deviceId": "dev-live", "mode": auth.ModeDialogue,
	})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/auth/pin", bytes.NewReader(loginBody))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("login status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var sessionCookie *http.Cookie
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == SessionCookieName {
			sessionCookie = cookie
		}
	}
	if sessionCookie == nil {
		t.Fatal("login did not set a session cookie")
	}

	pending, err := registry.Invoke(ctx, "test.live_write", json.RawMessage(`{}`),
		auth.AuthSession{
			UserID:       "u_owner",
			Role:         auth.RoleOwner,
			DeviceID:     "dev-live",
			Mode:         auth.ModeDialogue,
			AuthorizedAt: time.Now(),
			ExpiresAt:    time.Now().Add(time.Hour),
		})
	if err != nil {
		t.Fatalf("invoke: %v", err)
	}
	if pending.Confirmation == nil {
		t.Fatal("expected a pending confirmation")
	}

	header := http.Header{}
	header.Set("Cookie", sessionCookie.String())
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/live", header)
	if err != nil {
		t.Fatalf("dial /live: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	writeLiveFrame(t, conn, ClientFrame{Type: "auth", DeviceID: "dev-live", Mode: auth.ModeDialogue})
	if frame := readLiveFrame(t, conn); frame.Type != "connected" {
		t.Fatalf("frame = %+v, want connected", frame)
	}
	waitForSession(t, dialer)

	// Let the session expire while the socket is still open and idle.
	clockNano.Store(time.Now().Add(2 * time.Hour).UnixNano())

	writeLiveFrame(t, conn, ClientFrame{
		Type:      "confirm",
		RequestID: pending.Confirmation.RequestID,
		Approve:   boolPtr(true),
	})
	frame := readLiveFrame(t, conn)
	if frame.Type != "error" || frame.Code != "session_expired" {
		t.Fatalf("frame = %+v, want session_expired", frame)
	}
	if atomic.LoadInt32(&count) != 0 {
		t.Fatalf("count = %d, want the pending call not to execute", count)
	}

	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	var closed ServerFrame
	if err := conn.ReadJSON(&closed); err == nil {
		t.Fatalf("socket stayed open after session_expired, read %+v", closed)
	}
}
