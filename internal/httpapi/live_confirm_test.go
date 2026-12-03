package httpapi

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/testutil"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools"
)

type liveWriteTool struct{ count *int32 }

func (liveWriteTool) Name() string { return "test.live_write" }

func (w liveWriteTool) Run(_ context.Context, _ struct{}, _ auth.AuthSession) (tools.ToolResult, error) {
	atomic.AddInt32(w.count, 1)
	return tools.ToolResult{Spoken: "wrote", Detail: json.RawMessage(`{}`)}, nil
}

func liveToolsServer(t *testing.T, registry *tools.Registry, dialer *testutil.ScriptedLiveDialer) *httptest.Server {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/live", UpgradeLiveHandlerWithTimeout(testutil.TestConfig(t.TempDir()), dialer, ownerAuth, time.Second, registry))
	server := httptest.NewServer(r)
	t.Cleanup(server.Close)
	return server
}

func boolPtr(v bool) *bool { return &v }

func TestLiveConfirmApprovesPendingDestructiveCall(t *testing.T) {
	var count int32
	registry := tools.NewRegistry()
	tools.Register(registry, liveWriteTool{count: &count}, tools.Spec{
		Name:        "test.live_write",
		Destructive: true,
		Schema:      map[string]any{"type": "object", "properties": map[string]any{}},
	})
	pending, err := registry.Invoke(context.Background(), "test.live_write", json.RawMessage(`{}`),
		auth.AuthSession{UserID: "local", Role: auth.RoleOwner, Mode: auth.ModeDialogue})
	if err != nil {
		t.Fatalf("invoke: %v", err)
	}
	if pending.Confirmation == nil {
		t.Fatal("expected a pending confirmation")
	}

	dialer := &testutil.ScriptedLiveDialer{}
	server := liveToolsServer(t, registry, dialer)
	conn := dialMockLive(t, server)
	writeLiveFrame(t, conn, liveAuthFrame(auth.ModeDialogue))
	readLiveFrame(t, conn)
	waitForSession(t, dialer)

	writeLiveFrame(t, conn, ClientFrame{
		Type:      "confirm",
		RequestID: pending.Confirmation.RequestID,
		Approve:   boolPtr(true),
	})
	frame := readLiveFrame(t, conn)
	if frame.Type != "output_transcript" || frame.RequestID != pending.Confirmation.RequestID {
		t.Fatalf("frame = %+v, want output_transcript for %s", frame, pending.Confirmation.RequestID)
	}
	if atomic.LoadInt32(&count) != 1 {
		t.Fatalf("count = %d, want 1", count)
	}
}

func TestLiveConfirmCancelWritesNothing(t *testing.T) {
	var count int32
	registry := tools.NewRegistry()
	tools.Register(registry, liveWriteTool{count: &count}, tools.Spec{
		Name:        "test.live_write",
		Destructive: true,
		Schema:      map[string]any{"type": "object", "properties": map[string]any{}},
	})
	pending, err := registry.Invoke(context.Background(), "test.live_write", json.RawMessage(`{}`),
		auth.AuthSession{UserID: "local", Role: auth.RoleOwner, Mode: auth.ModeDialogue})
	if err != nil {
		t.Fatalf("invoke: %v", err)
	}

	dialer := &testutil.ScriptedLiveDialer{}
	server := liveToolsServer(t, registry, dialer)
	conn := dialMockLive(t, server)
	writeLiveFrame(t, conn, liveAuthFrame(auth.ModeDialogue))
	readLiveFrame(t, conn)
	waitForSession(t, dialer)

	writeLiveFrame(t, conn, ClientFrame{
		Type:      "confirm",
		RequestID: pending.Confirmation.RequestID,
		Approve:   boolPtr(false),
	})
	frame := readLiveFrame(t, conn)
	if frame.Type != "confirmation" || frame.RequestID != pending.Confirmation.RequestID {
		t.Fatalf("frame = %+v, want confirmation for %s", frame, pending.Confirmation.RequestID)
	}
	if atomic.LoadInt32(&count) != 0 {
		t.Fatalf("count = %d, want 0 writes after cancel", count)
	}
}
