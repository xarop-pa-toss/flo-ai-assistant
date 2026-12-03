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

// TestEnqueueNeverBlocksWhenQueueIsFull proves the recorder's core promise: a
// caller on the request path never waits for the database writer. The
// load-bearing assertion is structural — the queue is full *and* a consumer
// exists but is deliberately stalled on a channel, so any send that waited for
// the consumer would hang. The wall-clock bound is only a generous backstop;
// an absolute few-millisecond deadline turns scheduler jitter under -race into
// a flake without strengthening the property.
func TestEnqueueNeverBlocksWhenQueueIsFull(t *testing.T) {
	repo := openQueueTestStore(t)
	captureLog(t)

	// No Start: the test plays the drain goroutine's role by hand so the queue
	// can be pinned full at a known point.
	recorder := NewRecorder(repo.DB())

	for i := 0; i < eventQueueCapacity; i++ {
		recorder.Enqueue(Event{UserID: "u_owner", Kind: KindChat, Model: "m"})
	}

	// A fake sink takes exactly one event, freeing one buffer slot, and then
	// stalls. This is stronger than having no reader at all: the queue is full
	// while a receiver exists but is not ready, which is the only state that
	// could block a naive send.
	took := make(chan struct{})
	release := make(chan struct{})
	consumerReturned := make(chan struct{})
	t.Cleanup(func() { close(release) })
	go func() {
		<-recorder.queue
		close(took)
		<-release
		close(consumerReturned)
	}()
	<-took

	// Refill the vacated slot so the buffer is full again.
	recorder.Enqueue(Event{UserID: "u_owner", Kind: KindChat, Model: "m"})
	if queued := len(recorder.queue); queued != eventQueueCapacity {
		t.Fatalf("queued before burst = %d, want %d", queued, eventQueueCapacity)
	}
	if got := recorder.Dropped(); got != 0 {
		t.Fatalf("dropped before burst = %d, want 0", got)
	}

	const overrun = eventQueueCapacity * 2
	finished := make(chan time.Duration, 1)
	go func() {
		started := time.Now()
		for i := 0; i < overrun; i++ {
			recorder.Enqueue(Event{UserID: "u_owner", Kind: KindChat, Model: "m"})
		}
		finished <- time.Since(started)
	}()

	var elapsed time.Duration
	select {
	case elapsed = <-finished:
	case <-time.After(5 * time.Second):
		t.Fatalf("Enqueue x%d did not return within 5s while the consumer was stalled: it blocks on a full queue", overrun)
	}

	// A blocking implementation never reaches the 5s case above, so this bound
	// only rejects pathological slowdown; 2048 non-blocking sends take far less.
	if elapsed > 250*time.Millisecond {
		t.Fatalf("Enqueue x%d took %s with a full queue, want under 250ms", overrun, elapsed)
	}
	if got, want := recorder.Dropped(), int64(overrun); got != want {
		t.Fatalf("dropped = %d, want %d (capacity %d, %d enqueued into a full queue)", got, want, eventQueueCapacity, overrun)
	}
	if queued := len(recorder.queue); queued != eventQueueCapacity {
		t.Fatalf("queued after burst = %d, want %d (rejected events must not displace queued ones)", queued, eventQueueCapacity)
	}
	select {
	case <-consumerReturned:
		t.Fatal("stalled consumer returned during the burst; the queue was not actually held full")
	default:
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
