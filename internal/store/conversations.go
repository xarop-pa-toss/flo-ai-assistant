package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// ErrConversationGone reports that a conversation disappeared between the
// turn being produced and the message being persisted (for example because a
// retention sweep removed it). Callers must retry instead of reporting a
// success.
var ErrConversationGone = errors.New("store: conversation no longer exists")

// UpsertConversation returns the member's conversation for at's UTC day,
// extending its last_at timestamp, or creates it when the day has none. A
// single INSERT ... ON CONFLICT statement makes concurrent callers converge on
// the same row instead of duplicating it.
func (s *Store) UpsertConversation(ctx context.Context, userID string, at time.Time) (Conversation, error) {
	if userID == "" {
		return Conversation{}, errors.New("store: conversation requires a user id")
	}
	if at.IsZero() {
		at = time.Now().UTC()
	}
	at = at.UTC()
	day := at.Format("2006-01-02")

	convID, err := newID("conv")
	if err != nil {
		return Conversation{}, err
	}
	if _, err := s.db.ExecContext(
		ctx,
		`INSERT INTO conversations (id, user_id, started_at, last_at, day) VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT(user_id, day) DO UPDATE SET last_at = excluded.last_at`,
		convID, userID, formatTime(at), formatTime(at), day,
	); err != nil {
		return Conversation{}, fmt.Errorf("upsert conversation: %w", err)
	}

	var conv Conversation
	var startedAt, lastAt string
	if err := s.db.QueryRowContext(
		ctx,
		`SELECT id, user_id, started_at, last_at FROM conversations WHERE user_id = ? AND day = ?`,
		userID, day,
	).Scan(&conv.ID, &conv.UserID, &startedAt, &lastAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Conversation{}, ErrConversationGone
		}
		return Conversation{}, fmt.Errorf("select conversation: %w", err)
	}
	if conv.StartedAt, err = parseTime(startedAt); err != nil {
		return Conversation{}, err
	}
	if conv.LastAt, err = parseTime(lastAt); err != nil {
		return Conversation{}, err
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
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Message{}, fmt.Errorf("begin message tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var exists int
	if err := tx.QueryRowContext(ctx, `SELECT 1 FROM conversations WHERE id = ?`, conversationID).Scan(&exists); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Message{}, ErrConversationGone
		}
		return Message{}, fmt.Errorf("verify conversation: %w", err)
	}
	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO messages (id, conversation_id, role, content, created_at) VALUES (?, ?, ?, ?, ?)`,
		msg.ID, msg.ConversationID, msg.Role, msg.Content, formatTime(msg.CreatedAt),
	); err != nil {
		return Message{}, fmt.Errorf("insert message: %w", err)
	}
	res, err := tx.ExecContext(
		ctx,
		`UPDATE conversations SET last_at = ? WHERE id = ?`,
		formatTime(msg.CreatedAt), conversationID,
	)
	if err != nil {
		return Message{}, fmt.Errorf("touch conversation: %w", err)
	}
	touched, err := res.RowsAffected()
	if err != nil {
		return Message{}, fmt.Errorf("count touched conversation: %w", err)
	}
	if touched == 0 {
		return Message{}, ErrConversationGone
	}
	if err := tx.Commit(); err != nil {
		return Message{}, fmt.Errorf("commit message tx: %w", err)
	}
	return msg, nil
}

// ResetConversation deletes the member's conversation for at's UTC day along
// with its messages, so the next turn opens a fresh one. It reports whether
// there was a conversation to delete, and deleting nothing is not an error.
func (s *Store) ResetConversation(ctx context.Context, userID string, at time.Time) (bool, error) {
	if userID == "" {
		return false, errors.New("store: conversation requires a user id")
	}
	if at.IsZero() {
		at = time.Now().UTC()
	}
	day := at.UTC().Format("2006-01-02")
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("begin reset tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(
		ctx,
		`DELETE FROM messages WHERE conversation_id IN (SELECT id FROM conversations WHERE user_id = ? AND day = ?)`,
		userID, day,
	); err != nil {
		return false, fmt.Errorf("delete conversation messages: %w", err)
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM conversations WHERE user_id = ? AND day = ?`, userID, day)
	if err != nil {
		return false, fmt.Errorf("delete conversation: %w", err)
	}
	deleted, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("count deleted conversation: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit reset tx: %w", err)
	}
	return deleted > 0, nil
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
