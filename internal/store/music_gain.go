package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// MusicGain returns one member's stored playback level in whole percent. The
// bool is false when the member has no stored level yet.
func (s *Store) MusicGain(ctx context.Context, userID string) (int, bool, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return 0, false, errors.New("store: music gain requires user id")
	}
	var percent int
	err := s.db.QueryRowContext(ctx,
		`SELECT percent FROM user_music_gain WHERE user_id = ?`,
		userID,
	).Scan(&percent)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("read music gain: %w", err)
	}
	return percent, true, nil
}

// SetMusicGain upserts one member's playback level. Percent is the whole
// number the player UI shows, so the server and the browser cannot disagree.
func (s *Store) SetMusicGain(ctx context.Context, userID string, percent int) error {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return errors.New("store: music gain requires user id")
	}
	if percent < 0 || percent > 100 {
		return fmt.Errorf("store: music gain percent %d is outside 0..100", percent)
	}
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO user_music_gain (user_id, percent, updated_at)
		 VALUES (?, ?, ?)
		 ON CONFLICT(user_id) DO UPDATE SET percent = excluded.percent, updated_at = excluded.updated_at`,
		userID, percent, formatTime(time.Now().UTC()),
	); err != nil {
		return fmt.Errorf("set music gain: %w", err)
	}
	return nil
}
