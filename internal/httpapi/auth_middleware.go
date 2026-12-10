package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
)

const (
	// SessionCookieName is the only HTTP transport for a session id.
	SessionCookieName = "flo_session"
	// DeviceHeader binds every authenticated request to the session device.
	DeviceHeader = "X-Flo-Device"

	authSessionContextKey = "flo.auth.session"
	maxDeviceIDLength     = 256
)

var (
	errSessionUnauthenticated = errors.New("session unauthenticated")
	errDeviceMismatch         = errors.New("session device mismatch")
)

// RequireSession validates the flo_session cookie, TTL, and X-Flo-Device header
// and stores the resulting AuthSession in the gin context.
func RequireSession(st *store.Store) gin.HandlerFunc {
	return requireSession(st, time.Now)
}

func requireSession(st *store.Store, now func() time.Time) gin.HandlerFunc {
	return func(c *gin.Context) {
		if st == nil {
			writeAPIError(c, http.StatusServiceUnavailable, "auth_unavailable", "authentication is not configured")
			return
		}
		sess, err := loadRequestSession(c, st, now)
		if err != nil {
			if errors.Is(err, errDeviceMismatch) {
				writeAPIError(c, http.StatusUnauthorized, "device_mismatch", "device does not match this session")
				return
			}
			writeAPIError(c, http.StatusUnauthorized, "unauthenticated", "a valid session is required")
			return
		}
		c.Set(authSessionContextKey, sess)
		c.Next()
	}
}

// RequireMember rejects guest sessions from member-only endpoints.
func RequireMember() gin.HandlerFunc {
	return func(c *gin.Context) {
		sess, ok := SessionFrom(c)
		// Allows is authoritative for role gating; expiry is enforced by
		// RequireSession before this middleware runs.
		if !ok || !sess.Allows(false) {
			writeAPIError(c, http.StatusForbidden, "guest_history_denied", "guests cannot read private history")
			return
		}
		c.Next()
	}
}

// RequireOwner rejects every session whose account role is not owner. It runs
// after RequireSession, which enforces TTL and device binding.
func RequireOwner() gin.HandlerFunc {
	return func(c *gin.Context) {
		sess, ok := SessionFrom(c)
		if !ok {
			writeAPIError(c, http.StatusUnauthorized, "unauthenticated", "a valid session is required")
			return
		}
		if sess.Role != auth.RoleOwner {
			writeAPIError(c, http.StatusForbidden, "admin_forbidden", "owner role is required")
			return
		}
		c.Next()
	}
}

// RequireElevation rejects an owner session that has not unlocked the settings
// panel within ttl with its PIN.
func RequireElevation(ttl time.Duration) gin.HandlerFunc {
	return requireElevationAt(ttl, time.Now)
}

func requireElevationAt(ttl time.Duration, now func() time.Time) gin.HandlerFunc {
	return func(c *gin.Context) {
		sess, ok := SessionFrom(c)
		if !ok {
			writeAPIError(c, http.StatusUnauthorized, "unauthenticated", "a valid session is required")
			return
		}
		if !sess.AllowsElevated(ttl, now()) {
			writeAPIError(c, http.StatusForbidden, "elevation_required", "re-enter the owner PIN to unlock settings")
			return
		}
		c.Next()
	}
}

// SessionFrom returns the validated session attached by RequireSession.
func SessionFrom(c *gin.Context) (auth.AuthSession, bool) {
	value, ok := c.Get(authSessionContextKey)
	if !ok {
		return auth.AuthSession{}, false
	}
	sess, ok := value.(auth.AuthSession)
	return sess, ok
}

func loadRequestSession(c *gin.Context, st *store.Store, now func() time.Time) (auth.AuthSession, error) {
	return loadSession(c, st, now, true)
}

// loadCookieSession validates only the flo_session cookie and its TTL. The
// streamed-track route uses it because the browser plays audio.src without
// custom headers; the signed query token supplies the device binding instead.
func loadCookieSession(c *gin.Context, st *store.Store, now func() time.Time) (auth.AuthSession, error) {
	return loadSession(c, st, now, false)
}

func loadSession(c *gin.Context, st *store.Store, now func() time.Time, requireDevice bool) (auth.AuthSession, error) {
	cookie, err := c.Request.Cookie(SessionCookieName)
	if err != nil || strings.TrimSpace(cookie.Value) == "" {
		return auth.AuthSession{}, errSessionUnauthenticated
	}
	deviceID := ""
	if requireDevice {
		deviceID = strings.TrimSpace(c.GetHeader(DeviceHeader))
		if deviceID == "" || len(deviceID) > maxDeviceIDLength {
			return auth.AuthSession{}, errDeviceMismatch
		}
	}
	return validateSessionID(c.Request.Context(), st, cookie.Value, deviceID, now())
}

// validateSessionID loads a session, enforces TTL and (when deviceID is
// supplied) device binding, and maps it to the auth layer contract. Expired
// rows are deleted lazily. An empty deviceID skips the binding check: only the
// streamed-track route does that, and its signed token carries the device.
func validateSessionID(ctx context.Context, st *store.Store, id, deviceID string, now time.Time) (auth.AuthSession, error) {
	row, err := st.SessionByID(ctx, id)
	if err != nil {
		return auth.AuthSession{}, errSessionUnauthenticated
	}
	if !now.Before(row.ExpiresAt) {
		_ = st.DeleteSession(ctx, id)
		return auth.AuthSession{}, errSessionUnauthenticated
	}
	if deviceID != "" && row.DeviceID != deviceID {
		return auth.AuthSession{}, errDeviceMismatch
	}
	return auth.AuthSession{
		ID:              row.ID,
		UserID:          row.UserID,
		Role:            row.Role,
		DeviceID:        row.DeviceID,
		Mode:            row.Mode,
		ExpiresAt:       row.ExpiresAt,
		AuthorizedAt:    row.AuthorizedAt,
		ElevatedAt:      row.ElevatedAt,
		Admin:           row.Admin,
		AdminElevatedAt: row.AdminElevatedAt,
	}, nil
}

// writeAPIError emits the canonical {error:{code,message,requestId}} body.
func writeAPIError(c *gin.Context, status int, code, message string) {
	c.AbortWithStatusJSON(status, gin.H{
		"error": gin.H{
			"code":      code,
			"message":   message,
			"requestId": newRequestID(),
		},
	})
}
