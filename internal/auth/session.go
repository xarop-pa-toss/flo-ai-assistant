package auth

import "time"

const (
	RoleOwner = "owner"
	RoleWife  = "wife"
	RoleGuest = "guest"

	ModeDialogue = "dialogue"
	ModeOpen     = "open"

	// AdminElevationTTL is the compiled default admin elevation window. It is
	// deliberately shorter than the session TTL because admin is a separate,
	// narrower authority than being logged in.
	AdminElevationTTL = 10 * time.Minute
)

// AuthSession represents an authenticated or guest session bound to a device.
// Recognition hints must never populate AuthorizedAt; only PIN or phone-bound
// approval authorizes private access.
type AuthSession struct {
	// ID is the bearer credential carried only by the HttpOnly cookie. It must
	// never be serialized to JavaScript.
	ID           string    `json:"-"`
	UserID       string    `json:"userId"`
	Role         string    `json:"role"` // owner | wife | guest
	DeviceID     string    `json:"deviceId"`
	Mode         string    `json:"mode"` // dialogue | open
	ExpiresAt    time.Time `json:"expiresAt"`
	AuthorizedAt time.Time `json:"authorizedAt"`
	// ElevatedAt is when the owner last re-entered their PIN for the settings
	// panel. It is never serialized to JavaScript.
	ElevatedAt time.Time `json:"-"`
	// Admin is the users.is_admin capability. It is not a role: an admin still
	// has an ordinary owner/wife role for tools and history.
	Admin bool `json:"admin"`
	// AdminElevatedAt is when the admin PIN was last accepted. It is never
	// serialized to JavaScript.
	AdminElevatedAt time.Time `json:"-"`
}

// Allows reports whether the session is permitted to perform an action at the
// current time.
func (s AuthSession) Allows(private bool) bool {
	return s.AllowsAt(private, time.Now())
}

// AllowsAt reports whether the session is permitted to perform an action at now.
// Only explicit owner/wife roles are allowed; private actions additionally
// require a non-zero, non-future AuthorizedAt and an unexpired session.
func (s AuthSession) AllowsAt(private bool, now time.Time) bool {
	if s.Role != RoleOwner && s.Role != RoleWife {
		return false
	}
	if !private {
		return true
	}
	return !s.AuthorizedAt.IsZero() && !now.Before(s.AuthorizedAt) && now.Before(s.ExpiresAt)
}

// CanResume reports whether an existing authorized session can be reused when
// recognizedUserID addresses Flo at now. A different recognized person
// invalidates reuse, and guests or unauthorized sessions can never resume.
func (s AuthSession) CanResume(recognizedUserID string, now time.Time) bool {
	if !s.AllowsAt(true, now) {
		return false
	}
	return s.UserID != "" && recognizedUserID != "" && s.UserID == recognizedUserID
}

// AllowsElevated reports whether an owner session still holds a fresh PIN
// unlock. Only owners can elevate, and a zero ElevationAt never qualifies.
func (s AuthSession) AllowsElevated(ttl time.Duration, now time.Time) bool {
	if s.Role != RoleOwner || ttl <= 0 || s.ElevatedAt.IsZero() {
		return false
	}
	if now.Before(s.ElevatedAt) {
		return false
	}
	return now.Before(s.ElevatedAt.Add(ttl))
}

// AllowsAdmin reports whether this session may administer the household. It is
// independent of Allows(private): admin is a separate authority with its own
// PIN and a shorter window, and it still requires an unexpired session.
func (s AuthSession) AllowsAdmin(now time.Time) bool {
	return s.AllowsAdminWithin(AdminElevationTTL, now)
}

// AllowsAdminWithin is AllowsAdmin with an explicit elevation TTL, used by the
// HTTP layer when the household policy row overrides the compiled default.
func (s AuthSession) AllowsAdminWithin(ttl time.Duration, now time.Time) bool {
	// Admin is owner-only by policy; a guest or wife row with a stray
	// is_admin flag still cannot administer the household.
	if s.Role != RoleOwner || !s.Admin || ttl <= 0 || s.AdminElevatedAt.IsZero() {
		return false
	}
	if now.Before(s.AdminElevatedAt) {
		return false
	}
	return now.Before(s.AdminElevatedAt.Add(ttl)) && now.Before(s.ExpiresAt)
}
