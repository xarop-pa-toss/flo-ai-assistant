package conversation

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
)

func TestRecordTurnSkipsEmptyAssistantLine(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "flo-conv.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	repo := store.New(db)
	hash, err := auth.HashPIN("4821")
	if err != nil {
		t.Fatalf("hash pin: %v", err)
	}
	if err := repo.CreateUser(ctx, store.User{ID: "u_owner", DisplayName: "Owner", Role: auth.RoleOwner, PINHash: hash}); err != nil {
		t.Fatalf("create user: %v", err)
	}
	s := New(repo)

	if err := s.RecordTurn(ctx, "u_owner", "Toca três músicas", ""); err != nil {
		t.Fatalf("RecordTurn: %v", err)
	}
	history, err := s.Recent(ctx, "u_owner", 10)
	if err != nil {
		t.Fatalf("Recent: %v", err)
	}
	if len(history.Messages) != 1 || history.Messages[0].Role != "user" {
		t.Fatalf("messages = %+v, want only the user turn", history.Messages)
	}
}
