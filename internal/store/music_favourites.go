package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// MusicFavourite is one station or stream a member pinned to their profile.
type MusicFavourite struct {
	UserID    string
	SourceID  string
	CreatedAt time.Time
}

// AddMusicFavourite is idempotent: favouriting the same source twice keeps
// the original created_at and returns it, which makes a voice repeat harmless.
func (s *Store) AddMusicFavourite(ctx context.Context, userID, sourceID string) (time.Time, error) {
	userID = strings.TrimSpace(userID)
	sourceID = strings.TrimSpace(sourceID)
	if userID == "" || sourceID == "" {
		return time.Time{}, errors.New("store: favourite requires user id and source id")
	}
	now := time.Now().UTC()
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO user_music_favourites (user_id, source_id, created_at)
		 VALUES (?, ?, ?)
		 ON CONFLICT(user_id, source_id) DO NOTHING`,
		userID, sourceID, formatTime(now),
	); err != nil {
		return time.Time{}, fmt.Errorf("add music favourite: %w", err)
	}
	var created string
	if err := s.db.QueryRowContext(ctx,
		`SELECT created_at FROM user_music_favourites WHERE user_id = ? AND source_id = ?`,
		userID, sourceID,
	).Scan(&created); err != nil {
		return time.Time{}, fmt.Errorf("read music favourite: %w", err)
	}
	at, err := parseTime(created)
	if err != nil {
		return time.Time{}, fmt.Errorf("read music favourite time: %w", err)
	}
	return at, nil
}

// RemoveMusicFavourite deletes one favourite and reports whether it existed.
func (s *Store) RemoveMusicFavourite(ctx context.Context, userID, sourceID string) (bool, error) {
	userID = strings.TrimSpace(userID)
	sourceID = strings.TrimSpace(sourceID)
	if userID == "" || sourceID == "" {
		return false, errors.New("store: favourite requires user id and source id")
	}
	result, err := s.db.ExecContext(ctx,
		`DELETE FROM user_music_favourites WHERE user_id = ? AND source_id = ?`,
		userID, sourceID,
	)
	if err != nil {
		return false, fmt.Errorf("remove music favourite: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("remove music favourite: %w", err)
	}
	return affected > 0, nil
}

// ListMusicFavourites returns one member's favourites, oldest first.
func (s *Store) ListMusicFavourites(ctx context.Context, userID string) ([]MusicFavourite, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return nil, errors.New("store: favourite requires user id")
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT user_id, source_id, created_at FROM user_music_favourites
		 WHERE user_id = ? ORDER BY created_at, source_id`,
		userID,
	)
	if err != nil {
		return nil, fmt.Errorf("list music favourites: %w", err)
	}
	defer func() { _ = rows.Close() }()

	favourites := make([]MusicFavourite, 0, 8)
	for rows.Next() {
		var (
			favourite MusicFavourite
			created   string
		)
		if err := rows.Scan(&favourite.UserID, &favourite.SourceID, &created); err != nil {
			return nil, fmt.Errorf("list music favourites: %w", err)
		}
		at, err := parseTime(created)
		if err != nil {
			return nil, fmt.Errorf("list music favourites time: %w", err)
		}
		favourite.CreatedAt = at
		favourites = append(favourites, favourite)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list music favourites: %w", err)
	}
	return favourites, nil
}
