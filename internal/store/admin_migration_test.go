package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

func assertColumn(t *testing.T, db *sql.DB, table, column string) {
	t.Helper()
	columns, err := tableColumns(context.Background(), db, table)
	if err != nil {
		t.Fatalf("columns(%s): %v", table, err)
	}
	if !columns[column] {
		t.Fatalf("%s missing column %s (have %v)", table, column, columns)
	}
}

func TestMigrateAddsAdminColumnsAndBackfillsSingleOwner(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "legacy.sqlite")

	legacy, err := sql.Open("sqlite3", dbPath)
	if err != nil {
		t.Fatalf("open legacy: %v", err)
	}
	if _, err := legacy.ExecContext(ctx, `
		CREATE TABLE users (
			id TEXT PRIMARY KEY,
			display_name TEXT NOT NULL,
			role TEXT NOT NULL,
			pin_hash TEXT NOT NULL
		);
		INSERT INTO users (id, display_name, role, pin_hash) VALUES
			('u_owner', 'Owner', 'owner', 'argon2id$owner'),
			('u_wife', 'Wife', 'wife', 'argon2id$wife');
	`); err != nil {
		_ = legacy.Close()
		t.Fatalf("seed legacy schema: %v", err)
	}
	if err := legacy.Close(); err != nil {
		t.Fatalf("close legacy: %v", err)
	}

	db, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open upgrade: %v", err)
	}
	defer func() { _ = db.Close() }()

	for _, column := range []string{"is_admin", "admin_pin_hash"} {
		assertColumn(t, db, "users", column)
	}
	assertColumn(t, db, "sessions", "admin_elevated_at")

	var ownerAdmin, wifeAdmin int
	var ownerPIN string
	if err := db.QueryRowContext(ctx, `SELECT is_admin, admin_pin_hash FROM users WHERE id = 'u_owner'`).Scan(&ownerAdmin, &ownerPIN); err != nil {
		t.Fatalf("read owner: %v", err)
	}
	if err := db.QueryRowContext(ctx, `SELECT is_admin FROM users WHERE id = 'u_wife'`).Scan(&wifeAdmin); err != nil {
		t.Fatalf("read wife: %v", err)
	}
	if ownerAdmin != 1 || wifeAdmin != 0 {
		t.Errorf("is_admin owner/wife = %d/%d, want 1/0", ownerAdmin, wifeAdmin)
	}
	if ownerPIN != "" {
		t.Errorf("admin_pin_hash = %q, want empty (no invented PIN)", ownerPIN)
	}
	if count := countRows(t, db, "users"); count != 2 {
		t.Errorf("users after migration = %d, want 2", count)
	}

	// Second run is a no-op: no duplicate columns, no reset rows.
	if err := Migrate(ctx, db); err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
	if err := db.QueryRowContext(ctx, `SELECT is_admin FROM users WHERE id = 'u_owner'`).Scan(&ownerAdmin); err != nil {
		t.Fatalf("read owner after second migrate: %v", err)
	}
	if ownerAdmin != 1 {
		t.Errorf("is_admin after second migrate = %d, want 1", ownerAdmin)
	}
	if count := countRows(t, db, "users"); count != 2 {
		t.Errorf("users after second migrate = %d, want 2", count)
	}
}

func TestMigrateLeavesMultipleOwnersUnpromoted(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "two-owners.sqlite")

	legacy, err := sql.Open("sqlite3", dbPath)
	if err != nil {
		t.Fatalf("open legacy: %v", err)
	}
	if _, err := legacy.ExecContext(ctx, `
		CREATE TABLE users (
			id TEXT PRIMARY KEY,
			display_name TEXT NOT NULL,
			role TEXT NOT NULL,
			pin_hash TEXT NOT NULL
		);
		INSERT INTO users (id, display_name, role, pin_hash) VALUES
			('u_one', 'One', 'owner', 'argon2id$one'),
			('u_two', 'Two', 'owner', 'argon2id$two');
	`); err != nil {
		_ = legacy.Close()
		t.Fatalf("seed legacy schema: %v", err)
	}
	if err := legacy.Close(); err != nil {
		t.Fatalf("close legacy: %v", err)
	}

	db, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open upgrade: %v", err)
	}
	defer func() { _ = db.Close() }()

	var admins int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE is_admin = 1`).Scan(&admins); err != nil {
		t.Fatalf("count admins: %v", err)
	}
	if admins != 0 {
		t.Errorf("admins = %d, want 0 when the owner row is ambiguous", admins)
	}
}

func TestMigrateFreshDatabaseCreatesAdminTables(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "fresh.sqlite"))
	if err != nil {
		t.Fatalf("Open fresh: %v", err)
	}
	defer func() { _ = db.Close() }()

	if err := Migrate(ctx, db); err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
	for _, column := range []string{"is_admin", "admin_pin_hash"} {
		assertColumn(t, db, "users", column)
	}
	assertColumn(t, db, "sessions", "admin_elevated_at")
	assertColumn(t, db, "app_settings", "value")
	assertColumn(t, db, "admin_audit", "request_id")
	if count := countRows(t, db, "admin_audit"); count != 0 {
		t.Errorf("admin_audit rows = %d, want 0", count)
	}
}
