package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// TodoItem is one user-scoped to-do row.
type TodoItem struct {
	ID        string    `json:"id"`
	UserID    string    `json:"-"`
	Title     string    `json:"title"`
	Done      bool      `json:"done"`
	CreatedAt time.Time `json:"createdAt"`
}

// CreateTodo inserts a to-do owned by userID.
func (s *Store) CreateTodo(ctx context.Context, userID, title string) (TodoItem, error) {
	userID = strings.TrimSpace(userID)
	title = strings.TrimSpace(title)
	if userID == "" {
		return TodoItem{}, errors.New("store: todo requires user id")
	}
	if title == "" {
		return TodoItem{}, errors.New("store: todo requires title")
	}
	id, err := newID("todo")
	if err != nil {
		return TodoItem{}, fmt.Errorf("todo id: %w", err)
	}
	now := time.Now().UTC()
	created := formatTime(now)
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO todo_items (id, user_id, title, done, created_at) VALUES (?, ?, ?, 0, ?)`,
		id, userID, title, created,
	); err != nil {
		return TodoItem{}, fmt.Errorf("insert todo: %w", err)
	}
	return TodoItem{ID: id, UserID: userID, Title: title, Done: false, CreatedAt: now}, nil
}

// ListTodos returns only the rows owned by userID.
func (s *Store) ListTodos(ctx context.Context, userID string) ([]TodoItem, error) {
	if strings.TrimSpace(userID) == "" {
		return nil, errors.New("store: list todos requires user id")
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, user_id, title, done, created_at FROM todo_items WHERE user_id = ? ORDER BY created_at ASC, id ASC`,
		userID,
	)
	if err != nil {
		return nil, fmt.Errorf("list todos: %w", err)
	}
	defer rows.Close()
	items := make([]TodoItem, 0)
	for rows.Next() {
		var item TodoItem
		var done int
		var created string
		if err := rows.Scan(&item.ID, &item.UserID, &item.Title, &done, &created); err != nil {
			return nil, fmt.Errorf("scan todo: %w", err)
		}
		item.Done = done != 0
		if item.CreatedAt, err = parseTime(created); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate todos: %w", err)
	}
	return items, nil
}

// CompleteTodo marks a row done only when it belongs to userID.
func (s *Store) CompleteTodo(ctx context.Context, userID, id string) (TodoItem, error) {
	if strings.TrimSpace(userID) == "" || strings.TrimSpace(id) == "" {
		return TodoItem{}, ErrNotFound
	}
	result, err := s.db.ExecContext(ctx,
		`UPDATE todo_items SET done = 1 WHERE id = ? AND user_id = ?`,
		id, userID,
	)
	if err != nil {
		return TodoItem{}, fmt.Errorf("complete todo: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return TodoItem{}, fmt.Errorf("complete todo rows: %w", err)
	}
	if affected == 0 {
		return TodoItem{}, ErrNotFound
	}
	return s.todoByID(ctx, userID, id)
}

// DeleteTodo deletes a row only when it belongs to userID.
func (s *Store) DeleteTodo(ctx context.Context, userID, id string) (TodoItem, error) {
	item, err := s.todoByID(ctx, userID, id)
	if err != nil {
		return TodoItem{}, err
	}
	result, err := s.db.ExecContext(ctx,
		`DELETE FROM todo_items WHERE id = ? AND user_id = ?`,
		id, userID,
	)
	if err != nil {
		return TodoItem{}, fmt.Errorf("delete todo: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return TodoItem{}, fmt.Errorf("delete todo rows: %w", err)
	}
	if affected == 0 {
		return TodoItem{}, ErrNotFound
	}
	return item, nil
}

func (s *Store) todoByID(ctx context.Context, userID, id string) (TodoItem, error) {
	var item TodoItem
	var done int
	var created string
	err := s.db.QueryRowContext(ctx,
		`SELECT id, user_id, title, done, created_at FROM todo_items WHERE id = ? AND user_id = ?`,
		id, userID,
	).Scan(&item.ID, &item.UserID, &item.Title, &done, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return TodoItem{}, ErrNotFound
	}
	if err != nil {
		return TodoItem{}, fmt.Errorf("select todo: %w", err)
	}
	item.Done = done != 0
	if item.CreatedAt, err = parseTime(created); err != nil {
		return TodoItem{}, err
	}
	return item, nil
}
