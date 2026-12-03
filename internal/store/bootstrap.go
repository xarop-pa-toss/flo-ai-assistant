package store

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
)

// BootstrapUser describes one account seeded on first run.
type BootstrapUser struct {
	ID          string
	DisplayName string
	Role        string
	PIN         string
}

// BootstrapUsers creates the supplied accounts only when the users table is
// empty. It never logs or returns PINs. An empty result with no error means the
// database already had users (or no bootstrap accounts were supplied).
func BootstrapUsers(ctx context.Context, s *Store, users []BootstrapUser) ([]User, error) {
	count, err := s.CountUsers(ctx)
	if err != nil {
		return nil, err
	}
	if count > 0 {
		return nil, nil
	}

	created := make([]User, 0, len(users))

	// Provision the whole identity set atomically: a mid-way failure must not
	// leave a half-created household that the next boot cannot reason about.
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("bootstrap: begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var txCount int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&txCount); err != nil {
		return nil, fmt.Errorf("bootstrap: count users: %w", err)
	}
	if txCount > 0 {
		return nil, nil
	}

	for _, candidate := range users {
		if err := validateBootstrapUser(candidate); err != nil {
			return nil, err
		}
		if err := auth.ValidatePIN(candidate.PIN); err != nil {
			return nil, fmt.Errorf("bootstrap user %s: %w", candidate.ID, err)
		}
		hash, err := auth.HashPIN(candidate.PIN)
		if err != nil {
			return nil, fmt.Errorf("bootstrap user %s: %w", candidate.ID, err)
		}
		u := User{
			ID:          candidate.ID,
			DisplayName: candidate.DisplayName,
			Role:        candidate.Role,
			PINHash:     hash,
		}
		if err := validateUserRow(u); err != nil {
			return nil, fmt.Errorf("bootstrap user %s: %w", candidate.ID, err)
		}
		if _, err := tx.ExecContext(
			ctx,
			`INSERT INTO users (id, display_name, role, pin_hash) VALUES (?, ?, ?, ?)`,
			u.ID, u.DisplayName, u.Role, u.PINHash,
		); err != nil {
			return nil, fmt.Errorf("bootstrap user %s: %w", candidate.ID, err)
		}
		created = append(created, u)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("bootstrap: commit tx: %w", err)
	}
	for _, u := range created {
		log.Printf("bootstrap: created user id=%s role=%s", u.ID, u.Role)
	}
	return created, nil
}

// validateBootstrapUser applies the identity rules of CreateUser before
// anything is hashed or inserted, so an empty display name or an unknown role
// from the environment fails startup instead of persisting an unusable account.
// Messages name the field and the user id, never the PIN.
func validateBootstrapUser(candidate BootstrapUser) error {
	id := strings.TrimSpace(candidate.ID)
	if id == "" {
		return fmt.Errorf("bootstrap: every user requires a non-empty id (role %q)", candidate.Role)
	}
	if strings.TrimSpace(candidate.DisplayName) == "" {
		return fmt.Errorf("bootstrap user %s: display name is required", id)
	}
	switch candidate.Role {
	case auth.RoleOwner, auth.RoleWife, auth.RoleGuest:
	default:
		return fmt.Errorf("bootstrap user %s: role %q is not one of %s, %s, %s", id, candidate.Role, auth.RoleOwner, auth.RoleWife, auth.RoleGuest)
	}
	if strings.TrimSpace(candidate.PIN) == "" {
		return fmt.Errorf("bootstrap user %s: pin is required", id)
	}
	return nil
}

// validateUserRow mirrors the row-level check in CreateUser so bootstrap rows
// obey the same contract. CreateUser keeps its own inline copy; unifying the
// two would require changing users.go.
func validateUserRow(u User) error {
	if u.ID == "" || u.DisplayName == "" || u.Role == "" || u.PINHash == "" {
		return errors.New("user requires id, display name, role, and pin hash")
	}
	return nil
}
