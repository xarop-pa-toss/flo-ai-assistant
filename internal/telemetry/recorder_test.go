package telemetry

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
)

func TestRecorderRecordsEvent(t *testing.T) {
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "recorder.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer db.Close()

	recorder := NewRecorder(db)
	if err := recorder.Record(context.Background(), Event{
		UserID: "u_owner", Kind: KindChat, Model: "gemini-test",
		InputTokens: 12, OutputTokens: 34, LatencyMS: 56, OK: true,
	}); err != nil {
		t.Fatalf("record: %v", err)
	}

	var kind, model string
	var input, output, latency, ok int
	if err := db.QueryRow(`SELECT kind, model, input_tokens, output_tokens, latency_ms, ok FROM usage_events`).
		Scan(&kind, &model, &input, &output, &latency, &ok); err != nil {
		t.Fatalf("read back: %v", err)
	}
	if kind != KindChat || model != "gemini-test" || input != 12 || output != 34 || latency != 56 || ok != 1 {
		t.Fatalf("row = %s/%s/%d/%d/%d/%d, want chat/gemini-test/12/34/56/1",
			kind, model, input, output, latency, ok)
	}
}

func TestRecorderIsBestEffortOnClosedDB(t *testing.T) {
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "closed.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	recorder := NewRecorder(db)
	if err := db.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}

	// A closed database must surface as an error, not a panic, and must never
	// take the caller down with it.
	if err := recorder.Record(context.Background(), Event{Kind: KindTool, Tool: "todo", OK: false, Code: "tool_failed"}); err == nil {
		t.Fatal("record on closed DB = nil error, want failure")
	}
}

func TestNilRecorderIsSafe(t *testing.T) {
	if err := NewRecorder(nil).Record(context.Background(), Event{Kind: KindChat}); err != nil {
		t.Fatalf("nil recorder error = %v, want nil", err)
	}
	var nilRecorder *Recorder
	if err := nilRecorder.Record(context.Background(), Event{Kind: KindChat}); err != nil {
		t.Fatalf("typed nil recorder error = %v, want nil", err)
	}
}

func TestSweeperUsesDefaultRetentionWindow(t *testing.T) {
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "sweep.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer db.Close()

	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	for _, row := range []struct {
		id string
		at time.Time
	}{
		{"ue_old", now.AddDate(0, 0, -16)},
		{"ue_new", now.AddDate(0, 0, -2)},
	} {
		if _, err := db.ExecContext(context.Background(), `
			INSERT INTO usage_events (id, user_id, model, input_tokens, output_tokens, latency_ms, created_at)
			VALUES (?, 'u_owner', 'm', 1, 2, 3, ?)`, row.id, row.at.Format(time.RFC3339Nano)); err != nil {
			t.Fatalf("seed %s: %v", row.id, err)
		}
	}

	result, ran, err := NewSweeper(db, 0).RunOnce(context.Background(), now)
	if err != nil || !ran {
		t.Fatalf("sweep = ran %v err %v, want a run", ran, err)
	}
	if result.UsageEventsDeleted != 1 {
		t.Fatalf("usage events deleted = %d, want 1", result.UsageEventsDeleted)
	}
	var remaining int
	if err := db.QueryRow(`SELECT COUNT(*) FROM usage_events`).Scan(&remaining); err != nil {
		t.Fatalf("count: %v", err)
	}
	if remaining != 1 {
		t.Fatalf("remaining usage events = %d, want 1", remaining)
	}
}

func TestSweeperSingleFlight(t *testing.T) {
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "single-flight.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer db.Close()

	entered := make(chan struct{}, 1)
	release := make(chan struct{}, 1)
	sweeper := NewSweeper(db, store.DefaultRetentionDays)
	sweeper.sweep = func(ctx context.Context, db *sql.DB, now time.Time, days int) (store.RetentionResult, error) {
		entered <- struct{}{}
		<-release
		return store.RetentionResult{}, nil
	}

	first := make(chan error, 1)
	go func() {
		_, ran, err := sweeper.RunOnce(context.Background(), time.Now())
		if err != nil {
			first <- err
			return
		}
		if !ran {
			first <- fmt.Errorf("first run skipped")
			return
		}
		first <- nil
	}()
	<-entered

	if _, ran, err := sweeper.RunOnce(context.Background(), time.Now()); ran || err != nil {
		t.Fatalf("concurrent RunOnce = ran %v err %v, want skipped without error", ran, err)
	}

	release <- struct{}{}
	if err := <-first; err != nil {
		t.Fatalf("first RunOnce: %v", err)
	}

	// Once the in-flight sweep finishes a new run must be allowed again.
	second := make(chan error, 1)
	go func() {
		_, ran, err := sweeper.RunOnce(context.Background(), time.Now())
		if err == nil && !ran {
			err = fmt.Errorf("run skipped with an idle sweeper")
		}
		second <- err
	}()
	<-entered
	release <- struct{}{}
	if err := <-second; err != nil {
		t.Fatalf("third RunOnce: %v", err)
	}
}
