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
		`SELECT id, display_name, role, pin_hash, is_admin, admin_pin_hash
		 FROM users WHERE id = ?`,
		id,
	).Scan(&u.ID, &u.DisplayName, &u.Role, &u.PINHash, &u.Admin, &u.AdminPINHash)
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
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, display_name, role, pin_hash, is_admin, admin_pin_hash
		 FROM users ORDER BY display_name`)
	if err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var users []User
	for rows.Next() {
		var u User
		if err := rows.Scan(&u.ID, &u.DisplayName, &u.Role, &u.PINHash, &u.Admin, &u.AdminPINHash); err != nil {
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

// AdminCount reports how many accounts hold the admin capability.
func (s *Store) AdminCount(ctx context.Context) (int, error) {
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE is_admin = 1`).Scan(&n); err != nil {
		return 0, fmt.Errorf("count admins: %w", err)
	}
	return n, nil
}

// SetUserAdmin grants or revokes the admin capability.
func (s *Store) SetUserAdmin(ctx context.Context, id string, admin bool) error {
	res, err := s.db.ExecContext(ctx, `UPDATE users SET is_admin = ? WHERE id = ?`, admin, id)
	if err != nil {
		return fmt.Errorf("set user admin: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("count updated users: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetAdminPINHash stores a freshly hashed admin PIN. It never stores a PIN.
func (s *Store) SetAdminPINHash(ctx context.Context, id, hash string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE users SET admin_pin_hash = ? WHERE id = ?`, hash, id)
	if err != nil {
		return fmt.Errorf("set admin pin: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("count updated users: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}
