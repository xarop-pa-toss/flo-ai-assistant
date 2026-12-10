package store_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
)

func TestMCPGrantRoundTripAndUpsert(t *testing.T) {
	repo := newScopedStore(t)
	ctx := context.Background()
	created := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
	grant := mcpGrantFixture(created)

	if err := repo.SaveMCPGrant(ctx, grant); err != nil {
		t.Fatalf("save grant: %v", err)
	}
	loaded, err := repo.MCPGrant(ctx, grant.Server, grant.UserID)
	if err != nil {
		t.Fatalf("load grant: %v", err)
	}
	if string(loaded.AccessToken) != "cipher-a" || loaded.Scope != "soulful offline_access" || loaded.NeedsAuth {
		t.Fatalf("loaded grant = %+v", loaded)
	}
	if !loaded.CreatedAt.Equal(created) || !loaded.ExpiresAt.Equal(grant.ExpiresAt) {
		t.Fatalf("timestamps = created %v expires %v", loaded.CreatedAt, loaded.ExpiresAt)
	}

	// Upsert rotates tokens and must keep created_at so refresh history stays honest.
	grant.AccessToken = []byte("cipher-b")
	grant.RefreshToken = []byte("cipher-r2")
	grant.NeedsAuth = true
	grant.UpdatedAt = created.Add(time.Hour)
	if err := repo.SaveMCPGrant(ctx, grant); err != nil {
		t.Fatalf("upsert grant: %v", err)
	}
	loaded, err = repo.MCPGrant(ctx, grant.Server, grant.UserID)
	if err != nil {
		t.Fatalf("reload grant: %v", err)
	}
	if string(loaded.AccessToken) != "cipher-b" || !loaded.NeedsAuth {
		t.Fatalf("upserted grant = %+v", loaded)
	}
	if !loaded.CreatedAt.Equal(created) {
		t.Fatalf("created_at = %v, want preserved %v", loaded.CreatedAt, created)
	}
}

func TestMCPGrantMissingAndDelete(t *testing.T) {
	repo := newScopedStore(t)
	ctx := context.Background()

	if _, err := repo.MCPGrant(ctx, "soulbeet", "u_owner"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("missing grant err = %v, want ErrNotFound", err)
	}
	if err := repo.SaveMCPGrant(ctx, mcpGrantFixture(time.Now().UTC())); err != nil {
		t.Fatalf("save grant: %v", err)
	}
	if err := repo.DeleteMCPGrant(ctx, "soulbeet", "u_owner"); err != nil {
		t.Fatalf("delete grant: %v", err)
	}
	if _, err := repo.MCPGrant(ctx, "soulbeet", "u_owner"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("grant after delete = %v, want ErrNotFound", err)
	}
}

func TestMCPClientRoundTrip(t *testing.T) {
	repo := newScopedStore(t)
	ctx := context.Background()
	client := store.MCPClient{
		Server:      "soulbeet",
		ClientID:    "dcr_1",
		RedirectURI: "https://flo.home/api/mcp/oauth/callback",
		CreatedAt:   time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC),
	}
	if err := repo.SaveMCPClient(ctx, client); err != nil {
		t.Fatalf("save client: %v", err)
	}
	loaded, err := repo.MCPClient(ctx, "soulbeet")
	if err != nil {
		t.Fatalf("load client: %v", err)
	}
	if loaded.ClientID != "dcr_1" || loaded.RedirectURI != client.RedirectURI {
		t.Fatalf("loaded client = %+v", loaded)
	}
	if !loaded.CreatedAt.Equal(client.CreatedAt) {
		t.Fatalf("created_at = %v", loaded.CreatedAt)
	}
}

func TestMCPGrantsAreScopedPerUser(t *testing.T) {
	repo := newScopedStore(t)
	ctx := context.Background()
	if err := repo.SaveMCPGrant(ctx, mcpGrantFixture(time.Now().UTC())); err != nil {
		t.Fatalf("save owner grant: %v", err)
	}
	if _, err := repo.MCPGrant(ctx, "soulbeet", "u_wife"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("wife grant = %v, want ErrNotFound", err)
	}
}

func mcpGrantFixture(created time.Time) store.MCPGrant {
	expires := created.Add(time.Hour)
	return store.MCPGrant{
		Server:        "soulbeet",
		UserID:        "u_owner",
		ClientID:      "dcr_1",
		RedirectURI:   "https://flo.home/api/mcp/oauth/callback",
		Scope:         "soulful offline_access",
		Resource:      "https://music.home/mcp",
		TokenEndpoint: "https://music.home/oauth/token",
		AccessToken:   []byte("cipher-a"),
		RefreshToken:  []byte("cipher-r1"),
		ExpiresAt:     expires,
		CreatedAt:     created,
		UpdatedAt:     created,
	}
}
