package store_test

import (
	"context"
	"testing"
)

func TestMusicFavouritesRoundTripAndIsolation(t *testing.T) {
	repo := newScopedStore(t)
	ctx := context.Background()

	first, err := repo.AddMusicFavourite(ctx, "u_owner", "somafm-groovesalad")
	if err != nil {
		t.Fatalf("add first: %v", err)
	}
	// Idempotent: the original timestamp is kept.
	again, err := repo.AddMusicFavourite(ctx, "u_owner", "somafm-groovesalad")
	if err != nil {
		t.Fatalf("add again: %v", err)
	}
	if !again.Equal(first) {
		t.Errorf("created_at changed on repeat: %v -> %v", first, again)
	}
	if _, err := repo.AddMusicFavourite(ctx, "u_owner", "somafm-dronezone"); err != nil {
		t.Fatalf("add second: %v", err)
	}
	if _, err := repo.AddMusicFavourite(ctx, "u_wife", "tsf"); err != nil {
		t.Fatalf("add wife: %v", err)
	}

	owner, err := repo.ListMusicFavourites(ctx, "u_owner")
	if err != nil {
		t.Fatalf("list owner: %v", err)
	}
	if len(owner) != 2 {
		t.Fatalf("owner favourites = %d, want 2: %+v", len(owner), owner)
	}
	wife, err := repo.ListMusicFavourites(ctx, "u_wife")
	if err != nil {
		t.Fatalf("list wife: %v", err)
	}
	if len(wife) != 1 || wife[0].SourceID != "tsf" {
		t.Fatalf("wife favourites = %+v, want only tsf", wife)
	}

	removed, err := repo.RemoveMusicFavourite(ctx, "u_owner", "somafm-groovesalad")
	if err != nil || !removed {
		t.Fatalf("remove = %v, %v; want true, nil", removed, err)
	}
	removed, err = repo.RemoveMusicFavourite(ctx, "u_owner", "somafm-groovesalad")
	if err != nil || removed {
		t.Fatalf("second remove = %v, %v; want false, nil", removed, err)
	}
	if kept, _ := repo.ListMusicFavourites(ctx, "u_owner"); len(kept) != 1 || kept[0].SourceID != "somafm-dronezone" {
		t.Fatalf("owner after remove = %+v", kept)
	}
}

func TestMusicFavouritesCascadeOnUserDelete(t *testing.T) {
	repo := newScopedStore(t)
	ctx := context.Background()
	if _, err := repo.AddMusicFavourite(ctx, "u_owner", "tsf"); err != nil {
		t.Fatalf("add: %v", err)
	}
	if _, err := repo.DB().ExecContext(ctx, `DELETE FROM users WHERE id = ?`, "u_owner"); err != nil {
		t.Fatalf("delete user: %v", err)
	}
	if got, err := repo.ListMusicFavourites(ctx, "u_owner"); err != nil || len(got) != 0 {
		t.Fatalf("favourites after cascade = %+v, %v", got, err)
	}
}

func TestMusicFavouritesRejectEmptyIDs(t *testing.T) {
	repo := newScopedStore(t)
	ctx := context.Background()
	if _, err := repo.AddMusicFavourite(ctx, "u_owner", " "); err == nil {
		t.Error("empty source accepted")
	}
	if _, err := repo.ListMusicFavourites(ctx, ""); err == nil {
		t.Error("empty user accepted")
	}
}
