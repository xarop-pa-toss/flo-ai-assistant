package telemetry

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
)

func seedRetentionEvent(t *testing.T, dbPath, id string, at time.Time) {
	t.Helper()
	db, err := store.Open(context.Background(), dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.ExecContext(context.Background(), `
		INSERT INTO usage_events (id, user_id, model, input_tokens, output_tokens, latency_ms, created_at)
		VALUES (?, 'u_owner', 'm', 1, 2, 3, ?)`, id, at.UTC().Format(time.RFC3339Nano)); err != nil {
		t.Fatalf("seed %s: %v", id, err)
	}
}

// TestSweeperUsesCalendarDayCutoff pins the retention guarantee: the window is
// calendar-based, so at midnight the cutoff is midnight of today-15d, a row
// exactly 15 days old survives, and a row 15 days + 1s old is deleted by the
// same sweep instead of taking an extra cycle.
func TestSweeperUsesCalendarDayCutoff(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "retention.sqlite")
	now := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)

	seedRetentionEvent(t, dbPath, "ue_14d23h", now.Add(-(14*24*time.Hour + 23*time.Hour)))
	seedRetentionEvent(t, dbPath, "ue_15d00h", now.Add(-(15 * 24 * time.Hour)))
	seedRetentionEvent(t, dbPath, "ue_15d00h01s", now.Add(-(15*24*time.Hour + time.Second)))

	db, err := store.Open(context.Background(), dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = db.Close() }()

	result, ran, err := NewSweeper(db, store.DefaultRetentionDays).RunOnce(context.Background(), now)
	if err != nil || !ran {
		t.Fatalf("sweep = ran %v err %v, want a run", ran, err)
	}
	if result.UsageEventsDeleted != 1 {
		t.Fatalf("usage events deleted = %d, want 1", result.UsageEventsDeleted)
	}

	var cutoffAt string
	if err := db.QueryRow(`SELECT cutoff_at FROM retention_runs ORDER BY id DESC LIMIT 1`).Scan(&cutoffAt); err != nil {
		t.Fatalf("read retention run: %v", err)
	}
	if want := "2026-12-05T00:00:00Z"; cutoffAt != want {
		t.Fatalf("cutoff_at = %s, want %s", cutoffAt, want)
	}

	rows, err := db.Query(`SELECT id FROM usage_events ORDER BY id`)
	if err != nil {
		t.Fatalf("query remaining events: %v", err)
	}
	defer func() { _ = rows.Close() }()
	var remaining []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatalf("scan remaining event: %v", err)
		}
		remaining = append(remaining, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate remaining events: %v", err)
	}
	if len(remaining) != 2 || remaining[0] != "ue_14d23h" || remaining[1] != "ue_15d00h" {
		t.Fatalf("remaining = %v, want [ue_14d23h ue_15d00h]", remaining)
	}
}

func TestSweeperRecordsActualRunTime(t *testing.T) {
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "retention_ran_at.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = db.Close() }()

	now := time.Date(2026, 12, 20, 12, 34, 56, 0, time.UTC)
	result, ran, err := NewSweeper(db, store.DefaultRetentionDays).RunOnce(context.Background(), now)
	if err != nil || !ran {
		t.Fatalf("sweep = ran %v err %v, want a run", ran, err)
	}
	if !result.RanAt.Equal(now) {
		t.Fatalf("RanAt = %s, want the run time %s", result.RanAt, now)
	}
	var ranAt, cutoffAt string
	if err := db.QueryRow(`SELECT ran_at, cutoff_at FROM retention_runs ORDER BY id DESC LIMIT 1`).Scan(&ranAt, &cutoffAt); err != nil {
		t.Fatalf("read retention run: %v", err)
	}
	if ranAt != "2026-12-20T12:34:56Z" {
		t.Fatalf("ran_at = %s, want 2026-12-20T12:34:56Z", ranAt)
	}
	if cutoffAt != "2026-12-05T00:00:00Z" {
		t.Fatalf("cutoff_at = %s, want calendar-anchored 2026-12-05T00:00:00Z", cutoffAt)
	}
}
