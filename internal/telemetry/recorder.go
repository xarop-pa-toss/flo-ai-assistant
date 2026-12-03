// Package telemetry records local usage events for the in-app cost and latency
// view. Nothing leaves the box: events are written to the same SQLite file the
// rest of Flo uses.
package telemetry

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"log"
	"sync"
	"sync/atomic"
	"time"
)

// Event kinds stored in usage_events.kind.
const (
	KindChat = "chat"
	KindLive = "live"
	KindTool = "tool"
)

const (
	// eventQueueCapacity bounds the in-memory queue. Requests only ever touch
	// this buffer, so a stalled SQLite writer can never block a chat reply or
	// a spoken turn. Overflow is dropped and counted, never waited on.
	eventQueueCapacity = 1024
	// eventWriteTimeout bounds one background insert. The store's busy_timeout
	// is 5s; capping the write lower keeps a stalled sweep from pinning the
	// drain goroutine indefinitely.
	eventWriteTimeout = 2 * time.Second
	// dropLogInterval rate-limits the "queue full" warning so a long stall
	// cannot flood the logs.
	dropLogInterval = time.Minute
)

// Event is one model or tool interaction worth counting.
type Event struct {
	ID           string
	UserID       string
	Kind         string
	Model        string
	InputTokens  int
	OutputTokens int
	LatencyMS    int64
	CreatedAt    time.Time
	Tool         string
	OK           bool
	Code         string
}

// Recorder writes usage events. It is best-effort by design: Record never
// panics and returns an error only so tests and callers can observe a failure.
// A telemetry failure must never fail a chat, tool, or live request.
//
// HTTP handlers only call Enqueue, which never blocks. Start runs one drain
// goroutine that performs the actual inserts, and Stop flushes the queue.
type Recorder struct {
	db      *sql.DB
	queue   chan Event
	dropped atomic.Int64

	startOnce sync.Once
	stopOnce  sync.Once
	wg        sync.WaitGroup

	mu          sync.RWMutex
	closed      bool
	lastDropLog atomic.Int64
}

// NewRecorder returns a recorder over db. A nil recorder is a safe no-op.
func NewRecorder(db *sql.DB) *Recorder {
	if db == nil {
		return nil
	}
	return &Recorder{db: db, queue: make(chan Event, eventQueueCapacity)}
}

// Start launches the single drain goroutine and stops it when ctx is done.
// Calls after the first are no-ops.
func (r *Recorder) Start(ctx context.Context) {
	if r == nil || r.db == nil {
		return
	}
	r.startOnce.Do(func() {
		r.wg.Add(1)
		go r.drain()
		context.AfterFunc(ctx, r.Stop)
	})
}

// Stop closes the queue, writes everything already queued, and waits for the
// drain goroutine to finish. It is safe to call more than once.
func (r *Recorder) Stop() {
	if r == nil || r.db == nil {
		return
	}
	r.stopOnce.Do(func() {
		r.mu.Lock()
		r.closed = true
		close(r.queue)
		r.mu.Unlock()
		r.wg.Wait()
	})
}

// Enqueue hands one event to the background writer without blocking. When the
// queue is full the event is dropped, counted, and logged at most once a
// minute; callers never learn about it because telemetry is best-effort.
func (r *Recorder) Enqueue(event Event) {
	if r == nil || r.db == nil {
		return
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.closed {
		return
	}
	select {
	case r.queue <- normalizeEvent(event):
	default:
		r.logDrop(r.dropped.Add(1))
	}
}

// Dropped reports how many events overflowed the queue since start.
func (r *Recorder) Dropped() int64 {
	if r == nil {
		return 0
	}
	return r.dropped.Load()
}

func (r *Recorder) drain() {
	defer r.wg.Done()
	for event := range r.queue {
		ctx, cancel := context.WithTimeout(context.Background(), eventWriteTimeout)
		_ = r.Record(ctx, event)
		cancel()
	}
}

func (r *Recorder) logDrop(dropped int64) {
	now := time.Now().UnixNano()
	last := r.lastDropLog.Load()
	if last != 0 && now-last < int64(dropLogInterval) {
		return
	}
	if !r.lastDropLog.CompareAndSwap(last, now) {
		return
	}
	log.Printf("telemetry warning: event queue full, dropped %d event(s) so far", dropped)
}

// Record inserts one event immediately on the caller's goroutine. It backs the
// -telemetry-report CLI path and tests; HTTP handlers use Enqueue so a slow
// write can never delay a reply.
func (r *Recorder) Record(ctx context.Context, event Event) error {
	if r == nil || r.db == nil {
		return nil
	}
	event = normalizeEvent(event)

	_, err := r.db.ExecContext(ctx, `
		INSERT INTO usage_events
			(id, user_id, model, input_tokens, output_tokens, latency_ms, created_at, kind, tool, ok, code)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		event.ID,
		event.UserID,
		event.Model,
		event.InputTokens,
		event.OutputTokens,
		event.LatencyMS,
		event.CreatedAt.UTC().Format(time.RFC3339Nano),
		event.Kind,
		nullableString(event.Tool),
		event.OK,
		nullableString(event.Code),
	)
	if err != nil {
		log.Printf("telemetry warning: record %s event: %v", event.Kind, err)
		return fmt.Errorf("record telemetry event: %w", err)
	}
	return nil
}

// normalizeEvent applies the insert defaults: kind chat, a generated id and
// timestamp, and non-negative counters.
func normalizeEvent(event Event) Event {
	if event.Kind == "" {
		event.Kind = KindChat
	}
	if event.CreatedAt.IsZero() {
		event.CreatedAt = time.Now().UTC()
	}
	if event.ID == "" {
		event.ID = newEventID()
	}
	if event.InputTokens < 0 {
		event.InputTokens = 0
	}
	if event.OutputTokens < 0 {
		event.OutputTokens = 0
	}
	if event.LatencyMS < 0 {
		event.LatencyMS = 0
	}
	return event
}

func nullableString(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func newEventID() string {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return fmt.Sprintf("ue_%d", time.Now().UnixNano())
	}
	return "ue_" + hex.EncodeToString(raw[:])
}
