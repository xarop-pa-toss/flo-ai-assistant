package store

import (
	"testing"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
)

func TestBootstrapUsersCreatesHashedHouseholdOnce(t *testing.T) {
	st, ctx := openTestStore(t)
	users := []BootstrapUser{
		{ID: "u_owner", DisplayName: "Owner", Role: auth.RoleOwner, PIN: "4821"},
		{ID: "u_wife", DisplayName: "Wife", Role: auth.RoleWife, PIN: "7392"},
	}
	if _, err := BootstrapUsers(ctx, st, users); err != nil {
		t.Fatalf("BootstrapUsers: %v", err)
	}
	if n, err := st.CountUsers(ctx); err != nil || n != 2 {
		t.Fatalf("CountUsers = (%d, %v), want (2, nil)", n, err)
	}
	for _, u := range users {
		got, err := st.UserByID(ctx, u.ID)
		if err != nil {
			t.Fatalf("UserByID %s: %v", u.ID, err)
		}
		if got.DisplayName != u.DisplayName || got.Role != u.Role {
			t.Fatalf("user %s = %+v", u.ID, got)
		}
		if got.PINHash == u.PIN || len(got.PINHash) < 20 {
			t.Fatalf("user %s PIN was not hashed", u.ID)
		}
		ok, err := auth.VerifyPIN(got.PINHash, u.PIN)
		if err != nil || !ok {
			t.Fatalf("bootstrap hash for %s does not verify: (%v, %v)", u.ID, ok, err)
		}
	}

	// Idempotent: a second startup must not duplicate or rewrite users.
	if _, err := BootstrapUsers(ctx, st, users); err != nil {
		t.Fatalf("second BootstrapUsers: %v", err)
	}
	if n, _ := st.CountUsers(ctx); n != 2 {
		t.Fatalf("second bootstrap user count = %d, want 2", n)
	}
}

func TestBootstrapRejectsInvalidPIN(t *testing.T) {
	st, ctx := openTestStore(t)
	_, err := BootstrapUsers(ctx, st, []BootstrapUser{
		{ID: "u_owner", DisplayName: "Owner", Role: auth.RoleOwner, PIN: "12"},
	})
	if err == nil {
		t.Fatal("BootstrapUsers accepted a 2-digit PIN")
	}
	if n, _ := st.CountUsers(ctx); n != 0 {
		t.Fatalf("user count after failed bootstrap = %d, want 0", n)
	}
}

func TestBootstrapWithNoPinsCreatesNothing(t *testing.T) {
	st, ctx := openTestStore(t)
	if _, err := BootstrapUsers(ctx, st, nil); err != nil {
		t.Fatalf("BootstrapUsers empty: %v", err)
	}
	if n, _ := st.CountUsers(ctx); n != 0 {
		t.Fatalf("user count = %d, want 0", n)
	}
}
