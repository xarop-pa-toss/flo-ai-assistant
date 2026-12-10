package store

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

const DefaultRetentionDays = 15

const schemaSQL = `
CREATE TABLE IF NOT EXISTS users (
	id TEXT PRIMARY KEY,
	display_name TEXT NOT NULL,
	role TEXT NOT NULL,
	pin_hash TEXT NOT NULL,
	is_admin INTEGER NOT NULL DEFAULT 0,
	admin_pin_hash TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS sessions (
	id TEXT PRIMARY KEY,
	user_id TEXT REFERENCES users(id) ON DELETE CASCADE,
	device_id TEXT NOT NULL,
	mode TEXT NOT NULL,
	expires_at TEXT NOT NULL,
	authorized_at TEXT NOT NULL,
	created_at TEXT NOT NULL,
	admin_elevated_at TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS conversations (
	id TEXT PRIMARY KEY,
	user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	started_at TEXT NOT NULL,
	last_at TEXT NOT NULL,
	day TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS messages (
	id TEXT PRIMARY KEY,
	conversation_id TEXT NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
	role TEXT NOT NULL,
	content TEXT NOT NULL,
	created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS biometric_templates (
	id TEXT PRIMARY KEY,
	user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	kind TEXT NOT NULL,
	encrypted_blob BLOB NOT NULL
);

CREATE TABLE IF NOT EXISTS credentials (
	id TEXT PRIMARY KEY,
	user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	provider TEXT NOT NULL,
	encrypted_blob BLOB NOT NULL
);

CREATE TABLE IF NOT EXISTS tool_audit (
	id TEXT PRIMARY KEY,
	user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	tool TEXT NOT NULL,
	request_id TEXT NOT NULL,
	status TEXT NOT NULL,
	created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS usage_events (
	id TEXT PRIMARY KEY,
	user_id TEXT NOT NULL,
	model TEXT NOT NULL,
	input_tokens INTEGER NOT NULL,
	output_tokens INTEGER NOT NULL,
	latency_ms INTEGER NOT NULL,
	created_at TEXT NOT NULL,
	kind TEXT NOT NULL DEFAULT 'chat',
	tool TEXT,
	ok INTEGER NOT NULL DEFAULT 1,
	code TEXT
);

CREATE TABLE IF NOT EXISTS retention_runs (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	ran_at TEXT NOT NULL,
	cutoff_at TEXT NOT NULL,
	messages_deleted INTEGER NOT NULL,
	conversations_deleted INTEGER NOT NULL,
	tool_audit_deleted INTEGER NOT NULL,
	usage_events_deleted INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS todo_items (
	id TEXT PRIMARY KEY,
	user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	title TEXT NOT NULL,
	done INTEGER NOT NULL DEFAULT 0,
	created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS calendar_events (
	id TEXT PRIMARY KEY,
	user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	title TEXT NOT NULL,
	starts_at TEXT NOT NULL,
	ends_at TEXT NOT NULL,
	created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS settings (
	user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	key TEXT NOT NULL,
	value TEXT NOT NULL,
	PRIMARY KEY (user_id, key)
);

CREATE TABLE IF NOT EXISTS app_settings (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL,
	dtype TEXT NOT NULL,
	updated_by TEXT NOT NULL DEFAULT '',
	updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS provider_usage (
	id TEXT PRIMARY KEY,
	at TEXT NOT NULL,
	model TEXT NOT NULL,
	allowance REAL NOT NULL DEFAULT 0,
	cost_usd REAL NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS admin_audit (
	id              TEXT PRIMARY KEY,
	actor_user_id   TEXT NOT NULL,
	actor_device_id TEXT NOT NULL,
	action          TEXT NOT NULL,
	target_kind     TEXT NOT NULL,
	target_id       TEXT NOT NULL,
	outcome         TEXT NOT NULL,
	detail          TEXT NOT NULL DEFAULT '{}',
	request_id      TEXT NOT NULL,
	created_at      TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_admin_audit_created ON admin_audit(created_at);
CREATE INDEX IF NOT EXISTS idx_sessions_expires_at ON sessions(expires_at);
CREATE INDEX IF NOT EXISTS idx_sessions_user_device ON sessions(user_id, device_id, mode);
CREATE INDEX IF NOT EXISTS idx_messages_conversation_created ON messages(conversation_id, created_at);
CREATE INDEX IF NOT EXISTS idx_conversations_user_last ON conversations(user_id, last_at);
CREATE INDEX IF NOT EXISTS idx_todo_items_user_created ON todo_items(user_id, created_at);
CREATE INDEX IF NOT EXISTS idx_calendar_events_user_starts ON calendar_events(user_id, starts_at);
CREATE TABLE IF NOT EXISTS user_music_favourites (
	user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	source_id TEXT NOT NULL,
	created_at TEXT NOT NULL,
	PRIMARY KEY (user_id, source_id)
);
CREATE TABLE IF NOT EXISTS user_music_gain (
	user_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
	percent INTEGER NOT NULL,
	updated_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_credentials_user_provider ON credentials(user_id, provider);
CREATE INDEX IF NOT EXISTS idx_user_music_favourites_user ON user_music_favourites(user_id, created_at);
CREATE INDEX IF NOT EXISTS idx_provider_usage_at ON provider_usage(at);

-- One remote MCP authorization per user. Tokens are ciphertext; the data-key
-- holder above this layer encrypts and decrypts them.
CREATE TABLE IF NOT EXISTS mcp_grants (
	user_id       TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
	server_url    TEXT NOT NULL,
	client_id     TEXT NOT NULL,
	access_token  BLOB NOT NULL,
	refresh_token BLOB NOT NULL DEFAULT x'',
	token_expiry  TEXT NOT NULL,
	scope         TEXT NOT NULL DEFAULT '',
	last_error    TEXT NOT NULL DEFAULT '',
	created_at    TEXT NOT NULL,
	updated_at    TEXT NOT NULL
);

-- A consent flight in progress. The PKCE verifier is ciphertext too, and the
-- row is consumed exactly once by the callback.
CREATE TABLE IF NOT EXISTS mcp_pending (
	state        TEXT PRIMARY KEY,
	user_id      TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	server_url   TEXT NOT NULL,
	client_id    TEXT NOT NULL,
	redirect_uri TEXT NOT NULL,
	resource_url TEXT NOT NULL,
	verifier     BLOB NOT NULL,
	created_at   TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_mcp_pending_created ON mcp_pending(created_at);
`

// RetentionResult reports the counts deleted during a retention sweep.
type RetentionResult struct {
	RanAt                time.Time
	CutoffAt             time.Time
	MessagesDeleted      int64
	ConversationsDeleted int64
	ToolAuditDeleted     int64
	UsageEventsDeleted   int64
}

// Open opens (or creates) the SQLite database at dbPath, configures WAL mode,
// busy_timeout, and foreign_keys, and ensures the canonical schema exists.
func Open(ctx context.Context, dbPath string) (*sql.DB, error) {
	if dbPath != ":memory:" && !strings.HasPrefix(dbPath, "file:") {
		if dir := filepath.Dir(dbPath); dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return nil, fmt.Errorf("create db directory: %w", err)
			}
		}
	}

	dsn := dbPath
	if !strings.Contains(dsn, "?") {
		dsn += "?_journal_mode=WAL&_busy_timeout=5000&_foreign_keys=ON"
	}

	db, err := sql.Open("sqlite3", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)

	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}

	pragmas := []string{
		"PRAGMA journal_mode = WAL;",
		"PRAGMA busy_timeout = 5000;",
		"PRAGMA foreign_keys = ON;",
	}
	for _, p := range pragmas {
		if _, err := db.ExecContext(ctx, p); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("apply pragma %q: %w", p, err)
		}
	}

	if err := Migrate(ctx, db); err != nil {
		_ = db.Close()
		return nil, err
	}

	return db, nil
}

// Migrate creates the canonical Flo SQLite tables if they do not exist.
func Migrate(ctx context.Context, db *sql.DB) error {
	if err := migrateLegacySessions(ctx, db); err != nil {
		return err
	}
	if err := migrateUsageEvents(ctx, db); err != nil {
		return err
	}
	if err := migrateAppSettings(ctx, db); err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx, schemaSQL); err != nil {
		return fmt.Errorf("migrate schema: %w", err)
	}
	if err := migrateConversationDays(ctx, db); err != nil {
		return err
	}
	if err := migrateAdminColumns(ctx, db); err != nil {
		return err
	}
	return nil
}

// migrateConversationDays adds the per-day uniqueness key used by the
// conversation upsert. Existing databases backfill day from started_at; any
// legacy duplicate user/day rows keep their data but are moved to a synthetic
// day so the unique index can be created.
func migrateConversationDays(ctx context.Context, db *sql.DB) error {
	columns, err := tableColumns(ctx, db, "conversations")
	if err != nil {
		return err
	}
	if len(columns) == 0 {
		return nil
	}
	if !columns["day"] {
		if _, err := db.ExecContext(ctx, `ALTER TABLE conversations ADD COLUMN day TEXT NOT NULL DEFAULT ''`); err != nil {
			return fmt.Errorf("add conversations.day: %w", err)
		}
	}
	if _, err := db.ExecContext(ctx, `UPDATE conversations SET day = substr(started_at, 1, 10) WHERE day = ''`); err != nil {
		return fmt.Errorf("backfill conversations.day: %w", err)
	}
	if _, err := db.ExecContext(ctx, `
		UPDATE conversations SET day = day || '#' || id
		WHERE rowid NOT IN (SELECT MIN(rowid) FROM conversations GROUP BY user_id, day)`); err != nil {
		return fmt.Errorf("dedupe conversations.day: %w", err)
	}
	if _, err := db.ExecContext(ctx, `CREATE UNIQUE INDEX IF NOT EXISTS idx_conversations_user_day ON conversations(user_id, day)`); err != nil {
		return fmt.Errorf("create conversations user/day index: %w", err)
	}
	return nil
}

// migrateAppSettings creates the deployment-wide settings table and the local
// per-turn allowance records. Both statements are idempotent, so opening a
// database created before this phase adds the tables without touching rows.
func migrateAppSettings(ctx context.Context, db *sql.DB) error {
	statements := []string{
		`CREATE TABLE IF NOT EXISTS app_settings (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL,
	dtype TEXT NOT NULL DEFAULT 'string',
	updated_by TEXT NOT NULL DEFAULT '',
	updated_at TEXT NOT NULL DEFAULT ''
)`,
		`CREATE TABLE IF NOT EXISTS provider_usage (
	id TEXT PRIMARY KEY,
	at TEXT NOT NULL,
	model TEXT NOT NULL,
	allowance REAL NOT NULL DEFAULT 0,
	cost_usd REAL NOT NULL DEFAULT 0
)`,
		`CREATE INDEX IF NOT EXISTS idx_provider_usage_at ON provider_usage(at)`,
	}
	for _, stmt := range statements {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("migrate app settings: %w", err)
		}
	}
	return nil
}

// migrateAdminColumns adds the admin capability columns to an existing
// database. CREATE TABLE IF NOT EXISTS never alters a table, so every column
// added after the first release needs an explicit migrator. The whole set runs
// in one transaction because SQLite serializes writers and a half-added admin
// surface is worse than no admin surface. A missing table is skipped:
// schemaSQL creates the columns for fresh databases.
func migrateAdminColumns(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin admin migration: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	hasUsers, err := tableColumnsTx(ctx, tx, "users")
	if err != nil {
		return err
	}
	hasSessions, err := tableColumnsTx(ctx, tx, "sessions")
	if err != nil {
		return err
	}

	additions := []struct {
		table  string
		exists map[string]bool
		name   string
		ddl    string
	}{
		{"users", hasUsers, "is_admin", "is_admin INTEGER NOT NULL DEFAULT 0"},
		{"users", hasUsers, "admin_pin_hash", "admin_pin_hash TEXT NOT NULL DEFAULT ''"},
		{"sessions", hasSessions, "admin_elevated_at", "admin_elevated_at TEXT NOT NULL DEFAULT ''"},
	}
	for _, add := range additions {
		if len(add.exists) == 0 || add.exists[add.name] {
			continue
		}
		if _, err := tx.ExecContext(ctx, "ALTER TABLE "+add.table+" ADD COLUMN "+add.ddl); err != nil {
			return fmt.Errorf("add %s.%s: %w", add.table, add.name, err)
		}
	}

	// First upgrade: make the single owner row the admin. A household with
	// zero or several owners is left untouched rather than guessing. No admin
	// PIN is invented, so elevation stays impossible until one is set.
	if len(hasUsers) > 0 {
		var owners int
		if err := tx.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM users WHERE role = 'owner'`,
		).Scan(&owners); err != nil {
			return fmt.Errorf("count owners: %w", err)
		}
		if owners == 1 {
			if _, err := tx.ExecContext(ctx,
				`UPDATE users SET is_admin = 1
				 WHERE id = (SELECT id FROM users WHERE role = 'owner' ORDER BY id LIMIT 1)`,
			); err != nil {
				return fmt.Errorf("backfill is_admin: %w", err)
			}
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit admin migration: %w", err)
	}
	return nil
}

// tableColumnsTx is tableColumns for a transaction-scoped connection.
func tableColumnsTx(ctx context.Context, tx *sql.Tx, table string) (map[string]bool, error) {
	rows, err := tx.QueryContext(ctx, `PRAGMA table_info(`+table+`)`)
	if err != nil {
		return nil, fmt.Errorf("inspect %s schema: %w", table, err)
	}
	defer func() { _ = rows.Close() }()

	columns := make(map[string]bool)
	for rows.Next() {
		var (
			cid       int
			name      string
			ctype     string
			notnull   int
			dfltValue sql.NullString
			pk        int
		)
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dfltValue, &pk); err != nil {
			return nil, fmt.Errorf("scan %s schema: %w", table, err)
		}
		columns[name] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate %s schema: %w", table, err)
	}
	return columns, nil
}

// migrateUsageEvents upgrades the Phase 2 usage_events table in place. The
// Phase 8 columns are added with ALTER TABLE so existing rows keep their
// values. The legacy users(id) foreign key is then dropped: guest actors have
// no users row and are recorded with an empty user_id so household-vs-guest
// usage stays measurable. Members are still scoped by user_id in queries, and
// Flo never deletes users, so the old cascade was inert.
func migrateUsageEvents(ctx context.Context, db *sql.DB) error {
	columns, err := tableColumns(ctx, db, "usage_events")
	if err != nil {
		return err
	}
	if len(columns) == 0 {
		return nil
	}

	additions := []struct{ name, ddl string }{
		{"kind", "kind TEXT NOT NULL DEFAULT 'chat'"},
		{"tool", "tool TEXT"},
		{"ok", "ok INTEGER NOT NULL DEFAULT 1"},
		{"code", "code TEXT"},
	}
	for _, add := range additions {
		if columns[add.name] {
			continue
		}
		if _, err := db.ExecContext(ctx, "ALTER TABLE usage_events ADD COLUMN "+add.ddl); err != nil {
			return fmt.Errorf("add usage_events column %s: %w", add.name, err)
		}
	}

	hasForeignKey, err := tableHasForeignKey(ctx, db, "usage_events")
	if err != nil {
		return err
	}
	if !hasForeignKey {
		return nil
	}
	return rebuildUsageEvents(ctx, db)
}

// rebuildUsageEvents replaces usage_events with the foreign-key-free Phase 8
// shape, copying every row inside one transaction.
func rebuildUsageEvents(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin usage_events rebuild: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	statements := []string{
		`DROP TABLE IF EXISTS usage_events_rebuild`,
		`CREATE TABLE usage_events_rebuild (
	id TEXT PRIMARY KEY,
	user_id TEXT NOT NULL,
	model TEXT NOT NULL,
	input_tokens INTEGER NOT NULL,
	output_tokens INTEGER NOT NULL,
	latency_ms INTEGER NOT NULL,
	created_at TEXT NOT NULL,
	kind TEXT NOT NULL DEFAULT 'chat',
	tool TEXT,
	ok INTEGER NOT NULL DEFAULT 1,
	code TEXT
)`,
		`INSERT INTO usage_events_rebuild (id, user_id, model, input_tokens, output_tokens, latency_ms, created_at, kind, tool, ok, code)
	SELECT id, user_id, model, input_tokens, output_tokens, latency_ms, created_at, kind, tool, ok, code FROM usage_events`,
		`DROP TABLE usage_events`,
		`ALTER TABLE usage_events_rebuild RENAME TO usage_events`,
	}
	for _, stmt := range statements {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("rebuild usage_events: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit usage_events rebuild: %w", err)
	}
	return nil
}

// tableColumns reports which columns an existing table has. It returns an
// empty map when the table does not exist.
func tableColumns(ctx context.Context, db *sql.DB, table string) (map[string]bool, error) {
	rows, err := db.QueryContext(ctx, `PRAGMA table_info(`+table+`)`)
	if err != nil {
		return nil, fmt.Errorf("inspect %s schema: %w", table, err)
	}
	defer func() { _ = rows.Close() }()

	columns := make(map[string]bool)
	for rows.Next() {
		var (
			cid       int
			name      string
			ctype     string
			notnull   int
			dfltValue sql.NullString
			pk        int
		)
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dfltValue, &pk); err != nil {
			return nil, fmt.Errorf("scan %s schema: %w", table, err)
		}
		columns[name] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate %s schema: %w", table, err)
	}
	return columns, nil
}

// tableHasForeignKey reports whether an existing table declares any foreign key.
func tableHasForeignKey(ctx context.Context, db *sql.DB, table string) (bool, error) {
	rows, err := db.QueryContext(ctx, `PRAGMA foreign_key_list(`+table+`)`)
	if err != nil {
		return false, fmt.Errorf("inspect %s foreign keys: %w", table, err)
	}
	defer func() { _ = rows.Close() }()
	hasForeignKey := rows.Next()
	if err := rows.Err(); err != nil {
		return false, fmt.Errorf("iterate %s foreign keys: %w", table, err)
	}
	return hasForeignKey, nil
}

// migrateLegacySessions rebuilds the Phase 4 sessions table, whose user_id was
// NOT NULL and which lacked authorized_at/created_at. Sessions are ephemeral
// authorization state, so dropping them during the upgrade is safe: members
// simply re-authorize with their PIN.
func migrateLegacySessions(ctx context.Context, db *sql.DB) error {
	rows, err := db.QueryContext(ctx, `PRAGMA table_info(sessions)`)
	if err != nil {
		return fmt.Errorf("inspect sessions schema: %w", err)
	}
	type column struct {
		name    string
		notnull int
	}
	var columns []column
	for rows.Next() {
		var (
			cid       int
			name      string
			ctype     string
			notnull   int
			dfltValue sql.NullString
			pk        int
		)
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dfltValue, &pk); err != nil {
			_ = rows.Close()
			return fmt.Errorf("scan sessions schema: %w", err)
		}
		columns = append(columns, column{name: name, notnull: notnull})
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("close sessions schema rows: %w", err)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate sessions schema: %w", err)
	}
	if len(columns) == 0 {
		return nil
	}

	hasAuthorizedAt := false
	hasCreatedAt := false
	userIDNotNull := false
	for _, col := range columns {
		switch col.name {
		case "authorized_at":
			hasAuthorizedAt = true
		case "created_at":
			hasCreatedAt = true
		case "user_id":
			userIDNotNull = col.notnull == 1
		}
	}
	if hasAuthorizedAt && hasCreatedAt && !userIDNotNull {
		return nil
	}

	if _, err := db.ExecContext(ctx, `DROP TABLE sessions`); err != nil {
		return fmt.Errorf("drop legacy sessions table: %w", err)
	}
	return nil
}

// SweepRetention deletes conversation, message, tool_audit, and usage_events
// rows older than retentionDays (default 15) in a single transaction, leaving
// users, biometric_templates, and credentials untouched, and records one
// retention_runs audit row.
func SweepRetention(ctx context.Context, db *sql.DB, now time.Time, retentionDays int) (RetentionResult, error) {
	if retentionDays <= 0 {
		retentionDays = DefaultRetentionDays
	}

	ranAt := now.UTC().Truncate(time.Second)
	utc := ranAt
	cutoffAt := time.Date(utc.Year(), utc.Month(), utc.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, -retentionDays)
	ranAtStr := ranAt.Format(time.RFC3339)
	cutoffStr := cutoffAt.Format(time.RFC3339)

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return RetentionResult{}, fmt.Errorf("begin retention tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	resMsg, err := tx.ExecContext(
		ctx,
		`DELETE FROM messages WHERE julianday(created_at) < julianday(?) OR conversation_id IN (SELECT id FROM conversations WHERE julianday(last_at) < julianday(?))`,
		cutoffStr, cutoffStr,
	)
	if err != nil {
		return RetentionResult{}, fmt.Errorf("delete old messages: %w", err)
	}
	msgDeleted, err := resMsg.RowsAffected()
	if err != nil {
		return RetentionResult{}, fmt.Errorf("count deleted messages: %w", err)
	}

	resConv, err := tx.ExecContext(ctx, `DELETE FROM conversations WHERE julianday(last_at) < julianday(?)`, cutoffStr)
	if err != nil {
		return RetentionResult{}, fmt.Errorf("delete old conversations: %w", err)
	}
	convDeleted, err := resConv.RowsAffected()
	if err != nil {
		return RetentionResult{}, fmt.Errorf("count deleted conversations: %w", err)
	}

	resAudit, err := tx.ExecContext(ctx, `DELETE FROM tool_audit WHERE julianday(created_at) < julianday(?)`, cutoffStr)
	if err != nil {
		return RetentionResult{}, fmt.Errorf("delete old tool_audit: %w", err)
	}
	auditDeleted, err := resAudit.RowsAffected()
	if err != nil {
		return RetentionResult{}, fmt.Errorf("count deleted tool_audit: %w", err)
	}

	resUsage, err := tx.ExecContext(ctx, `DELETE FROM usage_events WHERE julianday(created_at) < julianday(?)`, cutoffStr)
	if err != nil {
		return RetentionResult{}, fmt.Errorf("delete old usage_events: %w", err)
	}
	usageDeleted, err := resUsage.RowsAffected()
	if err != nil {
		return RetentionResult{}, fmt.Errorf("count deleted usage_events: %w", err)
	}

	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO retention_runs (ran_at, cutoff_at, messages_deleted, conversations_deleted, tool_audit_deleted, usage_events_deleted)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		ranAtStr, cutoffStr, msgDeleted, convDeleted, auditDeleted, usageDeleted,
	); err != nil {
		return RetentionResult{}, fmt.Errorf("insert retention_runs: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return RetentionResult{}, fmt.Errorf("commit retention tx: %w", err)
	}

	return RetentionResult{
		RanAt:                ranAt,
		CutoffAt:             cutoffAt,
		MessagesDeleted:      msgDeleted,
		ConversationsDeleted: convDeleted,
		ToolAuditDeleted:     auditDeleted,
		UsageEventsDeleted:   usageDeleted,
	}, nil
}
