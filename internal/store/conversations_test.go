package store_test

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
)

func openConversationStore(t *testing.T) *store.Store {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "conversations.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	repo := store.New(db)
	if err := repo.CreateUser(context.Background(), store.User{
		ID: "u_owner", DisplayName: "Owner", Role: "owner", PINHash: "unused",
	}); err != nil {
		t.Fatalf("create user: %v", err)
	}
	return repo
}

func TestUpsertConversationIsUniquePerUserDay(t *testing.T) {
	repo := openConversationStore(t)
	ctx := context.Background()
	at := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)

	const callers = 16
	var wg sync.WaitGroup
	ids := make(chan string, callers)
	errs := make(chan error, callers)
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func(offset time.Duration) {
			defer wg.Done()
			conv, err := repo.UpsertConversation(ctx, "u_owner", at.Add(offset))
			if err != nil {
				errs <- err
				return
			}
			ids <- conv.ID
		}(time.Duration(i) * time.Minute)
	}
	wg.Wait()
	close(ids)
	close(errs)
	for err := range errs {
		t.Fatalf("UpsertConversation: %v", err)
	}
	seen := map[string]bool{}
	for id := range ids {
		seen[id] = true
	}
	if len(seen) != 1 {
		t.Fatalf("conversation ids = %v, want one user/day row", seen)
	}
	var count int
	if err := repo.DB().QueryRow(`SELECT COUNT(*) FROM conversations WHERE user_id = ?`, "u_owner").Scan(&count); err != nil {
		t.Fatalf("count conversations: %v", err)
	}
	if count != 1 {
		t.Fatalf("conversation rows = %d, want 1", count)
	}

	nextDay, err := repo.UpsertConversation(ctx, "u_owner", at.AddDate(0, 0, 1))
	if err != nil {
		t.Fatalf("next-day upsert: %v", err)
	}
	if nextDay.ID == convID(t, seen) {
		t.Fatal("next-day upsert reused the previous day's conversation")
	}
}

func convID(t *testing.T, seen map[string]bool) string {
	t.Helper()
	for id := range seen {
		return id
	}
	t.Fatal("no conversation id recorded")
	return ""
}

func TestResetConversationDeletesOnlyThatDay(t *testing.T) {
	repo := openConversationStore(t)
	ctx := context.Background()
	yesterday := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	today := yesterday.Add(24 * time.Hour)

	old, err := repo.UpsertConversation(ctx, "u_owner", yesterday)
	if err != nil {
		t.Fatalf("upsert yesterday: %v", err)
	}
	if _, err := repo.AppendMessage(ctx, old.ID, "user", "ontem", yesterday); err != nil {
		t.Fatalf("append yesterday: %v", err)
	}
	current, err := repo.UpsertConversation(ctx, "u_owner", today)
	if err != nil {
		t.Fatalf("upsert today: %v", err)
	}
	if _, err := repo.AppendMessage(ctx, current.ID, "user", "hoje", today); err != nil {
		t.Fatalf("append today: %v", err)
	}

	deleted, err := repo.ResetConversation(ctx, "u_owner", today)
	if err != nil {
		t.Fatalf("reset: %v", err)
	}
	if !deleted {
		t.Fatal("reset reported nothing deleted; want today's conversation deleted")
	}
	again, err := repo.ResetConversation(ctx, "u_owner", today)
	if err != nil {
		t.Fatalf("second reset: %v", err)
	}
	if again {
		t.Fatal("second reset reported a deletion; want an idempotent no-op")
	}

	recent, err := repo.RecentMessages(ctx, "u_owner", yesterday.Add(-time.Hour), 50)
	if err != nil {
		t.Fatalf("recent messages: %v", err)
	}
	if len(recent) != 1 || recent[0].Content != "ontem" {
		t.Fatalf("recent messages after reset = %+v, want only yesterday's turn", recent)
	}
}

func TestAppendMessageReportsGoneConversation(t *testing.T) {
	repo := openConversationStore(t)
	ctx := context.Background()
	at := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	conv, err := repo.UpsertConversation(ctx, "u_owner", at)
	if err != nil {
		t.Fatalf("upsert conversation: %v", err)
	}

	// Simulate the retention sweep removing the row after the reply was
	// produced but before it was persisted.
	if _, err := repo.DB().ExecContext(ctx, `DELETE FROM conversations WHERE id = ?`, conv.ID); err != nil {
		t.Fatalf("delete conversation: %v", err)
	}
	_, err = repo.AppendMessage(ctx, conv.ID, "user", "hello", at)
	if !errors.Is(err, store.ErrConversationGone) {
		t.Fatalf("AppendMessage error = %v, want ErrConversationGone", err)
	}
	var messages int
	if err := repo.DB().QueryRow(`SELECT COUNT(*) FROM messages`).Scan(&messages); err != nil {
		t.Fatalf("count messages: %v", err)
	}
	if messages != 0 {
		t.Fatalf("messages = %d, want none persisted for a gone conversation", messages)
	}
}
