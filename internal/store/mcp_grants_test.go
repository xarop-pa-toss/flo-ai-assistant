package store_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
)

func TestMCPGrantRoundTripAndReplace(t *testing.T) {
	repo := newScopedStore(t)
	ctx := context.Background()
	expiry := time.Now().UTC().Add(time.Hour).Truncate(time.Second)

	if _, err := repo.MCPGrant(ctx, "u_owner"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("absent grant error = %v; want ErrNotFound", err)
	}
	grant := store.MCPGrant{
		UserID:       "u_owner",
		ServerURL:    "https://music.home/mcp",
		ClientID:     "dcr_first",
		AccessToken:  []byte("sealed-access"),
		RefreshToken: []byte("sealed-refresh"),
		TokenExpiry:  expiry,
		Scope:        "soulful offline_access",
	}
	if err := repo.SaveMCPGrant(ctx, grant); err != nil {
		t.Fatalf("save grant: %v", err)
	}
	got, err := repo.MCPGrant(ctx, "u_owner")
	if err != nil {
		t.Fatalf("read grant: %v", err)
	}
	if got.ServerURL != grant.ServerURL || got.ClientID != grant.ClientID {
		t.Fatalf("grant endpoints = %q/%q; want %q/%q", got.ServerURL, got.ClientID, grant.ServerURL, grant.ClientID)
	}
	if string(got.AccessToken) != "sealed-access" || string(got.RefreshToken) != "sealed-refresh" {
		t.Fatalf("grant tokens = %q/%q; want the stored ciphertext", got.AccessToken, got.RefreshToken)
	}
	if !got.TokenExpiry.Equal(expiry) {
		t.Fatalf("grant expiry = %s; want %s", got.TokenExpiry, expiry)
	}
	if _, err := repo.MCPGrant(ctx, "u_wife"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("wife grant error = %v; want ErrNotFound", err)
	}

	grant.ClientID = "dcr_second"
	grant.AccessToken = []byte("sealed-access-2")
	grant.RefreshToken = nil
	if err := repo.SaveMCPGrant(ctx, grant); err != nil {
		t.Fatalf("replace grant: %v", err)
	}
	got, err = repo.MCPGrant(ctx, "u_owner")
	if err != nil {
		t.Fatalf("read replaced grant: %v", err)
	}
	if got.ClientID != "dcr_second" || string(got.AccessToken) != "sealed-access-2" {
		t.Fatalf("replaced grant = %q/%q; want the second values", got.ClientID, got.AccessToken)
	}
	if len(got.RefreshToken) != 0 {
		t.Fatalf("replaced refresh token = %q; want empty", got.RefreshToken)
	}
}

func TestMCPGrantValidationAndDelete(t *testing.T) {
	repo := newScopedStore(t)
	ctx := context.Background()
	base := store.MCPGrant{
		UserID: "u_owner", ServerURL: "https://music.home/mcp", ClientID: "dcr_x",
		AccessToken: []byte("token"), TokenExpiry: time.Now().UTC(),
	}

	missingUser := base
	missingUser.UserID = " "
	if err := repo.SaveMCPGrant(ctx, missingUser); err == nil {
		t.Fatal("save without user id succeeded")
	}
	missingEndpoint := base
	missingEndpoint.ServerURL = ""
	if err := repo.SaveMCPGrant(ctx, missingEndpoint); err == nil {
		t.Fatal("save without server url succeeded")
	}
	missingClient := base
	missingClient.ClientID = ""
	if err := repo.SaveMCPGrant(ctx, missingClient); err == nil {
		t.Fatal("save without client id succeeded")
	}
	missingToken := base
	missingToken.AccessToken = nil
	if err := repo.SaveMCPGrant(ctx, missingToken); err == nil {
		t.Fatal("save without access token succeeded")
	}

	if err := repo.SaveMCPGrant(ctx, base); err != nil {
		t.Fatalf("save grant: %v", err)
	}
	if err := repo.DeleteMCPGrant(ctx, "u_owner"); err != nil {
		t.Fatalf("delete grant: %v", err)
	}
	if _, err := repo.MCPGrant(ctx, "u_owner"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("grant after delete error = %v; want ErrNotFound", err)
	}
	if err := repo.DeleteMCPGrant(ctx, "u_owner"); err != nil {
		t.Fatalf("repeated delete = %v; want nil", err)
	}
}

func TestMCPPendingIsConsumedOnce(t *testing.T) {
	repo := newScopedStore(t)
	ctx := context.Background()
	pending := store.MCPPending{
		State:       "state-one",
		UserID:      "u_owner",
		ServerURL:   "https://music.home/mcp",
		ClientID:    "dcr_x",
		RedirectURI: "https://flo.home/api/mcp/oauth/callback",
		ResourceURL: "https://music.home/mcp",
		Verifier:    []byte("sealed-verifier"),
		CreatedAt:   time.Now().UTC().Truncate(time.Second),
	}
	if err := repo.SaveMCPPending(ctx, pending); err != nil {
		t.Fatalf("save pending: %v", err)
	}
	got, err := repo.TakeMCPPending(ctx, "state-one")
	if err != nil {
		t.Fatalf("take pending: %v", err)
	}
	if got.UserID != "u_owner" || string(got.Verifier) != "sealed-verifier" || got.ResourceURL != pending.ResourceURL {
		t.Fatalf("taken pending = %+v; want the saved flight", got)
	}
	if !got.CreatedAt.Equal(pending.CreatedAt) {
		t.Fatalf("pending created at = %s; want %s", got.CreatedAt, pending.CreatedAt)
	}
	if _, err := repo.TakeMCPPending(ctx, "state-one"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("second take error = %v; want ErrNotFound", err)
	}
	if _, err := repo.TakeMCPPending(ctx, "  "); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("blank take error = %v; want ErrNotFound", err)
	}
}

func TestMCPPendingReplacesEarlierFlightForUser(t *testing.T) {
	repo := newScopedStore(t)
	ctx := context.Background()
	for _, state := range []string{"state-one", "state-two"} {
		if err := repo.SaveMCPPending(ctx, store.MCPPending{
			State: state, UserID: "u_owner", ServerURL: "https://music.home/mcp",
			ClientID: "dcr_x", RedirectURI: "https://flo.home/api/mcp/oauth/callback",
			ResourceURL: "https://music.home/mcp", Verifier: []byte("sealed"),
		}); err != nil {
			t.Fatalf("save pending %s: %v", state, err)
		}
	}
	if _, err := repo.TakeMCPPending(ctx, "state-one"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("stale pending error = %v; want ErrNotFound", err)
	}
	if _, err := repo.TakeMCPPending(ctx, "state-two"); err != nil {
		t.Fatalf("current pending take: %v", err)
	}
}

func TestPruneMCPPendingKeepsRecentFlights(t *testing.T) {
	repo := newScopedStore(t)
	ctx := context.Background()
	old := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Second)
	recent := time.Now().UTC().Truncate(time.Second)
	for _, flight := range []struct {
		state   string
		created time.Time
	}{{"state-old", old}, {"state-recent", recent}} {
		if err := repo.SaveMCPPending(ctx, store.MCPPending{
			State: flight.state, UserID: "u_owner", ServerURL: "https://music.home/mcp",
			ClientID: "dcr_x", RedirectURI: "https://flo.home/api/mcp/oauth/callback",
			ResourceURL: "https://music.home/mcp", Verifier: []byte("sealed"), CreatedAt: flight.created,
		}); err != nil {
			t.Fatalf("save pending %s: %v", flight.state, err)
		}
	}
	// Two flights for the same user replace each other, so the stale one is
	// seeded for a different user to exercise the cutoff itself.
	if err := repo.SaveMCPPending(ctx, store.MCPPending{
		State: "state-old", UserID: "u_wife", ServerURL: "https://music.home/mcp",
		ClientID: "dcr_x", RedirectURI: "https://flo.home/api/mcp/oauth/callback",
		ResourceURL: "https://music.home/mcp", Verifier: []byte("sealed"), CreatedAt: old,
	}); err != nil {
		t.Fatalf("save old pending: %v", err)
	}
	if err := repo.PruneMCPPending(ctx, time.Now().UTC().Add(-time.Hour)); err != nil {
		t.Fatalf("prune pending: %v", err)
	}
	if _, err := repo.TakeMCPPending(ctx, "state-old"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("old pending error = %v; want ErrNotFound", err)
	}
	if _, err := repo.TakeMCPPending(ctx, "state-recent"); err != nil {
		t.Fatalf("recent pending take: %v", err)
	}
}
