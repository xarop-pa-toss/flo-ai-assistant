package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// CreateUser inserts a household account. The caller owns PIN hashing.
func (s *Store) CreateUser(ctx context.Context, u User) error {
	if u.ID == "" || u.DisplayName == "" || u.Role == "" || u.PINHash == "" {
		return errors.New("store: user requires id, display name, role, and pin hash")
	}
	if _, err := s.db.ExecContext(
		ctx,
		`INSERT INTO users (id, display_name, role, pin_hash) VALUES (?, ?, ?, ?)`,
		u.ID, u.DisplayName, u.Role, u.PINHash,
	); err != nil {
		return fmt.Errorf("insert user: %w", err)
	}
	return nil
}

// UserByID loads one account.
func (s *Store) UserByID(ctx context.Context, id string) (User, error) {
	var u User
	err := s.db.QueryRowContext(
		ctx,
		`SELECT id, display_name, role, pin_hash FROM users WHERE id = ?`,
		id,
	).Scan(&u.ID, &u.DisplayName, &u.Role, &u.PINHash)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, fmt.Errorf("select user: %w", err)
	}
	return u, nil
}

// ListUsers returns every account ordered by display name. PIN hashes are
// included for the auth layer; HTTP callers must never serialize this type.
func (s *Store) ListUsers(ctx context.Context) ([]User, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, display_name, role, pin_hash FROM users ORDER BY display_name`)
	if err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var users []User
	for rows.Next() {
		var u User
		if err := rows.Scan(&u.ID, &u.DisplayName, &u.Role, &u.PINHash); err != nil {
			return nil, fmt.Errorf("scan user: %w", err)
		}
		users = append(users, u)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate users: %w", err)
	}
	return users, nil
}

// CountUsers reports how many accounts exist.
func (s *Store) CountUsers(ctx context.Context) (int, error) {
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&n); err != nil {
		return 0, fmt.Errorf("count users: %w", err)
	}
	return n, nil
}
