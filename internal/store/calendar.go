package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// CalendarEvent is one user-scoped calendar row.
type CalendarEvent struct {
	ID        string    `json:"id"`
	UserID    string    `json:"-"`
	Title     string    `json:"title"`
	StartsAt  time.Time `json:"startsAt"`
	EndsAt    time.Time `json:"endsAt"`
	CreatedAt time.Time `json:"createdAt"`
}

// CreateCalendarEvent inserts an event owned by userID.
func (s *Store) CreateCalendarEvent(ctx context.Context, userID, title string, startsAt, endsAt time.Time) (CalendarEvent, error) {
	userID = strings.TrimSpace(userID)
	title = strings.TrimSpace(title)
	if userID == "" {
		return CalendarEvent{}, errors.New("store: calendar event requires user id")
	}
	if title == "" {
		return CalendarEvent{}, errors.New("store: calendar event requires title")
	}
	if startsAt.IsZero() {
		return CalendarEvent{}, errors.New("store: calendar event requires start time")
	}
	if endsAt.IsZero() {
		endsAt = startsAt
	}
	if endsAt.Before(startsAt) {
		return CalendarEvent{}, errors.New("store: calendar event ends before it starts")
	}
	id, err := newID("cal")
	if err != nil {
		return CalendarEvent{}, fmt.Errorf("calendar id: %w", err)
	}
	now := time.Now().UTC()
	created := formatTime(now)
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO calendar_events (id, user_id, title, starts_at, ends_at, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		id, userID, title, formatTime(startsAt), formatTime(endsAt), created,
	); err != nil {
		return CalendarEvent{}, fmt.Errorf("insert calendar event: %w", err)
	}
	return CalendarEvent{
		ID: id, UserID: userID, Title: title,
		StartsAt: startsAt.UTC(), EndsAt: endsAt.UTC(), CreatedAt: now,
	}, nil
}

// ListCalendarEvents returns only the rows owned by userID.
func (s *Store) ListCalendarEvents(ctx context.Context, userID string) ([]CalendarEvent, error) {
	if strings.TrimSpace(userID) == "" {
		return nil, errors.New("store: list calendar events requires user id")
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, user_id, title, starts_at, ends_at, created_at FROM calendar_events WHERE user_id = ? ORDER BY starts_at ASC, id ASC`,
		userID,
	)
	if err != nil {
		return nil, fmt.Errorf("list calendar events: %w", err)
	}
	defer rows.Close()
	events := make([]CalendarEvent, 0)
	for rows.Next() {
		var event CalendarEvent
		var starts, ends, created string
		if err := rows.Scan(&event.ID, &event.UserID, &event.Title, &starts, &ends, &created); err != nil {
			return nil, fmt.Errorf("scan calendar event: %w", err)
		}
		if event.StartsAt, err = parseTime(starts); err != nil {
			return nil, err
		}
		if event.EndsAt, err = parseTime(ends); err != nil {
			return nil, err
		}
		if event.CreatedAt, err = parseTime(created); err != nil {
			return nil, err
		}
		events = append(events, event)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate calendar events: %w", err)
	}
	return events, nil
}

// DeleteCalendarEvent deletes a row only when it belongs to userID.
func (s *Store) DeleteCalendarEvent(ctx context.Context, userID, id string) (CalendarEvent, error) {
	event, err := s.calendarEventByID(ctx, userID, id)
	if err != nil {
		return CalendarEvent{}, err
	}
	result, err := s.db.ExecContext(ctx,
		`DELETE FROM calendar_events WHERE id = ? AND user_id = ?`,
		id, userID,
	)
	if err != nil {
		return CalendarEvent{}, fmt.Errorf("delete calendar event: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return CalendarEvent{}, fmt.Errorf("delete calendar event rows: %w", err)
	}
	if affected == 0 {
		return CalendarEvent{}, ErrNotFound
	}
	return event, nil
}

func (s *Store) calendarEventByID(ctx context.Context, userID, id string) (CalendarEvent, error) {
	var event CalendarEvent
	var starts, ends, created string
	err := s.db.QueryRowContext(ctx,
		`SELECT id, user_id, title, starts_at, ends_at, created_at FROM calendar_events WHERE id = ? AND user_id = ?`,
		id, userID,
	).Scan(&event.ID, &event.UserID, &event.Title, &starts, &ends, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return CalendarEvent{}, ErrNotFound
	}
	if err != nil {
		return CalendarEvent{}, fmt.Errorf("select calendar event: %w", err)
	}
	if event.StartsAt, err = parseTime(starts); err != nil {
		return CalendarEvent{}, err
	}
	if event.EndsAt, err = parseTime(ends); err != nil {
		return CalendarEvent{}, err
	}
	if event.CreatedAt, err = parseTime(created); err != nil {
		return CalendarEvent{}, err
	}
	return event, nil
}
