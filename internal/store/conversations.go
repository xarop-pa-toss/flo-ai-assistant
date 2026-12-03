package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// UpsertConversation returns the member's latest conversation, extending its
// last_at timestamp, or creates a new one when none exists.
func (s *Store) UpsertConversation(ctx context.Context, userID string, at time.Time) (Conversation, error) {
	if userID == "" {
		return Conversation{}, errors.New("store: conversation requires a user id")
	}
	if at.IsZero() {
		at = time.Now().UTC()
	}

	var conv Conversation
	var startedAt, lastAt string
	err := s.db.QueryRowContext(
		ctx,
		`SELECT id, user_id, started_at, last_at FROM conversations
		 WHERE user_id = ? ORDER BY julianday(last_at) DESC LIMIT 1`,
		userID,
	).Scan(&conv.ID, &conv.UserID, &startedAt, &lastAt)
	if err == nil {
		if _, err := s.db.ExecContext(
			ctx,
			`UPDATE conversations SET last_at = ? WHERE id = ?`,
			formatTime(at), conv.ID,
		); err != nil {
			return Conversation{}, fmt.Errorf("update conversation: %w", err)
		}
		if conv.StartedAt, err = parseTime(startedAt); err != nil {
			return Conversation{}, err
		}
		conv.LastAt = at.UTC()
		return conv, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Conversation{}, fmt.Errorf("select conversation: %w", err)
	}

	convID, err := newID("conv")
	if err != nil {
		return Conversation{}, err
	}
	conv = Conversation{
		ID:        convID,
		UserID:    userID,
		StartedAt: at.UTC(),
		LastAt:    at.UTC(),
	}
	if _, err := s.db.ExecContext(
		ctx,
		`INSERT INTO conversations (id, user_id, started_at, last_at) VALUES (?, ?, ?, ?)`,
		conv.ID, conv.UserID, formatTime(conv.StartedAt), formatTime(conv.LastAt),
	); err != nil {
		return Conversation{}, fmt.Errorf("insert conversation: %w", err)
	}
	return conv, nil
}

// AppendMessage persists one turn and bumps its conversation's last_at.
func (s *Store) AppendMessage(ctx context.Context, conversationID, role, content string, at time.Time) (Message, error) {
	if conversationID == "" || role == "" || content == "" {
		return Message{}, errors.New("store: message requires conversation id, role, and content")
	}
	if at.IsZero() {
		at = time.Now().UTC()
	}
	msgID, err := newID("msg")
	if err != nil {
		return Message{}, err
	}
	msg := Message{
		ID:             msgID,
		ConversationID: conversationID,
		Role:           role,
		Content:        content,
		CreatedAt:      at.UTC(),
	}
	if _, err := s.db.ExecContext(
		ctx,
		`INSERT INTO messages (id, conversation_id, role, content, created_at) VALUES (?, ?, ?, ?, ?)`,
		msg.ID, msg.ConversationID, msg.Role, msg.Content, formatTime(msg.CreatedAt),
	); err != nil {
		return Message{}, fmt.Errorf("insert message: %w", err)
	}
	if _, err := s.db.ExecContext(
		ctx,
		`UPDATE conversations SET last_at = ? WHERE id = ?`,
		formatTime(at.UTC()), conversationID,
	); err != nil {
		return Message{}, fmt.Errorf("touch conversation: %w", err)
	}
	return msg, nil
}

// RecentMessages returns up to limit messages for userID at or after since, in
// chronological order.
func (s *Store) RecentMessages(ctx context.Context, userID string, since time.Time, limit int) ([]Message, error) {
	if userID == "" {
		return nil, errors.New("store: recent messages require a user id")
	}
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.QueryContext(
		ctx,
		`SELECT id, conversation_id, role, content, created_at FROM (
		    SELECT m.id, m.conversation_id, m.role, m.content, m.created_at
		    FROM messages m
		    JOIN conversations c ON c.id = m.conversation_id
		    WHERE c.user_id = ? AND julianday(m.created_at) >= julianday(?)
		    ORDER BY julianday(m.created_at) DESC
		    LIMIT ?
		 ) ORDER BY julianday(created_at) ASC`,
		userID, formatTime(since), limit,
	)
	if err != nil {
		return nil, fmt.Errorf("select recent messages: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var messages []Message
	for rows.Next() {
		var (
			msg       Message
			createdAt string
		)
		if err := rows.Scan(&msg.ID, &msg.ConversationID, &msg.Role, &msg.Content, &createdAt); err != nil {
			return nil, fmt.Errorf("scan message: %w", err)
		}
		if msg.CreatedAt, err = parseTime(createdAt); err != nil {
			return nil, err
		}
		messages = append(messages, msg)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate messages: %w", err)
	}
	return messages, nil
}

// LatestConversation returns the member's newest conversation or ErrNotFound.
func (s *Store) LatestConversation(ctx context.Context, userID string) (Conversation, error) {
	var (
		conv                 Conversation
		startedAt, lastAtRaw string
	)
	err := s.db.QueryRowContext(
		ctx,
		`SELECT id, user_id, started_at, last_at FROM conversations
		 WHERE user_id = ? ORDER BY julianday(last_at) DESC LIMIT 1`,
		userID,
	).Scan(&conv.ID, &conv.UserID, &startedAt, &lastAtRaw)
	if errors.Is(err, sql.ErrNoRows) {
		return Conversation{}, ErrNotFound
	}
	if err != nil {
		return Conversation{}, fmt.Errorf("select latest conversation: %w", err)
	}
	if conv.StartedAt, err = parseTime(startedAt); err != nil {
		return Conversation{}, err
	}
	if conv.LastAt, err = parseTime(lastAtRaw); err != nil {
		return Conversation{}, err
	}
	return conv, nil
}
