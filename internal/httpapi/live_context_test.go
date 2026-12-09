package httpapi

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
)

// TestBuildLiveContextOrientsTheSession pins the block a voice session starts
// with: the day and time, who is speaking and what that person last said. A
// voice model without it opens every session by asking what the chat side
// already answered.
func TestBuildLiveContextOrientsTheSession(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "live-context.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	repo := store.New(db)

	if err := repo.CreateUser(ctx, store.User{ID: "u_owner", DisplayName: "Ana", Role: auth.RoleOwner, PINHash: "unused"}); err != nil {
		t.Fatalf("create user: %v", err)
	}
	now := time.Date(2026, time.December, 11, 15, 45, 0, 0, time.UTC)
	conversation, err := repo.UpsertConversation(ctx, "u_owner", now)
	if err != nil {
		t.Fatalf("upsert conversation: %v", err)
	}
	if _, err := repo.AppendMessage(ctx, conversation.ID, "user", "marca dentista amanhã às dez", now.Add(-5*time.Minute)); err != nil {
		t.Fatalf("append user message: %v", err)
	}
	if _, err := repo.AppendMessage(ctx, conversation.ID, "assistant", "Marcado.", now.Add(-4*time.Minute)); err != nil {
		t.Fatalf("append assistant message: %v", err)
	}

	actor := auth.AuthSession{UserID: "u_owner", Role: auth.RoleOwner, Mode: auth.ModeDialogue}
	block := buildLiveContext(ctx, repo, actor, now)
	t.Logf("block:\n%s", block)

	for _, want := range []string{"sexta-feira, 11 de dezembro de 2026, 15:45", "Estás a falar com Ana (dono da casa).", "- utilizador: marca dentista amanhã às dez", "- Flo: Marcado."} {
		if !strings.Contains(block, want) {
			t.Fatalf("context = %q, want it to contain %q", block, want)
		}
	}
}

// TestBuildLiveContextWithoutStoreOrUserDegradesProofs: a nil store, a guest
// with no user row, or a failed query must still produce a usable block.
func TestBuildLiveContextWithoutStoreOrUserDegrades(t *testing.T) {
	now := time.Date(2026, time.December, 11, 15, 45, 0, 0, time.UTC)

	guest := buildLiveContext(context.Background(), nil, auth.AuthSession{Role: auth.RoleGuest}, now)
	if !strings.Contains(guest, "Estás a falar com convidado.") {
		t.Fatalf("guest context = %q, want the guest noun", guest)
	}
	if strings.Contains(guest, "Conversa recente") {
		t.Fatalf("guest context = %q, want no transcript without a store", guest)
	}

	// A user session whose row is missing must not fall back to an empty noun.
	stranger := buildLiveContext(context.Background(), nil, auth.AuthSession{UserID: "u_missing", Role: auth.RoleWife}, now)
	if !strings.Contains(stranger, "Estás a falar com dona da casa.") {
		t.Fatalf("context = %q, want the role noun when the name is unknown", stranger)
	}
}

// TestRecentTranscriptTruncatesLongMessages keeps a pasted document from
// turning the system instruction into a payload.
func TestRecentTranscriptKeepsOnlyTheDelta(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "transcript.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	repo := store.New(db)

	if err := repo.CreateUser(ctx, store.User{ID: "u_owner", DisplayName: "Ana", Role: auth.RoleOwner, PINHash: "unused"}); err != nil {
		t.Fatalf("create user: %v", err)
	}
	now := time.Now()
	conversation, err := repo.UpsertConversation(ctx, "u_owner", now)
	if err != nil {
		t.Fatalf("upsert conversation: %v", err)
	}
	long := strings.Repeat("a", liveContextMessageRunes*3)
	if _, err := repo.AppendMessage(ctx, conversation.ID, "user", long, now); err != nil {
		t.Fatalf("append message: %v", err)
	}
	if _, err := repo.AppendMessage(ctx, conversation.ID, "user", "texto antigo", now.Add(-48*time.Hour)); err != nil {
		t.Fatalf("append old message: %v", err)
	}

	transcript := recentTranscript(ctx, repo, "u_owner", now)
	if strings.Contains(transcript, "texto antigo") {
		t.Fatalf("transcript = %q, want messages older than a day dropped", transcript)
	}
	if strings.Count(transcript, "a") > liveContextMessageRunes+2 {
		t.Fatalf("transcript kept %d characters, want at most %d plus the ellipsis", strings.Count(transcript, "a"), liveContextMessageRunes)
	}
}
