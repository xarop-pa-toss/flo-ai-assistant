package store_test

import (
	"context"
	"testing"
)

func TestMusicGainAbsentUntilSet(t *testing.T) {
	repo := newScopedStore(t)
	ctx := context.Background()

	percent, ok, err := repo.MusicGain(ctx, "u_owner")
	if err != nil {
		t.Fatalf("read absent gain: %v", err)
	}
	if ok || percent != 0 {
		t.Fatalf("absent gain = %d, %v; want 0, false", percent, ok)
	}
}

func TestMusicGainRoundTripAndOverwrite(t *testing.T) {
	repo := newScopedStore(t)
	ctx := context.Background()

	if err := repo.SetMusicGain(ctx, "u_owner", 20); err != nil {
		t.Fatalf("set gain: %v", err)
	}
	percent, ok, err := repo.MusicGain(ctx, "u_owner")
	if err != nil {
		t.Fatalf("read gain: %v", err)
	}
	if !ok || percent != 20 {
		t.Fatalf("gain = %d, %v; want 20, true", percent, ok)
	}

	if err := repo.SetMusicGain(ctx, "u_owner", 70); err != nil {
		t.Fatalf("overwrite gain: %v", err)
	}
	percent, ok, err = repo.MusicGain(ctx, "u_owner")
	if err != nil {
		t.Fatalf("read overwritten gain: %v", err)
	}
	if !ok || percent != 70 {
		t.Fatalf("overwritten gain = %d, %v; want 70, true", percent, ok)
	}
	if wife, ok, _ := repo.MusicGain(ctx, "u_wife"); ok || wife != 0 {
		t.Fatalf("wife gain = %d, %v; want 0, false", wife, ok)
	}
}

func TestMusicGainRejectsInvalidInput(t *testing.T) {
	repo := newScopedStore(t)
	ctx := context.Background()

	if err := repo.SetMusicGain(ctx, "u_owner", -1); err == nil {
		t.Error("percent below zero accepted")
	}
	if err := repo.SetMusicGain(ctx, "u_owner", 101); err == nil {
		t.Error("percent above 100 accepted")
	}
	if err := repo.SetMusicGain(ctx, " ", 50); err == nil {
		t.Error("empty user accepted on set")
	}
	if _, _, err := repo.MusicGain(ctx, " "); err == nil {
		t.Error("empty user accepted on read")
	}
}
