package httpapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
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
	confirmAuth := func(context.Context, *http.Request, ClientFrame) (auth.AuthSession, error) {
		return auth.AuthSession{UserID: "local", Role: auth.RoleOwner, Mode: auth.ModeDialogue, DeviceID: "dev-owner"}, nil
	}
	r.GET("/live", UpgradeLiveHandlerWithTimeout(testutil.TestConfig(t.TempDir()), dialer, confirmAuth, time.Second, registry))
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
		auth.AuthSession{UserID: "local", Role: auth.RoleOwner, Mode: auth.ModeDialogue, DeviceID: "dev-owner"})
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
		auth.AuthSession{UserID: "local", Role: auth.RoleOwner, Mode: auth.ModeDialogue, DeviceID: "dev-owner"})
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
	if frame.Type != "confirmation_cancelled" || frame.RequestID != pending.Confirmation.RequestID {
		t.Fatalf("frame = %+v, want confirmation_cancelled for %s", frame, pending.Confirmation.RequestID)
	}
	if atomic.LoadInt32(&count) != 0 {
		t.Fatalf("count = %d, want 0 writes after cancel", count)
	}
}

type blockingLiveTool struct {
	started chan struct{}
	release chan struct{}
	count   *int32
}

func (b *blockingLiveTool) Name() string { return "test.live_blocking" }

func (b *blockingLiveTool) Run(ctx context.Context, _ struct{}, _ auth.AuthSession) (tools.ToolResult, error) {
	atomic.AddInt32(b.count, 1)
	b.started <- struct{}{}
	select {
	case <-b.release:
	case <-ctx.Done():
		return tools.ToolResult{}, ctx.Err()
	}
	return tools.ToolResult{Spoken: "wrote", Detail: json.RawMessage(`{}`)}, nil
}

// TestLiveConfirmRunsOffReadLoop proves a slow destructive tool does not stall
// inbound frames: a confirmation runs in its own goroutine while the socket
// keeps accepting audio and never trips the read deadline.
func TestLiveConfirmRunsOffReadLoop(t *testing.T) {
	var count int32
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()

	tool := &blockingLiveTool{
		started: make(chan struct{}, 1),
		release: release,
		count:   &count,
	}
	registry := tools.NewRegistry()
	tools.Register(registry, tool, tools.Spec{
		Name:        "test.live_blocking",
		Destructive: true,
		Schema:      map[string]any{"type": "object", "properties": map[string]any{}},
	})
	pending, err := registry.Invoke(context.Background(), "test.live_blocking", json.RawMessage(`{}`),
		auth.AuthSession{UserID: "local", Role: auth.RoleOwner, Mode: auth.ModeDialogue, DeviceID: "dev-owner"})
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
	session := waitForSession(t, dialer)

	writeLiveFrame(t, conn, ClientFrame{
		Type:      "confirm",
		RequestID: pending.Confirmation.RequestID,
		Approve:   boolPtr(true),
	})
	select {
	case <-tool.started:
	case <-time.After(2 * time.Second):
		t.Fatal("confirmation never reached the tool")
	}

	// The tool is still blocked; the read loop must accept more input.
	writeLiveFrame(t, conn, ClientFrame{
		Type: "audio",
		Data: base64.StdEncoding.EncodeToString(make([]byte, 640)),
	})
	waitForSend(t, session, "audio")

	unblock()
	frame := readLiveFrame(t, conn)
	if frame.Type != "output_transcript" || frame.RequestID != pending.Confirmation.RequestID {
		t.Fatalf("frame = %+v, want output_transcript", frame)
	}
	if atomic.LoadInt32(&count) != 1 {
		t.Fatalf("count = %d, want 1", count)
	}
}
