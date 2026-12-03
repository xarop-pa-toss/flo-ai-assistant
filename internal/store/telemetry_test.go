package store_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
)

func newTelemetryStore(t *testing.T) (*sql.DB, *store.Store) {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "telemetry.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db, store.New(db)
}

func insertUsageEvent(t *testing.T, db *sql.DB, id, userID, model, kind, tool string, ok bool, code string, input, output, latencyMS int64, createdAt time.Time) {
	t.Helper()
	_, err := db.ExecContext(context.Background(), `
		INSERT INTO usage_events
			(id, user_id, model, input_tokens, output_tokens, latency_ms, created_at, kind, tool, ok, code)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, userID, model, input, output, latencyMS, createdAt.UTC().Format(time.RFC3339Nano),
		kind, nullString(tool), ok, nullString(code),
	)
	if err != nil {
		t.Fatalf("insert usage event %s: %v", id, err)
	}
}

func nullString(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func TestSummarizeTelemetryWindowBoundary(t *testing.T) {
	db, _ := newTelemetryStore(t)
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	// A 15-day window includes today and the 14 preceding calendar days.
	windowStart := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)

	insertUsageEvent(t, db, "ue_now", "u_owner", "m", "chat", "", true, "", 10, 20, 100, now)
	insertUsageEvent(t, db, "ue_window_start", "u_owner", "m", "chat", "", true, "", 11, 21, 110, windowStart)
	insertUsageEvent(t, db, "ue_before_start", "u_owner", "m", "chat", "", true, "", 12, 22, 120, windowStart.Add(-time.Second))
	insertUsageEvent(t, db, "ue_prev_day", "u_owner", "m", "chat", "", true, "", 13, 23, 130, now.AddDate(0, 0, -15))

	summary, err := store.SummarizeTelemetry(context.Background(), db, store.TelemetryQuery{Days: 15, Now: now})
	if err != nil {
		t.Fatalf("summarize: %v", err)
	}
	if !summary.WindowStart.Equal(windowStart) {
		t.Fatalf("WindowStart = %s, want calendar midnight %s", summary.WindowStart.UTC().Format(time.RFC3339), windowStart.Format(time.RFC3339))
	}
	// The returned windowStart is today-(days-1) at the same instant the SQL
	// compares against, so the window spans exactly `days` calendar days.
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	if want := today.AddDate(0, 0, -(summary.WindowDays - 1)); !summary.WindowStart.Equal(want) {
		t.Fatalf("WindowStart = %s, want today-(days-1) = %s", summary.WindowStart, want)
	}
	// Calendar-based and inside the retention horizon: the first day of the
	// window is in, the day before it is out.
	if summary.TotalEvents != 2 {
		t.Fatalf("TotalEvents = %d, want 2 (now and the exact window-start row)", summary.TotalEvents)
	}
	if len(summary.Days) != 2 {
		t.Fatalf("days = %+v, want 2 day buckets", summary.Days)
	}

	oneDay, err := store.SummarizeTelemetry(context.Background(), db, store.TelemetryQuery{Days: 1, Now: now})
	if err != nil {
		t.Fatalf("summarize one day: %v", err)
	}
	if !oneDay.WindowStart.Equal(today) {
		t.Fatalf("one-day WindowStart = %s, want today %s", oneDay.WindowStart, today)
	}
	if oneDay.TotalEvents != 1 {
		t.Fatalf("one-day TotalEvents = %d, want 1", oneDay.TotalEvents)
	}
}

func TestSummarizeTelemetryPercentilesAndBreakdowns(t *testing.T) {
	db, _ := newTelemetryStore(t)
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

	// Fixed fixture: latencies 1..100ms give nearest-rank p50=50 and p95=95.
	for i := 1; i <= 100; i++ {
		insertUsageEvent(t, db, "ue_"+time.Unix(int64(i), 0).Format("150405"),
			"u_owner", "model-a", "chat", "", true, "", int64(i), int64(i*2), int64(i), now)
	}
	// One guest tool failure on the previous day keeps the 100-sample latency
	// fixture exact while still exercising the split, tool, and error views.
	insertUsageEvent(t, db, "ue_tool", "", "model-b", "tool", "search.web", false, "tool_failed", 0, 0, 250, now.AddDate(0, 0, -1))

	summary, err := store.SummarizeTelemetry(context.Background(), db, store.TelemetryQuery{Days: 15, Now: now})
	if err != nil {
		t.Fatalf("summarize: %v", err)
	}
	if summary.TotalEvents != 101 || summary.HouseholdEvents != 100 || summary.GuestEvents != 1 {
		t.Fatalf("split = total %d household %d guest %d, want 101/100/1",
			summary.TotalEvents, summary.HouseholdEvents, summary.GuestEvents)
	}
	if len(summary.Days) != 2 {
		t.Fatalf("days = %+v, want two buckets", summary.Days)
	}
	day := summary.Days[1]
	if day.Events != 100 || day.InputTokens != 5050 || day.OutputTokens != 10100 {
		t.Fatalf("day totals = %+v, want 100 events, 5050 input, 10100 output", day)
	}
	if day.LatencyP50MS != 50 || day.LatencyP95MS != 95 {
		t.Fatalf("day p50/p95 = %d/%d, want 50/95", day.LatencyP50MS, day.LatencyP95MS)
	}

	if len(summary.Models) != 2 {
		t.Fatalf("models = %+v, want 2", summary.Models)
	}
	if summary.Models[0].Model != "model-a" || summary.Models[0].Events != 100 {
		t.Fatalf("top model = %+v, want model-a with 100 events", summary.Models[0])
	}
	if summary.Models[0].LatencyP50MS != 50 || summary.Models[0].LatencyP95MS != 95 {
		t.Fatalf("model p50/p95 = %d/%d, want 50/95", summary.Models[0].LatencyP50MS, summary.Models[0].LatencyP95MS)
	}

	if len(summary.Tools) != 1 || summary.Tools[0].Tool != "search.web" || summary.Tools[0].Failures != 1 {
		t.Fatalf("tools = %+v, want search.web with one failure", summary.Tools)
	}
	if len(summary.Errors) != 1 || summary.Errors[0].Code != "tool_failed" || summary.Errors[0].Events != 1 {
		t.Fatalf("errors = %+v, want tool_failed x1", summary.Errors)
	}
}

func TestSummarizeTelemetryScopesToMember(t *testing.T) {
	db, repo := newTelemetryStore(t)
	ctx := context.Background()
	for _, u := range []struct{ id, role string }{{"u_owner", "owner"}, {"u_wife", "wife"}} {
		if err := repo.CreateUser(ctx, store.User{ID: u.id, DisplayName: u.id, Role: u.role, PINHash: "unused"}); err != nil {
			t.Fatalf("create user %s: %v", u.id, err)
		}
	}
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	insertUsageEvent(t, db, "ue_owner_1", "u_owner", "model-a", "chat", "", true, "", 10, 20, 100, now)
	insertUsageEvent(t, db, "ue_owner_2", "u_owner", "model-a", "chat", "", true, "", 10, 20, 200, now)
	insertUsageEvent(t, db, "ue_wife_1", "u_wife", "model-a", "chat", "", true, "", 30, 40, 300, now)

	wife := "u_wife"
	summary, err := store.SummarizeTelemetry(ctx, db, store.TelemetryQuery{Days: 15, Now: now, UserID: &wife})
	if err != nil {
		t.Fatalf("summarize wife: %v", err)
	}
	if summary.TotalEvents != 1 || summary.HouseholdEvents != 1 || summary.GuestEvents != 0 {
		t.Fatalf("wife summary = %+v, want only her one event", summary)
	}
	if len(summary.Models) != 1 || summary.Models[0].InputTokens != 30 {
		t.Fatalf("wife models = %+v, want 30 input tokens", summary.Models)
	}

	owner := "u_owner"
	ownerSummary, err := store.SummarizeTelemetry(ctx, db, store.TelemetryQuery{Days: 15, Now: now, UserID: &owner})
	if err != nil {
		t.Fatalf("summarize owner: %v", err)
	}
	if ownerSummary.TotalEvents != 2 {
		t.Fatalf("owner TotalEvents = %d, want 2", ownerSummary.TotalEvents)
	}
}
