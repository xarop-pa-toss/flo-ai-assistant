package telemetry

import (
	"bytes"
	"context"
	"log"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
)

func openQueueTestStore(t *testing.T) *store.Store {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "queue.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return store.New(db)
}

// captureLog redirects the standard logger to a buffer for the test.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	buf := &bytes.Buffer{}
	previous := log.Writer()
	log.SetOutput(buf)
	t.Cleanup(func() { log.SetOutput(previous) })
	return buf
}

func TestEnqueueNeverBlocksWhenQueueIsFull(t *testing.T) {
	repo := openQueueTestStore(t)
	// No Start: nothing drains, so the queue stays full after its capacity.
	recorder := NewRecorder(repo.DB())
	captureLog(t)

	start := time.Now()
	for i := 0; i < eventQueueCapacity*2; i++ {
		recorder.Enqueue(Event{UserID: "u_owner", Kind: KindChat, Model: "m"})
	}
	elapsed := time.Since(start)

	if elapsed > 5*time.Millisecond {
		t.Fatalf("Enqueue x%d took %s, want under 5ms with a full queue", eventQueueCapacity*2, elapsed)
	}
	if got, want := recorder.Dropped(), int64(eventQueueCapacity); got != want {
		t.Fatalf("dropped = %d, want %d (capacity %d of %d enqueued)", got, want, eventQueueCapacity, eventQueueCapacity*2)
	}
	if queued := len(recorder.queue); queued != eventQueueCapacity {
		t.Fatalf("queued = %d, want %d", queued, eventQueueCapacity)
	}
}

func TestEnqueueCountsDropsAndLogsOncePerMinute(t *testing.T) {
	repo := openQueueTestStore(t)
	recorder := NewRecorder(repo.DB())
	buf := captureLog(t)

	for i := 0; i < eventQueueCapacity+5; i++ {
		recorder.Enqueue(Event{UserID: "u_owner", Kind: KindChat})
	}
	if got, want := recorder.Dropped(), int64(5); got != want {
		t.Fatalf("dropped = %d, want %d", got, want)
	}
	if got := strings.Count(buf.String(), "event queue full"); got != 1 {
		t.Fatalf("queue-full log lines = %d, want 1; log: %s", got, buf.String())
	}

	// Further drops inside the same minute are counted but stay quiet.
	for i := 0; i < 5; i++ {
		recorder.Enqueue(Event{UserID: "u_owner", Kind: KindChat})
	}
	if got, want := recorder.Dropped(), int64(10); got != want {
		t.Fatalf("dropped after second burst = %d, want %d", got, want)
	}
	if got := strings.Count(buf.String(), "event queue full"); got != 1 {
		t.Fatalf("queue-full log lines after second burst = %d, want 1; log: %s", got, buf.String())
	}
}

func TestStopFlushesQueuedEvents(t *testing.T) {
	repo := openQueueTestStore(t)
	recorder := NewRecorder(repo.DB())
	recorder.Start(context.Background())

	for i := 0; i < 3; i++ {
		recorder.Enqueue(Event{UserID: "u_owner", Kind: KindChat, Model: "gemini-test"})
	}
	recorder.Stop()

	var count int
	if err := repo.DB().QueryRow(`SELECT COUNT(*) FROM usage_events`).Scan(&count); err != nil {
		t.Fatalf("count usage events: %v", err)
	}
	if count != 3 {
		t.Fatalf("persisted usage events = %d, want 3 after Stop", count)
	}

	// A late Enqueue after Stop is ignored instead of panicking on a closed
	// channel; the shutdown path must stay crash-free.
	recorder.Enqueue(Event{UserID: "u_owner", Kind: KindChat})
	if got := recorder.Dropped(); got != 0 {
		t.Fatalf("dropped after Stop = %d, want 0 (event ignored, not dropped)", got)
	}
}
