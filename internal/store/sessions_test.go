package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func openTestStore(t *testing.T) (*Store, context.Context) {
	t.Helper()
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "sessions.sqlite"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return New(db), ctx
}

func TestSessionStoreTTLReuseAndDelete(t *testing.T) {
	st, ctx := openTestStore(t)
	if err := st.CreateUser(ctx, User{ID: "u_owner", DisplayName: "Owner", Role: "owner", PINHash: "unused"}); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}

	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	sess := Session{
		ID: "sess_1", UserID: "u_owner", DeviceID: "tablet", Mode: "dialogue",
		ExpiresAt: now.Add(time.Hour), AuthorizedAt: now, CreatedAt: now,
	}
	if err := st.CreateSession(ctx, sess); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	got, err := st.SessionByID(ctx, sess.ID)
	if err != nil {
		t.Fatalf("SessionByID: %v", err)
	}
	if got.Role != "owner" || got.UserID != "u_owner" || got.DeviceID != "tablet" {
		t.Fatalf("SessionByID = %+v, want owner/u_owner/tablet", got)
	}

	// Within TTL: the same user+device+mode resumes the row.
	reused, err := st.SessionForUserDevice(ctx, "u_owner", "tablet", "dialogue", now.Add(30*time.Minute))
	if err != nil {
		t.Fatalf("SessionForUserDevice within TTL: %v", err)
	}
	if reused.ID != sess.ID {
		t.Fatalf("reused session id = %q, want %q", reused.ID, sess.ID)
	}

	// Expiry is enforced even if the row still exists.
	if _, err := st.SessionForUserDevice(ctx, "u_owner", "tablet", "dialogue", now.Add(2*time.Hour)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("SessionForUserDevice after TTL error = %v, want ErrNotFound", err)
	}

	if err := st.TouchSession(ctx, sess.ID, now.Add(3*time.Hour), now.Add(time.Hour)); err != nil {
		t.Fatalf("TouchSession: %v", err)
	}
	touched, err := st.SessionByID(ctx, sess.ID)
	if err != nil {
		t.Fatalf("SessionByID after touch: %v", err)
	}
	if !touched.ExpiresAt.Equal(now.Add(3*time.Hour)) || !touched.AuthorizedAt.Equal(now.Add(time.Hour)) {
		t.Fatalf("touched = %+v, want extended expiry/authorizedAt", touched)
	}

	if err := st.DeleteSessionsForUser(ctx, "u_owner"); err != nil {
		t.Fatalf("DeleteSessionsForUser: %v", err)
	}
	if _, err := st.SessionByID(ctx, sess.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("SessionByID after delete error = %v, want ErrNotFound", err)
	}
}

func TestGuestSessionHasNullOrphanUserAndExpirySweep(t *testing.T) {
	st, ctx := openTestStore(t)
	now := time.Now().UTC()
	guest := Session{ID: "sess_guest", DeviceID: "tablet", Mode: "open", ExpiresAt: now.Add(time.Hour), AuthorizedAt: now, CreatedAt: now}
	if err := st.CreateSession(ctx, guest); err != nil {
		t.Fatalf("CreateSession guest: %v", err)
	}
	got, err := st.SessionByID(ctx, guest.ID)
	if err != nil {
		t.Fatalf("SessionByID guest: %v", err)
	}
	if got.UserID != "" || got.Role != "guest" {
		t.Fatalf("guest session = %+v, want empty user and role guest", got)
	}

	if _, err := st.DeleteExpiredSessions(ctx, now.Add(2*time.Hour)); err != nil {
		t.Fatalf("DeleteExpiredSessions: %v", err)
	}
	if _, err := st.SessionByID(ctx, guest.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired guest session survived sweep: %v", err)
	}
}

func TestNewIDFailsClosedWithoutEntropy(t *testing.T) {
	original := randomRead
	randomRead = func([]byte) (int, error) { return 0, errors.New("entropy unavailable") }
	t.Cleanup(func() { randomRead = original })

	id, err := newID("sess")
	if err == nil || id != "" {
		t.Fatalf("newID() = (%q, %v), want empty id and error", id, err)
	}
}
