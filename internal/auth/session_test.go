package auth

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestAuthSessionAllowsAt(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name    string
		session AuthSession
		private bool
		want    bool
	}{
		{
			name: "guest_denied_non_private",
			session: AuthSession{
				ID:           "s1",
				UserID:       "guest",
				Role:         RoleGuest,
				ExpiresAt:    now.Add(time.Hour),
				AuthorizedAt: now,
			},
			private: false,
			want:    false,
		},
		{
			name: "guest_denied_private",
			session: AuthSession{
				ID:           "s2",
				UserID:       "guest",
				Role:         RoleGuest,
				ExpiresAt:    now.Add(time.Hour),
				AuthorizedAt: now,
			},
			private: true,
			want:    false,
		},
		{
			name: "owner_recognition_only_denied_private",
			session: AuthSession{
				ID:        "s3",
				UserID:    "u_owner",
				Role:      RoleOwner,
				ExpiresAt: now.Add(time.Hour),
				// AuthorizedAt intentionally zero: recognition is a hint, never auth.
			},
			private: true,
			want:    false,
		},
		{
			name: "owner_recognition_only_allowed_non_private",
			session: AuthSession{
				ID:        "s4",
				UserID:    "u_owner",
				Role:      RoleOwner,
				ExpiresAt: now.Add(time.Hour),
			},
			private: false,
			want:    true,
		},
		{
			name: "owner_authorized_within_ttl_allowed_private",
			session: AuthSession{
				ID:           "s5",
				UserID:       "u_owner",
				Role:         RoleOwner,
				ExpiresAt:    now.Add(time.Hour),
				AuthorizedAt: now.Add(-5 * time.Minute),
			},
			private: true,
			want:    true,
		},
		{
			name: "wife_authorized_expired_denied_private",
			session: AuthSession{
				ID:           "s6",
				UserID:       "u_wife",
				Role:         RoleWife,
				ExpiresAt:    now,
				AuthorizedAt: now.Add(-time.Hour),
			},
			private: true,
			want:    false,
		},
		{
			name:    "empty_role_denied",
			session: AuthSession{ID: "s7", UserID: "u_owner", ExpiresAt: now.Add(time.Hour), AuthorizedAt: now},
			private: false,
			want:    false,
		},
		{
			name: "unknown_role_denied_non_private",
			session: AuthSession{
				ID:           "s8",
				UserID:       "u_admin",
				Role:         "admin",
				ExpiresAt:    now.Add(time.Hour),
				AuthorizedAt: now,
			},
			private: false,
			want:    false,
		},
		{
			name: "unknown_role_denied_private",
			session: AuthSession{
				ID:           "s9",
				UserID:       "u_admin",
				Role:         "admin",
				ExpiresAt:    now.Add(time.Hour),
				AuthorizedAt: now,
			},
			private: true,
			want:    false,
		},
		{
			name: "future_authorized_at_denied_private",
			session: AuthSession{
				ID:           "s10",
				UserID:       "u_owner",
				Role:         RoleOwner,
				ExpiresAt:    now.Add(time.Hour),
				AuthorizedAt: now.Add(time.Minute),
			},
			private: true,
			want:    false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.session.AllowsAt(tc.private, now); got != tc.want {
				t.Fatalf("AllowsAt(%t) = %t, want %t", tc.private, got, tc.want)
			}
		})
	}
}

func TestAuthSessionCanResume(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

	ownerSession := AuthSession{
		ID:           "sess_1",
		UserID:       "u_owner",
		Role:         RoleOwner,
		DeviceID:     "surface-1",
		Mode:         ModeDialogue,
		ExpiresAt:    now.Add(30 * time.Minute),
		AuthorizedAt: now.Add(-30 * time.Minute),
	}

	if !ownerSession.CanResume("u_owner", now) {
		t.Fatal("same recognized user within TTL must be able to resume")
	}
	if ownerSession.CanResume("u_wife", now) {
		t.Fatal("different recognized user must invalidate session resume")
	}
	if ownerSession.CanResume("u_owner", now.Add(30*time.Minute)) {
		t.Fatal("expired session must not resume")
	}
	if ownerSession.CanResume("", now) {
		t.Fatal("empty recognized user must not resume")
	}

	unauthSession := ownerSession
	unauthSession.AuthorizedAt = time.Time{}
	if unauthSession.CanResume("u_owner", now) {
		t.Fatal("session without AuthorizedAt must not resume")
	}

	guestSession := ownerSession
	guestSession.Role = RoleGuest
	if guestSession.CanResume("u_owner", now) {
		t.Fatal("guest session must never resume")
	}
}

func TestAuthSessionJSONContract(t *testing.T) {
	ts := time.Date(2026, 12, 2, 13, 0, 0, 0, time.UTC)
	s := AuthSession{
		ID:           "sess_42",
		UserID:       "u_owner",
		Role:         RoleOwner,
		DeviceID:     "dev_1",
		Mode:         ModeOpen,
		ExpiresAt:    ts,
		AuthorizedAt: ts.Add(-time.Hour),
	}

	raw, err := json.Marshal(s)
	if err != nil {
		t.Fatalf("marshal failed: %v", err)
	}

	want := `{"userId":"u_owner","role":"owner","deviceId":"dev_1","mode":"open","expiresAt":"2026-12-02T13:00:00Z","authorizedAt":"2026-12-02T12:00:00Z","admin":false}`
	if string(raw) != want {
		t.Fatalf("json = %s, want %s", string(raw), want)
	}
	// Negative assertions: the bearer id must never be serializable.
	if strings.Contains(string(raw), `"id"`) || strings.Contains(string(raw), s.ID) {
		t.Fatalf("json exposes the session id: %s", string(raw))
	}
}

func TestGuestSessionIsNeverAuthorized(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	guest := AuthSession{
		ID:        "sess_guest",
		Role:      RoleGuest,
		DeviceID:  "tablet",
		Mode:      ModeOpen,
		ExpiresAt: now.Add(time.Hour),
		// AuthorizedAt is zero: guests are never authorized.
	}
	if guest.Allows(true) {
		t.Fatal("guest Allows(true) = true, want false")
	}
	if guest.Allows(false) {
		t.Fatal("guest Allows(false) = true, want false")
	}
	if !guest.AuthorizedAt.IsZero() {
		t.Fatalf("guest AuthorizedAt = %v, want zero", guest.AuthorizedAt)
	}
}

func TestExpiredSessionDeniesPrivateAccess(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	sess := AuthSession{
		ID:           "sess_1",
		UserID:       "u_owner",
		Role:         RoleOwner,
		DeviceID:     "tablet",
		Mode:         ModeDialogue,
		ExpiresAt:    now,
		AuthorizedAt: now.Add(-time.Minute),
	}
	if sess.Allows(true) {
		t.Fatal("expired session Allows(true) = true, want false")
	}
}

func TestAllowsElevated(t *testing.T) {
	now := time.Date(2026, 5, 14, 12, 0, 0, 0, time.UTC)
	ttl := 15 * time.Minute

	cases := []struct {
		name  string
		sess  AuthSession
		ttl   time.Duration
		now   time.Time
		allow bool
	}{
		{"owner just elevated", AuthSession{Role: RoleOwner, ElevatedAt: now.Add(-time.Minute)}, ttl, now, true},
		{"owner at boundary end", AuthSession{Role: RoleOwner, ElevatedAt: now.Add(-ttl)}, ttl, now, false},
		{"owner expired", AuthSession{Role: RoleOwner, ElevatedAt: now.Add(-ttl - time.Second)}, ttl, now, false},
		{"owner never elevated", AuthSession{Role: RoleOwner}, ttl, now, false},
		{"owner elevated in the future", AuthSession{Role: RoleOwner, ElevatedAt: now.Add(time.Minute)}, ttl, now, false},
		{"wife elevated", AuthSession{Role: RoleWife, ElevatedAt: now}, ttl, now, false},
		{"guest elevated", AuthSession{Role: RoleGuest, ElevatedAt: now}, ttl, now, false},
		{"zero ttl disables elevation", AuthSession{Role: RoleOwner, ElevatedAt: now}, 0, now, false},
	}
	for _, tc := range cases {
		if got := tc.sess.AllowsElevated(tc.ttl, tc.now); got != tc.allow {
			t.Errorf("%s: AllowsElevated = %v, want %v", tc.name, got, tc.allow)
		}
	}
}

func TestAllowsAdminRequiresCapabilityAndFreshElevation(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	base := AuthSession{
		UserID:          "u_owner",
		Role:            RoleOwner,
		ExpiresAt:       now.Add(time.Hour),
		Admin:           true,
		AdminElevatedAt: now.Add(-time.Minute),
	}
	if !base.AllowsAdmin(now) {
		t.Fatal("fresh admin elevation should allow admin")
	}
	if base.AllowsAdminWithin(0, now) {
		t.Fatal("zero ttl must never allow admin")
	}
	if base.AllowsAdminWithin(time.Minute, now.Add(time.Second)) {
		t.Fatal("elevation past its ttl must not allow admin")
	}
	notAdmin := base
	notAdmin.Admin = false
	if notAdmin.AllowsAdmin(now) {
		t.Fatal("session without the admin capability must not allow admin")
	}
	notElevated := base
	notElevated.AdminElevatedAt = time.Time{}
	if notElevated.AllowsAdmin(now) {
		t.Fatal("zero AdminElevatedAt must never allow admin")
	}
	expired := base
	expired.ExpiresAt = now.Add(-time.Second)
	if expired.AllowsAdmin(now) {
		t.Fatal("expired session must not allow admin")
	}
	guest := base
	guest.Role = RoleGuest
	if guest.AllowsAdmin(now) {
		t.Fatal("guest session must never allow admin")
	}
}
