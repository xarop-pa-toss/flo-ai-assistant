package store

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"time"
)

// ErrNotFound is returned when a requested row does not exist.
var ErrNotFound = errors.New("store: not found")

// Store is a thin repository over the single Flo SQLite database. It keeps the
// SetMaxOpenConns(1) connection semantics of the underlying *sql.DB.
type Store struct {
	db *sql.DB
}

// New wraps db in a Store.
func New(db *sql.DB) *Store {
	return &Store{db: db}
}

// DB exposes the underlying handle for retention sweeps and schema tests.
func (s *Store) DB() *sql.DB {
	return s.db
}

// User is a Flo-local household account.
type User struct {
	ID          string
	DisplayName string
	Role        string
	PINHash     string
	// Admin grants the admin-console capability. It is a capability, not a
	// role: role switches in the auth and tool layers must keep working.
	Admin bool
	// AdminPINHash is a separate secret from PINHash. Empty means the account
	// has no admin PIN, so elevation is impossible (fail closed).
	AdminPINHash string
}

// Session is a persisted authorization row. UserID is empty for guests.
type Session struct {
	ID           string
	UserID       string
	Role         string
	DeviceID     string
	Mode         string
	ExpiresAt    time.Time
	AuthorizedAt time.Time
	CreatedAt    time.Time
	// ElevatedAt is when the owner last re-entered their PIN to unlock the
	// settings panel. Zero means the session is not elevated.
	ElevatedAt time.Time
	// AdminElevatedAt is the admin-console elevation timestamp. It shares the
	// same column as ElevatedAt because there is one unlock and one TTL, but it
	// is carried separately so AllowsAdmin never depends on role alone.
	AdminElevatedAt time.Time
	// Admin mirrors users.is_admin for the session's account. Guests have no
	// users row, so it stays false by construction.
	Admin bool
}

// Conversation is a per-user history container.
type Conversation struct {
	ID        string
	UserID    string
	StartedAt time.Time
	LastAt    time.Time
}

// Message is one persisted conversation turn.
type Message struct {
	ID             string
	ConversationID string
	Role           string
	Content        string
	CreatedAt      time.Time
}

// randomRead is a seam so tests can force an entropy failure.
var randomRead = rand.Read

// newID returns a prefixed random identifier or an error. It never falls back
// to a predictable constant: an entropy failure must fail closed.
func newID(prefix string) (string, error) {
	var b [16]byte
	if _, err := randomRead(b[:]); err != nil {
		return "", fmt.Errorf("generate %s id: %w", prefix, err)
	}
	return prefix + "_" + hex.EncodeToString(b[:]), nil
}

func formatTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339Nano)
}

func parseTime(raw string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		// Tolerate rows written by older phases in plain RFC3339 form.
		t, err = time.Parse(time.RFC3339, raw)
	}
	if err != nil {
		return time.Time{}, fmt.Errorf("parse timestamp %q: %w", raw, err)
	}
	return t, nil
}
