package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// SetCredential replaces the encrypted credential for userID/provider. The
// plaintext never reaches this layer; callers pass ciphertext from auth.Encrypt.
func (s *Store) SetCredential(ctx context.Context, userID, provider string, encrypted []byte) error {
	userID = strings.TrimSpace(userID)
	provider = strings.TrimSpace(provider)
	if userID == "" || provider == "" {
		return errors.New("store: credential requires user id and provider")
	}
	if len(encrypted) == 0 {
		return errors.New("store: credential requires ciphertext")
	}
	id, err := newID("cred")
	if err != nil {
		return fmt.Errorf("credential id: %w", err)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin credential tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM credentials WHERE user_id = ? AND provider = ?`,
		userID, provider,
	); err != nil {
		return fmt.Errorf("replace credential: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO credentials (id, user_id, provider, encrypted_blob) VALUES (?, ?, ?, ?)`,
		id, userID, provider, encrypted,
	); err != nil {
		return fmt.Errorf("insert credential: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit credential: %w", err)
	}
	return nil
}

// GetCredential returns the newest ciphertext for userID/provider.
func (s *Store) GetCredential(ctx context.Context, userID, provider string) ([]byte, error) {
	userID = strings.TrimSpace(userID)
	provider = strings.TrimSpace(provider)
	if userID == "" || provider == "" {
		return nil, ErrNotFound
	}
	var blob []byte
	err := s.db.QueryRowContext(ctx,
		`SELECT encrypted_blob FROM credentials WHERE user_id = ? AND provider = ? ORDER BY rowid DESC LIMIT 1`,
		userID, provider,
	).Scan(&blob)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get credential: %w", err)
	}
	return blob, nil
}

// DeleteCredential removes a stored credential.
func (s *Store) DeleteCredential(ctx context.Context, userID, provider string) error {
	if _, err := s.db.ExecContext(ctx,
		`DELETE FROM credentials WHERE user_id = ? AND provider = ?`,
		userID, provider,
	); err != nil {
		return fmt.Errorf("delete credential: %w", err)
	}
	return nil
}
