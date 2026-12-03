package store

import (
	"context"
	"fmt"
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
	for _, candidate := range users {
		if strings.TrimSpace(candidate.ID) == "" || strings.TrimSpace(candidate.PIN) == "" {
			continue
		}
		if err := auth.ValidatePIN(candidate.PIN); err != nil {
			return nil, fmt.Errorf("bootstrap user %s: %w", candidate.Role, err)
		}
		hash, err := auth.HashPIN(candidate.PIN)
		if err != nil {
			return nil, fmt.Errorf("bootstrap user %s: %w", candidate.Role, err)
		}
		u := User{
			ID:          candidate.ID,
			DisplayName: candidate.DisplayName,
			Role:        candidate.Role,
			PINHash:     hash,
		}
		if err := s.CreateUser(ctx, u); err != nil {
			return nil, fmt.Errorf("bootstrap user %s: %w", candidate.Role, err)
		}
		created = append(created, u)
	}
	return created, nil
}
