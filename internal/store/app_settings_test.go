package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"
)

func TestAppSettingRoundTrip(t *testing.T) {
	st, ctx := openTestStore(t)

	value, ok, err := st.GetAppSetting(ctx, "ai.provider")
	if err != nil {
		t.Fatalf("GetAppSetting absent: %v", err)
	}
	if ok || value != "" {
		t.Fatalf("absent setting = (%q, %v), want (\"\", false)", value, ok)
	}

	if err := st.SetAppSetting(ctx, "ai.provider", "opencode", "u_owner"); err != nil {
		t.Fatalf("SetAppSetting insert: %v", err)
	}
	value, ok, err = st.GetAppSetting(ctx, "ai.provider")
	if err != nil {
		t.Fatalf("GetAppSetting after insert: %v", err)
	}
	if !ok || value != "opencode" {
		t.Fatalf("setting = (%q, %v), want (\"opencode\", true)", value, ok)
	}

	var updatedBy, updatedAt string
	if err := st.DB().QueryRowContext(ctx,
		`SELECT updated_by, updated_at FROM app_settings WHERE key = ?`, "ai.provider",
	).Scan(&updatedBy, &updatedAt); err != nil {
		t.Fatalf("query audit columns: %v", err)
	}
	if updatedBy != "u_owner" {
		t.Errorf("updated_by = %q, want %q", updatedBy, "u_owner")
	}
	if _, err := time.Parse(time.RFC3339, updatedAt); err != nil {
		t.Errorf("updated_at = %q, not RFC3339: %v", updatedAt, err)
	}

	// Overwriting keeps one row and stores the new value.
	if err := st.SetAppSetting(ctx, "ai.provider", "gemini", "u_wife"); err != nil {
		t.Fatalf("SetAppSetting update: %v", err)
	}
	if n := countRows(t, st.DB(), "app_settings"); n != 1 {
		t.Fatalf("app_settings rows = %d, want 1", n)
	}
	value, ok, err = st.GetAppSetting(ctx, "ai.provider")
	if err != nil || !ok || value != "gemini" {
		t.Fatalf("setting after update = (%q, %v, %v), want (\"gemini\", true, nil)", value, ok, err)
	}

	if err := st.DeleteAppSetting(ctx, "ai.provider"); err != nil {
		t.Fatalf("DeleteAppSetting: %v", err)
	}
	value, ok, err = st.GetAppSetting(ctx, "ai.provider")
	if err != nil {
		t.Fatalf("GetAppSetting after delete: %v", err)
	}
	if ok || value != "" {
		t.Fatalf("setting after delete = (%q, %v), want (\"\", false)", value, ok)
	}
	// Deleting an absent row is a no-op, not an error.
	if err := st.DeleteAppSetting(ctx, "ai.provider"); err != nil {
		t.Fatalf("DeleteAppSetting absent: %v", err)
	}
}

func TestProviderUsageSince(t *testing.T) {
	st, ctx := openTestStore(t)
	now := time.Date(2026, 5, 12, 12, 0, 0, 0, time.UTC)

	entries := []struct {
		at    time.Time
		model string
		allow float64
		cost  float64
	}{
		{now.Add(-1 * time.Hour), "claude-sonnet-4", 5, 0.75},
		{now.Add(-4 * time.Hour), "claude-sonnet-4", 5, 0.75},
		{now.Add(-6 * time.Hour), "claude-sonnet-4", 5, 0.75},
	}
	for _, entry := range entries {
		if err := st.RecordProviderUsage(ctx, entry.at, entry.model, entry.allow, entry.cost); err != nil {
			t.Fatalf("RecordProviderUsage: %v", err)
		}
	}

	rows, err := st.ProviderUsageSince(ctx, now.Add(-5*time.Hour))
	if err != nil {
		t.Fatalf("ProviderUsageSince: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("rows in window = %d, want 2", len(rows))
	}
	if rows[1].At.Before(rows[0].At) {
		t.Errorf("rows not ordered oldest-first: %v", rows)
	}
	for _, row := range rows {
		if row.Model != "claude-sonnet-4" || row.Allowance != 5 || row.CostUSD != 0.75 {
			t.Errorf("unexpected row: %+v", row)
		}
	}
}

// TestMigrationAddsSettingsTablesToLegacyDB opens a database created before
// app_settings/provider_usage/admin_elevated_at existed and confirms Open
// backfills them, and that opening the same file twice is a no-op.
func TestMigrationAddsSettingsTablesToLegacyDB(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "legacy.sqlite")

	raw, err := sql.Open("sqlite3", dbPath)
	if err != nil {
		t.Fatalf("sql.Open legacy: %v", err)
	}
	// Pre-change schema: sessions lacks admin_elevated_at, no settings tables.
	if _, err := raw.ExecContext(ctx, `
		CREATE TABLE sessions (
			id TEXT PRIMARY KEY,
			user_id TEXT,
			device_id TEXT NOT NULL,
			mode TEXT NOT NULL,
			expires_at TEXT NOT NULL,
			authorized_at TEXT NOT NULL,
			created_at TEXT NOT NULL
		);
		CREATE TABLE usage_events (
			id TEXT PRIMARY KEY,
			user_id TEXT NOT NULL,
			model TEXT NOT NULL,
			input_tokens INTEGER NOT NULL,
			output_tokens INTEGER NOT NULL,
			latency_ms INTEGER NOT NULL,
			created_at TEXT NOT NULL
		);
	`); err != nil {
		t.Fatalf("create legacy schema: %v", err)
	}
	if err := raw.Close(); err != nil {
		t.Fatalf("close legacy db: %v", err)
	}

	for attempt := 1; attempt <= 2; attempt++ {
		db, err := Open(ctx, dbPath)
		if err != nil {
			t.Fatalf("Open attempt %d: %v", attempt, err)
		}
		cols, err := tableColumns(ctx, db, "sessions")
		if err != nil {
			t.Fatalf("tableColumns attempt %d: %v", attempt, err)
		}
		if !cols["admin_elevated_at"] {
			t.Fatalf("attempt %d: sessions.admin_elevated_at missing", attempt)
		}
		for _, table := range []string{"app_settings", "provider_usage"} {
			if countRows(t, db, table) != 0 {
				t.Fatalf("attempt %d: %s should start empty", attempt, table)
			}
		}
		if err := db.Close(); err != nil {
			t.Fatalf("close attempt %d: %v", attempt, err)
		}
	}
}
