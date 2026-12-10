package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// MCPGrant is one user's persisted authorization for a remote MCP server.
// AccessToken and RefreshToken are ciphertext: encryption happens above this
// layer so the store never sees a bearer token.
type MCPGrant struct {
	UserID       string
	ServerURL    string
	ClientID     string
	AccessToken  []byte
	RefreshToken []byte
	TokenExpiry  time.Time
	Scope        string
	// LastError carries the operator-visible reconnect reason from the most
	// recent failed refresh. It never holds a token or a verifier.
	LastError string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// MCPPending is a consent flight waiting for its callback. Verifier is the
// encrypted PKCE verifier for the authorizing user.
type MCPPending struct {
	State       string
	UserID      string
	ServerURL   string
	ClientID    string
	RedirectURI string
	ResourceURL string
	Verifier    []byte
	CreatedAt   time.Time
}

// SaveMCPGrant upserts the grant for its user. The single grant per user is a
// deliberate product constraint: linking one household account is the scope
// the design agreed; a second link replaces it.
func (s *Store) SaveMCPGrant(ctx context.Context, grant MCPGrant) error {
	if strings.TrimSpace(grant.UserID) == "" {
		return errors.New("store: mcp grant requires user id")
	}
	if strings.TrimSpace(grant.ServerURL) == "" || strings.TrimSpace(grant.ClientID) == "" {
		return errors.New("store: mcp grant requires server url and client id")
	}
	if len(grant.AccessToken) == 0 {
		return errors.New("store: mcp grant requires an access token")
	}
	// A missing refresh token is legitimate (the server only issues one with
	// offline_access); the column is NOT NULL, so persist it as an empty blob
	// rather than a NULL that SQLite rejects.
	if grant.RefreshToken == nil {
		grant.RefreshToken = []byte{}
	}
	if grant.CreatedAt.IsZero() {
		grant.CreatedAt = time.Now().UTC()
	}
	if grant.UpdatedAt.IsZero() {
		grant.UpdatedAt = grant.CreatedAt
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO mcp_grants (user_id, server_url, client_id, access_token, refresh_token,
			token_expiry, scope, last_error, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(user_id) DO UPDATE SET
			server_url = excluded.server_url,
			client_id = excluded.client_id,
			access_token = excluded.access_token,
			refresh_token = excluded.refresh_token,
			token_expiry = excluded.token_expiry,
			scope = excluded.scope,
			last_error = excluded.last_error,
			updated_at = excluded.updated_at`,
		grant.UserID, grant.ServerURL, grant.ClientID, grant.AccessToken, grant.RefreshToken,
		formatTime(grant.TokenExpiry), grant.Scope, grant.LastError,
		formatTime(grant.CreatedAt), formatTime(grant.UpdatedAt),
	)
	if err != nil {
		return fmt.Errorf("save mcp grant: %w", err)
	}
	return nil
}

// MCPGrant returns the user's grant, or ErrNotFound when the user never
// connected the server.
func (s *Store) MCPGrant(ctx context.Context, userID string) (MCPGrant, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return MCPGrant{}, ErrNotFound
	}
	var (
		grant                    MCPGrant
		expiry, created, updated string
	)
	err := s.db.QueryRowContext(ctx, `
		SELECT user_id, server_url, client_id, access_token, refresh_token,
			token_expiry, scope, last_error, created_at, updated_at
		FROM mcp_grants WHERE user_id = ?`, userID,
	).Scan(&grant.UserID, &grant.ServerURL, &grant.ClientID, &grant.AccessToken, &grant.RefreshToken,
		&expiry, &grant.Scope, &grant.LastError, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return MCPGrant{}, ErrNotFound
	}
	if err != nil {
		return MCPGrant{}, fmt.Errorf("read mcp grant: %w", err)
	}
	if grant.TokenExpiry, err = parseTime(expiry); err != nil {
		return MCPGrant{}, fmt.Errorf("read mcp grant expiry: %w", err)
	}
	if grant.CreatedAt, err = parseTime(created); err != nil {
		return MCPGrant{}, fmt.Errorf("read mcp grant created_at: %w", err)
	}
	if grant.UpdatedAt, err = parseTime(updated); err != nil {
		return MCPGrant{}, fmt.Errorf("read mcp grant updated_at: %w", err)
	}
	return grant, nil
}

// DeleteMCPGrant removes the user's grant. Deleting a missing grant succeeds so
// disconnect stays idempotent.
func (s *Store) DeleteMCPGrant(ctx context.Context, userID string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM mcp_grants WHERE user_id = ?`, strings.TrimSpace(userID)); err != nil {
		return fmt.Errorf("delete mcp grant: %w", err)
	}
	return nil
}

// SaveMCPPending records a consent flight. A new connect for the same user
// discards any earlier unfinished flight, so a stale browser tab cannot
// complete a second grant.
func (s *Store) SaveMCPPending(ctx context.Context, pending MCPPending) error {
	if strings.TrimSpace(pending.State) == "" || strings.TrimSpace(pending.UserID) == "" {
		return errors.New("store: mcp pending requires state and user id")
	}
	if pending.CreatedAt.IsZero() {
		pending.CreatedAt = time.Now().UTC()
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin mcp pending tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM mcp_pending WHERE user_id = ?`, pending.UserID); err != nil {
		return fmt.Errorf("replace mcp pending: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO mcp_pending (state, user_id, server_url, client_id, redirect_uri,
			resource_url, verifier, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		pending.State, pending.UserID, pending.ServerURL, pending.ClientID,
		pending.RedirectURI, pending.ResourceURL, pending.Verifier, formatTime(pending.CreatedAt),
	); err != nil {
		return fmt.Errorf("insert mcp pending: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit mcp pending: %w", err)
	}
	return nil
}

// TakeMCPPending consumes the flight for state and returns it. The row is
// deleted in the same statement, so a callback can never be replayed.
func (s *Store) TakeMCPPending(ctx context.Context, state string) (MCPPending, error) {
	state = strings.TrimSpace(state)
	if state == "" {
		return MCPPending{}, ErrNotFound
	}
	var (
		pending MCPPending
		created string
	)
	err := s.db.QueryRowContext(ctx, `
		DELETE FROM mcp_pending WHERE state = ?
		RETURNING state, user_id, server_url, client_id, redirect_uri, resource_url, verifier, created_at`,
		state,
	).Scan(&pending.State, &pending.UserID, &pending.ServerURL, &pending.ClientID,
		&pending.RedirectURI, &pending.ResourceURL, &pending.Verifier, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return MCPPending{}, ErrNotFound
	}
	if err != nil {
		return MCPPending{}, fmt.Errorf("take mcp pending: %w", err)
	}
	if pending.CreatedAt, err = parseTime(created); err != nil {
		return MCPPending{}, fmt.Errorf("read mcp pending created_at: %w", err)
	}
	return pending, nil
}

// PruneMCPPending drops flights older than cutoff, so abandoned consent pages
// do not accumulate.
func (s *Store) PruneMCPPending(ctx context.Context, cutoff time.Time) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM mcp_pending WHERE created_at < ?`, formatTime(cutoff)); err != nil {
		return fmt.Errorf("prune mcp pending: %w", err)
	}
	return nil
}
