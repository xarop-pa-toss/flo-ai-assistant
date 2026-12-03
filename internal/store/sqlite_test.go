package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func countRows(t *testing.T, db *sql.DB, table string) int {
	t.Helper()
	var n int
	if err := db.QueryRow("SELECT COUNT(*) FROM " + table).Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

func TestOpenPragmasAndRetentionSweep(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "flo.sqlite")

	db, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer func() { _ = db.Close() }()

	var journalMode string
	if err := db.QueryRowContext(ctx, "PRAGMA journal_mode;").Scan(&journalMode); err != nil {
		t.Fatalf("query journal_mode: %v", err)
	}
	if strings.ToLower(journalMode) != "wal" {
		t.Fatalf("journal_mode = %q, want wal", journalMode)
	}

	var foreignKeys int
	if err := db.QueryRowContext(ctx, "PRAGMA foreign_keys;").Scan(&foreignKeys); err != nil {
		t.Fatalf("query foreign_keys: %v", err)
	}
	if foreignKeys != 1 {
		t.Fatalf("foreign_keys = %d, want 1", foreignKeys)
	}

	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	oldTS := now.AddDate(0, 0, -16).Format(time.RFC3339) // older than 15 days
	newTS := now.AddDate(0, 0, -5).Format(time.RFC3339)  // within 15 days

	stmts := []struct {
		query string
		args  []any
	}{
		// Permanent rows: must survive retention sweep.
		{`INSERT INTO users (id, display_name, role, pin_hash) VALUES (?, ?, ?, ?)`, []any{"u_owner", "Owner", "owner", "argon2id$hash"}},
		{`INSERT INTO biometric_templates (id, user_id, kind, encrypted_blob) VALUES (?, ?, ?, ?)`, []any{"bt_1", "u_owner", "voice", []byte("enc-template")}},
		{`INSERT INTO credentials (id, user_id, provider, encrypted_blob) VALUES (?, ?, ?, ?)`, []any{"cred_1", "u_owner", "ticktick", []byte("enc-cred")}},

		// Conversations & messages: 1 old conversation (2 messages) + 1 new conversation (1 old message, 1 new message).
		{`INSERT INTO conversations (id, user_id, started_at, last_at, day) VALUES (?, ?, ?, ?, ?)`, []any{"conv_old", "u_owner", oldTS, oldTS, "2026-12-04"}},
		{`INSERT INTO conversations (id, user_id, started_at, last_at, day) VALUES (?, ?, ?, ?, ?)`, []any{"conv_new", "u_owner", newTS, newTS, "2026-12-15"}},
		{`INSERT INTO messages (id, conversation_id, role, content, created_at) VALUES (?, ?, ?, ?, ?)`, []any{"msg_old_1", "conv_old", "user", "hi", oldTS}},
		{`INSERT INTO messages (id, conversation_id, role, content, created_at) VALUES (?, ?, ?, ?, ?)`, []any{"msg_old_2", "conv_old", "assistant", "hello", oldTS}},
		{`INSERT INTO messages (id, conversation_id, role, content, created_at) VALUES (?, ?, ?, ?, ?)`, []any{"msg_mixed_old", "conv_new", "user", "old turn", oldTS}},
		{`INSERT INTO messages (id, conversation_id, role, content, created_at) VALUES (?, ?, ?, ?, ?)`, []any{"msg_new_1", "conv_new", "user", "recent turn", newTS}},

		// Tool audit: 1 old, 1 new.
		{`INSERT INTO tool_audit (id, user_id, tool, request_id, status, created_at) VALUES (?, ?, ?, ?, ?, ?)`, []any{"ta_old", "u_owner", "search.web", "req_1", "ok", oldTS}},
		{`INSERT INTO tool_audit (id, user_id, tool, request_id, status, created_at) VALUES (?, ?, ?, ?, ?, ?)`, []any{"ta_new", "u_owner", "search.web", "req_2", "ok", newTS}},

		// Usage events: 2 old, 1 new.
		{`INSERT INTO usage_events (id, user_id, model, input_tokens, output_tokens, latency_ms, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`, []any{"ue_old_1", "u_owner", "gemini-2.5-flash", 10, 20, 120, oldTS}},
		{`INSERT INTO usage_events (id, user_id, model, input_tokens, output_tokens, latency_ms, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`, []any{"ue_old_2", "u_owner", "gemini-2.5-flash", 15, 25, 140, oldTS}},
		{`INSERT INTO usage_events (id, user_id, model, input_tokens, output_tokens, latency_ms, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`, []any{"ue_new_1", "u_owner", "gemini-2.5-flash", 12, 18, 95, newTS}},
	}
	for _, s := range stmts {
		if _, err := db.ExecContext(ctx, s.query, s.args...); err != nil {
			t.Fatalf("seed failed (%s): %v", s.query, err)
		}
	}

	res, err := SweepRetention(ctx, db, now, DefaultRetentionDays)
	if err != nil {
		t.Fatalf("SweepRetention failed: %v", err)
	}

	if res.MessagesDeleted != 3 {
		t.Errorf("MessagesDeleted = %d, want 3", res.MessagesDeleted)
	}
	if res.ConversationsDeleted != 1 {
		t.Errorf("ConversationsDeleted = %d, want 1", res.ConversationsDeleted)
	}
	if res.ToolAuditDeleted != 1 {
		t.Errorf("ToolAuditDeleted = %d, want 1", res.ToolAuditDeleted)
	}
	if res.UsageEventsDeleted != 2 {
		t.Errorf("UsageEventsDeleted = %d, want 2", res.UsageEventsDeleted)
	}

	// Verify surviving rows.
	if got := countRows(t, db, "users"); got != 1 {
		t.Errorf("users count = %d, want 1", got)
	}
	if got := countRows(t, db, "biometric_templates"); got != 1 {
		t.Errorf("biometric_templates count = %d, want 1", got)
	}
	if got := countRows(t, db, "credentials"); got != 1 {
		t.Errorf("credentials count = %d, want 1", got)
	}
	if got := countRows(t, db, "conversations"); got != 1 {
		t.Errorf("conversations count = %d, want 1", got)
	}
	if got := countRows(t, db, "messages"); got != 1 {
		t.Errorf("messages count = %d, want 1", got)
	}
	if got := countRows(t, db, "tool_audit"); got != 1 {
		t.Errorf("tool_audit count = %d, want 1", got)
	}
	if got := countRows(t, db, "usage_events"); got != 1 {
		t.Errorf("usage_events count = %d, want 1", got)
	}

	// Verify retention_runs recorded exact counts.
	var msgDel, convDel, auditDel, usageDel int64
	if err := db.QueryRowContext(
		ctx,
		`SELECT messages_deleted, conversations_deleted, tool_audit_deleted, usage_events_deleted FROM retention_runs`,
	).Scan(&msgDel, &convDel, &auditDel, &usageDel); err != nil {
		t.Fatalf("query retention_runs: %v", err)
	}
	if msgDel != 3 || convDel != 1 || auditDel != 1 || usageDel != 2 {
		t.Fatalf("retention_runs recorded (%d,%d,%d,%d), want (3,1,1,2)", msgDel, convDel, auditDel, usageDel)
	}
}

func TestSweepRetentionTimestampFormats(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "flo_ts.sqlite")

	db, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer func() { _ = db.Close() }()

	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	// The sweep anchors cutoff to midnight UTC of today-retentionDays.
	cutoff := time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)

	// Newer than cutoff, but lexicographically smaller than "2026-12-05T00:00:00Z":
	// '.' (0x2E) < 'Z' (0x5A) in ASCII, and "07:30:00-05:00" (= 12:30:00Z) < "00:00:00Z".
	nanoAfterCutoff := cutoff.Add(500 * time.Millisecond).Format(time.RFC3339Nano) // 2026-12-05T00:00:00.5Z
	offsetAfterCutoff := "2026-12-05T07:30:00-05:00"                               // 2026-12-05T12:30:00Z

	// Older than cutoff:
	nanoBeforeCutoff := cutoff.Add(-500 * time.Millisecond).Format(time.RFC3339Nano) // 2026-12-04T23:59:59.5Z
	offsetBeforeCutoff := "2026-12-04T13:30:00+02:00"                                // 2026-12-04T11:30:00Z

	stmts := []struct {
		query string
		args  []any
	}{
		{`INSERT INTO users (id, display_name, role, pin_hash) VALUES (?, ?, ?, ?)`, []any{"u_owner", "Owner", "owner", "argon2id$hash"}},
		{`INSERT INTO conversations (id, user_id, started_at, last_at, day) VALUES (?, ?, ?, ?, ?)`, []any{"conv_keep", "u_owner", nanoAfterCutoff, offsetAfterCutoff, "2026-12-05"}},
		{`INSERT INTO messages (id, conversation_id, role, content, created_at) VALUES (?, ?, ?, ?, ?)`, []any{"msg_nano_keep", "conv_keep", "user", "keep nano", nanoAfterCutoff}},
		{`INSERT INTO messages (id, conversation_id, role, content, created_at) VALUES (?, ?, ?, ?, ?)`, []any{"msg_offset_keep", "conv_keep", "user", "keep offset", offsetAfterCutoff}},
		{`INSERT INTO messages (id, conversation_id, role, content, created_at) VALUES (?, ?, ?, ?, ?)`, []any{"msg_nano_del", "conv_keep", "user", "del nano", nanoBeforeCutoff}},
		{`INSERT INTO messages (id, conversation_id, role, content, created_at) VALUES (?, ?, ?, ?, ?)`, []any{"msg_offset_del", "conv_keep", "user", "del offset", offsetBeforeCutoff}},
		{`INSERT INTO tool_audit (id, user_id, tool, request_id, status, created_at) VALUES (?, ?, ?, ?, ?, ?)`, []any{"ta_nano_keep", "u_owner", "search.web", "req_1", "ok", nanoAfterCutoff}},
		{`INSERT INTO tool_audit (id, user_id, tool, request_id, status, created_at) VALUES (?, ?, ?, ?, ?, ?)`, []any{"ta_offset_del", "u_owner", "search.web", "req_2", "ok", offsetBeforeCutoff}},
		{`INSERT INTO usage_events (id, user_id, model, input_tokens, output_tokens, latency_ms, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`, []any{"ue_offset_keep", "u_owner", "gemini-2.5-flash", 10, 10, 50, offsetAfterCutoff}},
		{`INSERT INTO usage_events (id, user_id, model, input_tokens, output_tokens, latency_ms, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`, []any{"ue_nano_del", "u_owner", "gemini-2.5-flash", 10, 10, 50, nanoBeforeCutoff}},
	}
	for _, s := range stmts {
		if _, err := db.ExecContext(ctx, s.query, s.args...); err != nil {
			t.Fatalf("seed failed (%s): %v", s.query, err)
		}
	}

	res, err := SweepRetention(ctx, db, now, DefaultRetentionDays)
	if err != nil {
		t.Fatalf("SweepRetention failed: %v", err)
	}

	if res.MessagesDeleted != 2 {
		t.Errorf("MessagesDeleted = %d, want 2", res.MessagesDeleted)
	}
	if res.ConversationsDeleted != 0 {
		t.Errorf("ConversationsDeleted = %d, want 0", res.ConversationsDeleted)
	}
	if res.ToolAuditDeleted != 1 {
		t.Errorf("ToolAuditDeleted = %d, want 1", res.ToolAuditDeleted)
	}
	if res.UsageEventsDeleted != 1 {
		t.Errorf("UsageEventsDeleted = %d, want 1", res.UsageEventsDeleted)
	}

	// Verify exact surviving IDs.
	rows, err := db.QueryContext(ctx, `SELECT id FROM messages ORDER BY id`)
	if err != nil {
		t.Fatalf("query surviving messages: %v", err)
	}
	defer func() { _ = rows.Close() }()
	var surviving []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatalf("scan message id: %v", err)
		}
		surviving = append(surviving, id)
	}
	if got := strings.Join(surviving, ","); got != "msg_nano_keep,msg_offset_keep" {
		t.Fatalf("surviving messages = %q, want %q", got, "msg_nano_keep,msg_offset_keep")
	}
}

func TestRetentionBoundaryKeeps14DayDeletes16Day(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "retention.sqlite"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	oldTS := now.AddDate(0, 0, -16).Format(time.RFC3339Nano)
	keepTS := now.AddDate(0, 0, -14).Format(time.RFC3339Nano)
	if _, err := db.ExecContext(ctx, `INSERT INTO users (id, display_name, role, pin_hash) VALUES (?, ?, ?, ?)`, "u_owner", "Owner", "owner", "unused"); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO conversations (id, user_id, started_at, last_at, day) VALUES (?, ?, ?, ?, ?)`, "conv_1", "u_owner", keepTS, keepTS, "2026-12-06"); err != nil {
		t.Fatalf("seed conversation: %v", err)
	}
	for _, msg := range []struct{ id, ts string }{{"msg_16d", oldTS}, {"msg_14d", keepTS}} {
		if _, err := db.ExecContext(ctx, `INSERT INTO messages (id, conversation_id, role, content, created_at) VALUES (?, ?, ?, ?, ?)`, msg.id, "conv_1", "user", "text", msg.ts); err != nil {
			t.Fatalf("seed message %s: %v", msg.id, err)
		}
	}

	res, err := SweepRetention(ctx, db, now, DefaultRetentionDays)
	if err != nil {
		t.Fatalf("SweepRetention: %v", err)
	}
	if res.MessagesDeleted != 1 {
		t.Fatalf("MessagesDeleted = %d, want 1", res.MessagesDeleted)
	}
	var id string
	if err := db.QueryRowContext(ctx, `SELECT id FROM messages`).Scan(&id); err != nil {
		t.Fatalf("select surviving message: %v", err)
	}
	if id != "msg_14d" {
		t.Fatalf("surviving message = %q, want msg_14d", id)
	}
}
