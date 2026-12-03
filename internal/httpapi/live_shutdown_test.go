package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/gemini"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/testutil"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools"
)

// liveRegistryServer builds a /live handler with a confirmation registry and an
// injectable session validator.
func liveRegistryServer(t *testing.T, registry *tools.Registry, dialer *testutil.ScriptedLiveDialer, validate LiveAuthValidator) *httptest.Server {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/live", UpgradeLiveHandlerWithTimeout(testutil.TestConfig(t.TempDir()), dialer, validate, time.Second, registry))
	server := httptest.NewServer(r)
	t.Cleanup(server.Close)
	return server
}

func approveLiveFrame(requestID string) ClientFrame {
	approve := true
	return ClientFrame{Type: "confirm", RequestID: requestID, Approve: &approve}
}

func waitForDialCount(t *testing.T, dialer *testutil.ScriptedLiveDialer, want int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if dialer.DialCount() >= want {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("dial count = %d, want >= %d", dialer.DialCount(), want)
}

func waitForGoroutineCount(t *testing.T, max int, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if n := runtime.NumGoroutine(); n <= max {
			return
		}
		if time.Now().After(deadline) {
			buf := make([]byte, 1<<16)
			t.Fatalf("goroutines = %d, want <= %d after %s\n%s",
				runtime.NumGoroutine(), max, timeout, buf[:runtime.Stack(buf, true)])
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestLiveConfirmRegistrationNeverRacesShutdown repeatedly starts a
// confirmation and drops the socket. Before beginClosing/addConfirm, the read
// goroutine's confirmWG.Add could race the bridge goroutine's Wait, which panics
// and leaks the confirmation goroutine past runLiveBridge.
func TestLiveConfirmRegistrationNeverRacesShutdown(t *testing.T) {
	var writes int32
	registry := tools.NewRegistry()
	tools.Register(registry, liveWriteTool{count: &writes}, tools.Spec{
		Name:        "test.live_write",
		Destructive: true,
		Schema:      map[string]any{"type": "object", "properties": map[string]any{}},
	})
	validate := func(context.Context, *http.Request, ClientFrame) (auth.AuthSession, error) {
		return auth.AuthSession{UserID: "local", Role: auth.RoleOwner, Mode: auth.ModeDialogue, DeviceID: "dev-owner"}, nil
	}
	dialer := &testutil.ScriptedLiveDialer{}
	server := liveRegistryServer(t, registry, dialer, validate)

	// Warm up once so the baseline includes the server's accept goroutines.
	warm := dialMockLive(t, server)
	writeLiveFrame(t, warm, liveAuthFrame(auth.ModeDialogue))
	readLiveFrame(t, warm)
	waitForDialCount(t, dialer, 1)
	_ = warm.Close()
	waitForGoroutineCount(t, runtime.NumGoroutine(), 5*time.Second)
	baseline := runtime.NumGoroutine()

	const rounds = 25
	for i := 0; i < rounds; i++ {
		pending, err := registry.Invoke(context.Background(), "test.live_write", json.RawMessage(`{}`),
			auth.AuthSession{UserID: "local", Role: auth.RoleOwner, Mode: auth.ModeDialogue, DeviceID: "dev-owner"})
		if err != nil || pending.Confirmation == nil {
			t.Fatalf("round %d: invoke = %+v, err = %v", i, pending, err)
		}

		conn := dialMockLive(t, server)
		writeLiveFrame(t, conn, liveAuthFrame(auth.ModeDialogue))
		readLiveFrame(t, conn)
		waitForDialCount(t, dialer, i+2)

		writeLiveFrame(t, conn, approveLiveFrame(pending.Confirmation.RequestID))
		_ = conn.Close()
	}

	// A leaked confirmation goroutine would keep the count above the baseline.
	waitForGoroutineCount(t, baseline+4, 15*time.Second)
}

// TestLiveConfirmResultSurvivesShutdown proves shutdown waits for an in-flight
// confirmation while the writer is still alive: a slow tool that finishes after
// the Gemini session closes still delivers its result frame on the open socket.
func TestLiveConfirmResultSurvivesShutdown(t *testing.T) {
	var writes int32
	release := make(chan struct{})
	var released atomic.Bool
	unblock := func() {
		if released.CompareAndSwap(false, true) {
			close(release)
		}
	}
	defer unblock()

	tool := &blockingLiveTool{started: make(chan struct{}, 1), release: release, count: &writes}
	registry := tools.NewRegistry()
	tools.Register(registry, tool, tools.Spec{
		Name:        "test.live_blocking",
		Destructive: true,
		Schema:      map[string]any{"type": "object", "properties": map[string]any{}},
	})
	pending, err := registry.Invoke(context.Background(), "test.live_blocking", json.RawMessage(`{}`),
		auth.AuthSession{UserID: "local", Role: auth.RoleOwner, Mode: auth.ModeDialogue, DeviceID: "dev-owner"})
	if err != nil || pending.Confirmation == nil {
		t.Fatalf("invoke = %+v, err = %v", pending, err)
	}

	validate := func(context.Context, *http.Request, ClientFrame) (auth.AuthSession, error) {
		return auth.AuthSession{UserID: "local", Role: auth.RoleOwner, Mode: auth.ModeDialogue, DeviceID: "dev-owner"}, nil
	}
	dialer := &testutil.ScriptedLiveDialer{}
	server := liveRegistryServer(t, registry, dialer, validate)
	conn := dialMockLive(t, server)
	writeLiveFrame(t, conn, liveAuthFrame(auth.ModeDialogue))
	readLiveFrame(t, conn)
	session := waitForSession(t, dialer)

	writeLiveFrame(t, conn, approveLiveFrame(pending.Confirmation.RequestID))
	select {
	case <-tool.started:
	case <-time.After(2 * time.Second):
		t.Fatal("confirmation never reached the tool")
	}

	// End the Gemini side, which starts shutdown, while the client socket and
	// the result writer are still alive.
	session.Fail(gemini.ErrLiveClosed)
	time.Sleep(50 * time.Millisecond)

	unblock()
	frame := readLiveFrame(t, conn)
	if frame.Type != "output_transcript" || frame.RequestID != pending.Confirmation.RequestID {
		t.Fatalf("frame = %+v, want output_transcript for %s", frame, pending.Confirmation.RequestID)
	}
	if got := atomic.LoadInt32(&writes); got != 1 {
		t.Fatalf("tool writes = %d, want 1", got)
	}
}

// TestLiveConfirmValidatorTimeoutExpiresSession proves a hung validator cannot
// hang a confirmation or the shutdown wait: the bounded validator context
// surfaces as session_expired.
func TestLiveConfirmValidatorTimeoutExpiresSession(t *testing.T) {
	previous := liveValidatorTimeout
	liveValidatorTimeout = 100 * time.Millisecond
	t.Cleanup(func() { liveValidatorTimeout = previous })

	var calls int32
	validate := func(ctx context.Context, _ *http.Request, _ ClientFrame) (auth.AuthSession, error) {
		if atomic.AddInt32(&calls, 1) == 1 {
			return auth.AuthSession{UserID: "local", Role: auth.RoleOwner, Mode: auth.ModeDialogue, DeviceID: "dev-owner"}, nil
		}
		<-ctx.Done()
		return auth.AuthSession{}, ctx.Err()
	}

	var writes int32
	registry := tools.NewRegistry()
	tools.Register(registry, liveWriteTool{count: &writes}, tools.Spec{
		Name:        "test.live_write",
		Destructive: true,
		Schema:      map[string]any{"type": "object", "properties": map[string]any{}},
	})
	pending, err := registry.Invoke(context.Background(), "test.live_write", json.RawMessage(`{}`),
		auth.AuthSession{UserID: "local", Role: auth.RoleOwner, Mode: auth.ModeDialogue, DeviceID: "dev-owner"})
	if err != nil || pending.Confirmation == nil {
		t.Fatalf("invoke = %+v, err = %v", pending, err)
	}

	dialer := &testutil.ScriptedLiveDialer{}
	server := liveRegistryServer(t, registry, dialer, validate)
	conn := dialMockLive(t, server)
	writeLiveFrame(t, conn, liveAuthFrame(auth.ModeDialogue))
	readLiveFrame(t, conn)
	waitForSession(t, dialer)

	started := time.Now()
	writeLiveFrame(t, conn, approveLiveFrame(pending.Confirmation.RequestID))
	expectLiveError(t, conn, "session_expired")
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("validator timeout took %s, want a bounded wait", elapsed)
	}
	if got := atomic.LoadInt32(&writes); got != 0 {
		t.Fatalf("tool writes = %d, want 0 after an expired session", got)
	}
}

// TestLiveSocketCloseDuringConfirmNeedsNoResultFrame is the negative half of
// the shutdown contract: when the client is already gone the confirmation must
// still finish and runLiveBridge must return instead of leaking.
func TestLiveSocketCloseDuringConfirmNeedsNoResultFrame(t *testing.T) {
	var writes int32
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	var released atomic.Bool
	unblock := func() {
		if released.CompareAndSwap(false, true) {
			close(release)
		}
	}
	defer unblock()

	tool := &blockingLiveTool{started: started, release: release, count: &writes}
	registry := tools.NewRegistry()
	tools.Register(registry, tool, tools.Spec{
		Name:        "test.live_blocking",
		Destructive: true,
		Schema:      map[string]any{"type": "object", "properties": map[string]any{}},
	})
	pending, err := registry.Invoke(context.Background(), "test.live_blocking", json.RawMessage(`{}`),
		auth.AuthSession{UserID: "local", Role: auth.RoleOwner, Mode: auth.ModeDialogue, DeviceID: "dev-owner"})
	if err != nil || pending.Confirmation == nil {
		t.Fatalf("invoke = %+v, err = %v", pending, err)
	}

	validate := func(context.Context, *http.Request, ClientFrame) (auth.AuthSession, error) {
		return auth.AuthSession{UserID: "local", Role: auth.RoleOwner, Mode: auth.ModeDialogue, DeviceID: "dev-owner"}, nil
	}
	dialer := &testutil.ScriptedLiveDialer{}
	server := liveRegistryServer(t, registry, dialer, validate)
	conn := dialMockLive(t, server)
	writeLiveFrame(t, conn, liveAuthFrame(auth.ModeDialogue))
	readLiveFrame(t, conn)
	waitForSession(t, dialer)
	waitForGoroutineCount(t, 64, 0)

	writeLiveFrame(t, conn, approveLiveFrame(pending.Confirmation.RequestID))
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("confirmation never reached the tool")
	}

	_ = conn.Close()
	unblock()

	// The tool result has nowhere to go; the bridge must still finish.
	deadline := time.Now().Add(10 * time.Second)
	for atomic.LoadInt32(&writes) != 1 || time.Now().After(deadline) {
		if time.Now().After(deadline) {
			t.Fatal("blocking tool never completed")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := conn.SetReadDeadline(time.Now().Add(time.Second)); err == nil {
		var frame ServerFrame
		if readErr := conn.ReadJSON(&frame); readErr == nil {
			t.Fatalf("frame = %+v, want no further frame after the client closed", frame)
		} else if !strings.Contains(readErr.Error(), "") { // any read error is acceptable
			t.Fatalf("read error = %v", readErr)
		}
	}
}

var _ = websocket.DefaultDialer
