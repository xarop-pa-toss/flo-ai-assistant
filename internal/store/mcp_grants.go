package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// MCPGrant is one user's persisted OAuth authorization for one MCP server.
// AccessToken and RefreshToken are ciphertext; callers must decrypt with
// auth.Decrypt and must never log or serialize them.
type MCPGrant struct {
	Server        string
	UserID        string
	ClientID      string
	RedirectURI   string
	Scope         string
	Resource      string
	TokenEndpoint string
	AccessToken   []byte
	RefreshToken  []byte
	ExpiresAt     time.Time
	NeedsAuth     bool
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// MCPClient is the dynamic client registration for one server. Reusing it
// keeps Flo from spending the server's registration budget on every connect.
type MCPClient struct {
	Server      string
	ClientID    string
	RedirectURI string
	CreatedAt   time.Time
}

// MCPGrant returns the grant for server/user. ErrNotFound means the actor has
// never connected that server.
func (s *Store) MCPGrant(ctx context.Context, server, userID string) (MCPGrant, error) {
	var (
		grant     MCPGrant
		expires   string
		createdAt string
		updatedAt string
	)
	err := s.db.QueryRowContext(ctx, `
		SELECT server, user_id, client_id, redirect_uri, scope, resource,
		       token_endpoint, access_token, refresh_token, expires_at,
		       needs_auth, created_at, updated_at
		FROM mcp_grants WHERE server = ? AND user_id = ?`, server, userID).Scan(
		&grant.Server, &grant.UserID, &grant.ClientID, &grant.RedirectURI,
		&grant.Scope, &grant.Resource, &grant.TokenEndpoint,
		&grant.AccessToken, &grant.RefreshToken, &expires,
		&grant.NeedsAuth, &createdAt, &updatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return MCPGrant{}, ErrNotFound
	}
	if err != nil {
		return MCPGrant{}, fmt.Errorf("get mcp grant: %w", err)
	}
	grant.ExpiresAt, _ = parseTime(expires)
	grant.CreatedAt, _ = parseTime(createdAt)
	grant.UpdatedAt, _ = parseTime(updatedAt)
	return grant, nil
}

// SaveMCPGrant inserts or replaces a grant, preserving created_at.
func (s *Store) SaveMCPGrant(ctx context.Context, grant MCPGrant) error {
	if grant.Server == "" || grant.UserID == "" {
		return errors.New("store: mcp grant requires server and user")
	}
	now := formatTime(time.Now().UTC())
	createdAt := now
	if !grant.CreatedAt.IsZero() {
		createdAt = formatTime(grant.CreatedAt.UTC())
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO mcp_grants (
			server, user_id, client_id, redirect_uri, scope, resource,
			token_endpoint, access_token, refresh_token, expires_at,
			needs_auth, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(server, user_id) DO UPDATE SET
			client_id = excluded.client_id,
			redirect_uri = excluded.redirect_uri,
			scope = excluded.scope,
			resource = excluded.resource,
			token_endpoint = excluded.token_endpoint,
			access_token = excluded.access_token,
			refresh_token = excluded.refresh_token,
			expires_at = excluded.expires_at,
			needs_auth = excluded.needs_auth,
			updated_at = excluded.updated_at`,
		grant.Server, grant.UserID, grant.ClientID, grant.RedirectURI,
		grant.Scope, grant.Resource, grant.TokenEndpoint,
		grant.AccessToken, grant.RefreshToken, formatTime(grant.ExpiresAt.UTC()),
		grant.NeedsAuth, createdAt, now,
	)
	if err != nil {
		return fmt.Errorf("save mcp grant: %w", err)
	}
	return nil
}

// DeleteMCPGrant removes a grant. A missing row is not an error: disconnect is
// idempotent.
func (s *Store) DeleteMCPGrant(ctx context.Context, server, userID string) error {
	if _, err := s.db.ExecContext(ctx,
		`DELETE FROM mcp_grants WHERE server = ? AND user_id = ?`, server, userID); err != nil {
		return fmt.Errorf("delete mcp grant: %w", err)
	}
	return nil
}

// MCPClient returns the cached dynamic registration for one server.
func (s *Store) MCPClient(ctx context.Context, server string) (MCPClient, error) {
	var (
		client    MCPClient
		createdAt string
	)
	err := s.db.QueryRowContext(ctx,
		`SELECT server, client_id, redirect_uri, created_at FROM mcp_clients WHERE server = ?`, server,
	).Scan(&client.Server, &client.ClientID, &client.RedirectURI, &createdAt)
	if errors.Is(err, sql.ErrNoRows) {
		return MCPClient{}, ErrNotFound
	}
	if err != nil {
		return MCPClient{}, fmt.Errorf("get mcp client: %w", err)
	}
	client.CreatedAt, _ = parseTime(createdAt)
	return client, nil
}

// SaveMCPClient caches a dynamic registration. A different redirect URI (a new
// deployment URL) replaces the row.
func (s *Store) SaveMCPClient(ctx context.Context, client MCPClient) error {
	if client.Server == "" || client.ClientID == "" {
		return errors.New("store: mcp client requires server and client id")
	}
	now := formatTime(time.Now().UTC())
	createdAt := now
	if !client.CreatedAt.IsZero() {
		createdAt = formatTime(client.CreatedAt.UTC())
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO mcp_clients (server, client_id, redirect_uri, created_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(server) DO UPDATE SET
			client_id = excluded.client_id,
			redirect_uri = excluded.redirect_uri`,
		client.Server, client.ClientID, client.RedirectURI, createdAt)
	if err != nil {
		return fmt.Errorf("save mcp client: %w", err)
	}
	return nil
}
