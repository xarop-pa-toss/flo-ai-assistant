// Package conversation owns the 15-day, per-user history window. It is a thin
// orchestration layer over internal/store so HTTP handlers never issue SQL.
package conversation

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
)

// Retention is the history window. Rows older than this are not returned and
// are removed by the retention sweep.
const Retention = 15 * 24 * time.Hour

// Message is one history turn exposed to HTTP.
type Message struct {
	ID        string    `json:"id"`
	Role      string    `json:"role"`
	Content   string    `json:"content"`
	CreatedAt time.Time `json:"createdAt"`
}

// History is a member's resumable recent history.
type History struct {
	ConversationID string    `json:"conversationId"`
	Messages       []Message `json:"messages"`
}

// Store orchestrates conversations for one SQLite database.
type Store struct {
	repo *store.Store
	now  func() time.Time
}

// New returns a conversation store over repo.
func New(repo *store.Store) *Store {
	return &Store{repo: repo, now: time.Now}
}

// WithClock overrides the clock (tests).
func (s *Store) WithClock(now func() time.Time) *Store {
	if now != nil {
		s.now = now
	}
	return s
}

// Open returns the member's current conversation, creating it if needed.
func (s *Store) Open(ctx context.Context, userID string) (store.Conversation, error) {
	return s.repo.UpsertConversation(ctx, userID, s.now().UTC())
}

// Reset deletes the member's conversation for today, messages included, so the
// next turn starts clean. It reports whether a conversation existed.
func (s *Store) Reset(ctx context.Context, userID string) (bool, error) {
	return s.repo.ResetConversation(ctx, userID, s.now().UTC())
}

// Append persists one turn in conversationID.
func (s *Store) Append(ctx context.Context, conversationID, role, content string) error {
	_, err := s.repo.AppendMessage(ctx, conversationID, role, content, s.now().UTC())
	return err
}

// RecordTurn persists a user/assistant pair for a member. Guests must call
// nothing here: their turns are never stored.
func (s *Store) RecordTurn(ctx context.Context, userID, userContent, assistantContent string) error {
	if userID == "" {
		return errors.New("conversation: guest turns must not be persisted")
	}
	conv, err := s.Open(ctx, userID)
	if err != nil {
		return err
	}
	if err := s.Append(ctx, conv.ID, "user", userContent); err != nil {
		return err
	}
	if strings.TrimSpace(assistantContent) == "" {
		// A silent turn (for example after tool calls) persists only the
		// user's line, so history restore never shows an empty bubble.
		return nil
	}
	return s.Append(ctx, conv.ID, "assistant", assistantContent)
}

// Recent returns the member's messages inside the 15-day window, oldest first.
func (s *Store) Recent(ctx context.Context, userID string, limit int) (History, error) {
	since := s.now().UTC().Add(-Retention)
	rows, err := s.repo.RecentMessages(ctx, userID, since, limit)
	if err != nil {
		return History{}, err
	}

	history := History{Messages: make([]Message, 0, len(rows))}
	conv, err := s.repo.LatestConversation(ctx, userID)
	switch {
	case err == nil:
		history.ConversationID = conv.ID
	case errors.Is(err, store.ErrNotFound):
		// No conversation yet: an empty history is valid.
	default:
		return History{}, err
	}
	for _, row := range rows {
		history.Messages = append(history.Messages, Message{
			ID:        row.ID,
			Role:      row.Role,
			Content:   row.Content,
			CreatedAt: row.CreatedAt,
		})
	}
	return history, nil
}
