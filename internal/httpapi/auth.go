package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/config"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/conversation"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
)

const (
	maxAuthBodyBytes = 4 << 10
	pinWindow        = 10 * time.Minute
	pinMaxFailures   = 5
	pinIPWindow      = 10 * time.Minute
	// The IP bucket is a secondary, much looser guard. It must not let one
	// LAN client lock every household member out, so it only trips after four
	// times the per-user budget of failures against existing account ids.
	pinIPMaxFailures = 4 * pinMaxFailures
	// Unknown user ids get a third, global bucket that is three times looser
	// than the per-IP one. It bounds id enumeration without ever charging a
	// real member's per-user or per-IP budget.
	pinUnknownMaxFailures = 3 * pinIPMaxFailures
	pinUnknownWindow      = 10 * time.Minute
	maxHistoryLimit       = 200
	defaultHistory        = 50
)

// decoyPINHash is verified for unknown user ids so an enumeration attempt
// costs the same argon2id work as a wrong PIN against a real account. The PIN
// behind it is random and never accepted.
var decoyPINHash = newDecoyPINHash()

func newDecoyPINHash() string {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return ""
	}
	pin := make([]byte, len(b))
	for i, v := range b {
		pin[i] = '0' + v%10
	}
	hash, err := auth.HashPIN(string(pin))
	if err != nil {
		return ""
	}
	return hash
}

// AuthHandlers owns the Phase 5 identity endpoints and the live auth validator.
type AuthHandlers struct {
	Store         *store.Store
	Conversations *conversation.Store
	TTL           time.Duration
	SecureCookies bool
	Now           func() time.Time

	limiter *pinLimiter
}

// NewAuthHandlers builds auth handlers from validated config.
func NewAuthHandlers(cfg config.Config, st *store.Store) *AuthHandlers {
	return NewAuthHandlersWithConversations(cfg, st, conversation.New(st))
}

// NewAuthHandlersWithConversations builds auth handlers with an injected
// conversation store (tests).
func NewAuthHandlersWithConversations(cfg config.Config, st *store.Store, conv *conversation.Store) *AuthHandlers {
	return &AuthHandlers{
		Store:         st,
		Conversations: conv,
		TTL:           cfg.AuthTTL,
		SecureCookies: cfg.SecureCookies,
		Now:           time.Now,
		limiter:       newPINLimiter(pinMaxFailures, pinWindow),
	}
}

func (h *AuthHandlers) now() time.Time {
	if h.Now != nil {
		return h.Now()
	}
	return time.Now()
}

// RequireSession returns the member middleware using this handler's clock.
func (h *AuthHandlers) RequireSession() gin.HandlerFunc {
	return requireSession(h.Store, h.now)
}

type userResponse struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
	Role        string `json:"role"`
}

// sessionView is the wire representation of a session. It deliberately omits
// AuthSession.ID: the bearer credential is carried only by the HttpOnly cookie
// and must never be readable by JavaScript.
type sessionView struct {
	UserID       string    `json:"userId"`
	Role         string    `json:"role"`
	DeviceID     string    `json:"deviceId"`
	Mode         string    `json:"mode"`
	ExpiresAt    time.Time `json:"expiresAt"`
	AuthorizedAt time.Time `json:"authorizedAt"`
}

func newSessionView(sess auth.AuthSession) sessionView {
	return sessionView{
		UserID:       sess.UserID,
		Role:         sess.Role,
		DeviceID:     sess.DeviceID,
		Mode:         sess.Mode,
		ExpiresAt:    sess.ExpiresAt,
		AuthorizedAt: sess.AuthorizedAt,
	}
}

type authResponse struct {
	Session sessionView   `json:"session"`
	User    *userResponse `json:"user"`
}

type authConfigResponse struct {
	TTLMinutes   int            `json:"ttlMinutes"`
	Users        []userResponse `json:"users"`
	GuestAllowed bool           `json:"guestAllowed"`
}

type pinRequest struct {
	UserID   string `json:"userId"`
	DeviceID string `json:"deviceId"`
	PIN      string `json:"pin"`
	Mode     string `json:"mode"`
}

type guestRequest struct {
	DeviceID string `json:"deviceId"`
	Mode     string `json:"mode"`
}

// Config handles GET /api/auth/config.
func (h *AuthHandlers) Config(c *gin.Context) {
	if h.Store == nil {
		writeAPIError(c, http.StatusServiceUnavailable, "auth_unavailable", "authentication is not configured")
		return
	}
	users, err := h.Store.ListUsers(c.Request.Context())
	if err != nil {
		writeAPIError(c, http.StatusInternalServerError, "internal_error", "could not load accounts")
		return
	}
	out := authConfigResponse{
		TTLMinutes:   int(h.TTL / time.Minute),
		Users:        make([]userResponse, 0, len(users)),
		GuestAllowed: true,
	}
	for _, u := range users {
		out.Users = append(out.Users, userResponse{ID: u.ID, DisplayName: u.DisplayName, Role: u.Role})
	}
	c.JSON(http.StatusOK, out)
}

// PIN handles POST /api/auth/pin.
func (h *AuthHandlers) PIN(c *gin.Context) {
	now := h.now()
	var req pinRequest
	if err := decodeAuthBody(c, &req); err != nil {
		writeAPIError(c, http.StatusBadRequest, "bad_request", "invalid request body")
		return
	}
	req.UserID = strings.TrimSpace(req.UserID)
	req.DeviceID = strings.TrimSpace(req.DeviceID)
	if req.UserID == "" || req.DeviceID == "" || len(req.DeviceID) > maxDeviceIDLength || !validMode(req.Mode) {
		writeAPIError(c, http.StatusBadRequest, "bad_request", "userId, deviceId, and mode are required")
		return
	}
	if auth.ValidatePIN(req.PIN) != nil {
		writeAPIError(c, http.StatusBadRequest, "bad_request", "pin must be 4 to 12 digits")
		return
	}

	clientIP := c.ClientIP()
	if retry := h.limiter.retryAfter(req.UserID, clientIP, now); retry > 0 {
		c.Header("Retry-After", strconv.Itoa(int(retry.Seconds()+0.999)))
		writeAPIError(c, http.StatusTooManyRequests, "too_many_attempts", "too many PIN attempts; try again later")
		return
	}

	// Unknown user ids are charged to their own global bucket so arbitrary
	// ids cannot grow the per-user map without bound, and so neither a real
	// member's per-user budget nor the household's shared per-IP budget is
	// spent by an enumeration attempt.
	u, err := h.Store.UserByID(c.Request.Context(), req.UserID)
	if err != nil {
		if retry := h.limiter.unknownRetryAfter(now); retry > 0 {
			c.Header("Retry-After", strconv.Itoa(int(retry.Seconds()+0.999)))
			writeAPIError(c, http.StatusTooManyRequests, "too_many_attempts", "too many PIN attempts; try again later")
			return
		}
		h.limiter.recordUnknownFailure(now)
		// Spend the same argon2id work as a wrong PIN against a real account
		// so response timing does not reveal whether the id exists.
		if decoyPINHash != "" {
			_, _ = auth.VerifyPIN(decoyPINHash, req.PIN)
		}
		writeAPIError(c, http.StatusUnauthorized, "invalid_pin", "PIN is incorrect")
		return
	}
	ok, verifyErr := auth.VerifyPIN(u.PINHash, req.PIN)
	if verifyErr != nil || !ok {
		h.limiter.recordFailure(req.UserID, clientIP, now)
		writeAPIError(c, http.StatusUnauthorized, "invalid_pin", "PIN is incorrect")
		return
	}
	h.limiter.reset(req.UserID)

	priorSessionID := ""
	if cookie, err := c.Request.Cookie(SessionCookieName); err == nil {
		priorSessionID = strings.TrimSpace(cookie.Value)
	}
	sess, err := h.issueMemberSession(c.Request.Context(), u, req.DeviceID, req.Mode, now, priorSessionID)
	if err != nil {
		writeAPIError(c, http.StatusInternalServerError, "internal_error", "could not create session")
		return
	}
	h.setSessionCookie(c, sess.ID, sess.ExpiresAt.Sub(now))
	c.JSON(http.StatusOK, authResponse{
		Session: newSessionView(sess),
		User:    &userResponse{ID: u.ID, DisplayName: u.DisplayName, Role: u.Role},
	})
}

// Guest handles POST /api/auth/guest.
func (h *AuthHandlers) Guest(c *gin.Context) {
	now := h.now()
	var req guestRequest
	if err := decodeAuthBody(c, &req); err != nil {
		writeAPIError(c, http.StatusBadRequest, "bad_request", "invalid request body")
		return
	}
	req.DeviceID = strings.TrimSpace(req.DeviceID)
	if req.DeviceID == "" || len(req.DeviceID) > maxDeviceIDLength || !validMode(req.Mode) {
		writeAPIError(c, http.StatusBadRequest, "bad_request", "deviceId and mode are required")
		return
	}

	// N4: guest login only replaces the caller's own cookie session. It must
	// never invalidate another person's authorization on the same device.
	if cookie, err := c.Request.Cookie(SessionCookieName); err == nil && strings.TrimSpace(cookie.Value) != "" {
		if err := h.Store.DeleteSession(c.Request.Context(), strings.TrimSpace(cookie.Value)); err != nil {
			writeAPIError(c, http.StatusInternalServerError, "internal_error", "could not create session")
			return
		}
	}
	sessionID, err := newSessionID()
	if err != nil {
		writeAPIError(c, http.StatusInternalServerError, "internal_error", "could not create session")
		return
	}
	sess := store.Session{
		ID:        sessionID,
		DeviceID:  req.DeviceID,
		Mode:      req.Mode,
		ExpiresAt: now.Add(h.TTL),
		// AuthorizedAt stays zero: a guest is never authorized for private data.
		CreatedAt: now,
	}
	if err := h.Store.CreateSession(c.Request.Context(), sess); err != nil {
		writeAPIError(c, http.StatusInternalServerError, "internal_error", "could not create session")
		return
	}
	h.setSessionCookie(c, sess.ID, h.TTL)
	c.JSON(http.StatusOK, authResponse{
		Session: newSessionView(auth.AuthSession{
			UserID:       "",
			Role:         auth.RoleGuest,
			DeviceID:     sess.DeviceID,
			Mode:         sess.Mode,
			ExpiresAt:    sess.ExpiresAt,
			AuthorizedAt: sess.AuthorizedAt,
		}),
		User: nil,
	})
}

// Session handles GET /api/auth/session. It runs behind RequireSession.
func (h *AuthHandlers) Session(c *gin.Context) {
	sess, ok := SessionFrom(c)
	if !ok {
		writeAPIError(c, http.StatusUnauthorized, "unauthenticated", "a valid session is required")
		return
	}
	resp := authResponse{Session: newSessionView(sess)}
	if sess.Role != auth.RoleGuest && sess.UserID != "" {
		u, err := h.Store.UserByID(c.Request.Context(), sess.UserID)
		if err != nil {
			writeAPIError(c, http.StatusUnauthorized, "unauthenticated", "account no longer exists")
			return
		}
		resp.User = &userResponse{ID: u.ID, DisplayName: u.DisplayName, Role: u.Role}
	}
	c.JSON(http.StatusOK, resp)
}

// Lock handles POST /api/auth/lock.
func (h *AuthHandlers) Lock(c *gin.Context) {
	if cookie, err := c.Request.Cookie(SessionCookieName); err == nil && strings.TrimSpace(cookie.Value) != "" {
		_ = h.Store.DeleteSession(c.Request.Context(), cookie.Value)
	}
	h.clearSessionCookie(c)
	c.Status(http.StatusNoContent)
}

// History handles GET /api/history for an authorized member.
func (h *AuthHandlers) History(c *gin.Context) {
	sess, ok := SessionFrom(c)
	if !ok {
		writeAPIError(c, http.StatusUnauthorized, "unauthenticated", "a valid session is required")
		return
	}
	// Allows is authoritative: guests (never authorized) and sessions without a
	// valid AuthorizedAt cannot read private history.
	if !sess.Allows(true) {
		if sess.Role == auth.RoleGuest || sess.UserID == "" {
			writeAPIError(c, http.StatusForbidden, "guest_history_denied", "guests cannot read private history")
			return
		}
		writeAPIError(c, http.StatusForbidden, "unauthorized", "this session is not authorized for private history")
		return
	}
	limit := defaultHistory
	if raw := strings.TrimSpace(c.Query("limit")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed <= 0 {
			writeAPIError(c, http.StatusBadRequest, "bad_request", "limit must be a positive integer")
			return
		}
		limit = parsed
		if limit > maxHistoryLimit {
			limit = maxHistoryLimit
		}
	}
	history, err := h.Conversations.Recent(c.Request.Context(), sess.UserID, limit)
	if err != nil {
		writeAPIError(c, http.StatusInternalServerError, "internal_error", "could not load history")
		return
	}
	c.JSON(http.StatusOK, history)
}

// ResetHistory handles DELETE /api/history: it drops the member's conversation
// for today, messages included, so a stuck thread can be abandoned. Other
// days' history is left alone, and the next turn opens a fresh conversation.
func (h *AuthHandlers) ResetHistory(c *gin.Context) {
	sess, ok := SessionFrom(c)
	if !ok {
		writeAPIError(c, http.StatusUnauthorized, "unauthenticated", "a valid session is required")
		return
	}
	if !sess.Allows(true) {
		if sess.Role == auth.RoleGuest || sess.UserID == "" {
			writeAPIError(c, http.StatusForbidden, "guest_history_denied", "guests cannot read private history")
			return
		}
		writeAPIError(c, http.StatusForbidden, "unauthorized", "this session is not authorized for private history")
		return
	}
	if h.Conversations == nil {
		writeAPIError(c, http.StatusInternalServerError, "internal_error", "could not reset the conversation")
		return
	}
	if _, err := h.Conversations.Reset(c.Request.Context(), sess.UserID); err != nil {
		writeAPIError(c, http.StatusInternalServerError, "internal_error", "could not reset the conversation")
		return
	}
	c.Status(http.StatusNoContent)
}

// LiveAuth validates a /live auth frame against real session storage. A
// sessionId in the frame wins when it resolves; otherwise the upgrade request's
// flo_session cookie is used. Both paths enforce device binding and TTL.
func (h *AuthHandlers) LiveAuth(ctx context.Context, r *http.Request, frame ClientFrame) (auth.AuthSession, error) {
	now := h.now()
	deviceID := strings.TrimSpace(frame.DeviceID)

	if strings.TrimSpace(frame.SessionID) != "" {
		sess, err := h.sessionFromID(ctx, frame.SessionID, now)
		if err == nil {
			if sess.DeviceID != deviceID {
				return auth.AuthSession{}, errDeviceMismatch
			}
			return sess, nil
		}
		if !errors.Is(err, errSessionUnauthenticated) {
			return auth.AuthSession{}, err
		}
		// Unresolved frame sessionId: fall through to the cookie.
	}

	if r == nil {
		return auth.AuthSession{}, errSessionUnauthenticated
	}
	cookie, err := r.Cookie(SessionCookieName)
	if err != nil || strings.TrimSpace(cookie.Value) == "" {
		return auth.AuthSession{}, errSessionUnauthenticated
	}
	sess, err := h.sessionFromID(ctx, cookie.Value, now)
	if err != nil {
		return auth.AuthSession{}, err
	}
	if sess.DeviceID != deviceID {
		return auth.AuthSession{}, errDeviceMismatch
	}
	return sess, nil
}

func (h *AuthHandlers) sessionFromID(ctx context.Context, id string, now time.Time) (auth.AuthSession, error) {
	row, err := h.Store.SessionByID(ctx, id)
	if err != nil {
		return auth.AuthSession{}, errSessionUnauthenticated
	}
	if !now.Before(row.ExpiresAt) {
		_ = h.Store.DeleteSession(ctx, id)
		return auth.AuthSession{}, errSessionUnauthenticated
	}
	return auth.AuthSession{
		ID:           row.ID,
		UserID:       row.UserID,
		Role:         row.Role,
		DeviceID:     row.DeviceID,
		Mode:         row.Mode,
		ExpiresAt:    row.ExpiresAt,
		AuthorizedAt: row.AuthorizedAt,
	}, nil
}

func (h *AuthHandlers) issueMemberSession(ctx context.Context, u store.User, deviceID, mode string, now time.Time, priorSessionID string) (auth.AuthSession, error) {
	expiresAt := now.Add(h.TTL)
	// N1: every successful PIN login rotates the bearer id. Generate it before
	// touching storage so an entropy failure leaves no partial state.
	id, err := newSessionID()
	if err != nil {
		return auth.AuthSession{}, err
	}
	// The caller's previous cookie may point at a session on another device.
	if priorSessionID != "" {
		if err := h.Store.DeleteSession(ctx, priorSessionID); err != nil {
			return auth.AuthSession{}, err
		}
	}
	// A member authorization on this device replaces every prior session there,
	// including the same member's previous row and any different member.
	if err := h.Store.DeleteSessionsForDevice(ctx, deviceID); err != nil {
		return auth.AuthSession{}, err
	}
	sess := store.Session{
		ID:           id,
		UserID:       u.ID,
		Role:         u.Role,
		DeviceID:     deviceID,
		Mode:         mode,
		ExpiresAt:    expiresAt,
		AuthorizedAt: now,
		CreatedAt:    now,
	}
	if err := h.Store.CreateSession(ctx, sess); err != nil {
		return auth.AuthSession{}, err
	}
	return auth.AuthSession{
		ID:           sess.ID,
		UserID:       sess.UserID,
		Role:         u.Role,
		DeviceID:     sess.DeviceID,
		Mode:         sess.Mode,
		ExpiresAt:    sess.ExpiresAt,
		AuthorizedAt: sess.AuthorizedAt,
	}, nil
}

func (h *AuthHandlers) setSessionCookie(c *gin.Context, id string, ttl time.Duration) {
	maxAge := int(ttl / time.Second)
	if maxAge <= 0 {
		maxAge = 1
	}
	c.SetSameSite(http.SameSiteStrictMode)
	c.SetCookie(SessionCookieName, id, maxAge, "/", "", h.cookieSecure(c), true)
}

func (h *AuthHandlers) clearSessionCookie(c *gin.Context) {
	c.SetSameSite(http.SameSiteStrictMode)
	c.SetCookie(SessionCookieName, "", -1, "/", "", h.cookieSecure(c), true)
}

func (h *AuthHandlers) cookieSecure(c *gin.Context) bool {
	if h.SecureCookies {
		return true
	}
	if c.Request.TLS != nil {
		return true
	}
	return strings.EqualFold(strings.TrimSpace(c.GetHeader("X-Forwarded-Proto")), "https")
}

func decodeAuthBody(c *gin.Context, dst any) error {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxAuthBodyBytes)
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	return decoder.Decode(dst)
}

func validMode(mode string) bool {
	return mode == auth.ModeDialogue || mode == auth.ModeOpen
}

// randomRead is a seam so tests can force an entropy failure.
var randomRead = rand.Read

func newSessionID() (string, error) {
	var b [16]byte
	if _, err := randomRead(b[:]); err != nil {
		return "", fmt.Errorf("generate session id: %w", err)
	}
	return "sess_" + hex.EncodeToString(b[:]), nil
}

// pinLimiter tracks failed PIN attempts in memory per user id, per client
// IP, and globally for unknown user ids. Entries older than their window are
// evicted lazily on every access.
type pinLimiter struct {
	mu            sync.Mutex
	max           int
	window        time.Duration
	ipMax         int
	ipWindow      time.Duration
	unknownMax    int
	unknownWindow time.Duration
	users         map[string][]time.Time
	ips           map[string][]time.Time
	unknown       []time.Time
}

func newPINLimiter(max int, window time.Duration) *pinLimiter {
	return &pinLimiter{
		max:           max,
		window:        window,
		ipMax:         pinIPMaxFailures,
		ipWindow:      pinIPWindow,
		unknownMax:    pinUnknownMaxFailures,
		unknownWindow: pinUnknownWindow,
		users:         make(map[string][]time.Time),
		ips:           make(map[string][]time.Time),
	}
}

func (l *pinLimiter) retryAfter(userID, ip string, now time.Time) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.evictLocked(now)

	wait := time.Duration(0)
	if w := waitFor(l.users[userID], l.max, l.window, now); w > wait {
		wait = w
	}
	if ip != "" {
		if w := waitFor(l.ips[ip], l.ipMax, l.ipWindow, now); w > wait {
			wait = w
		}
	}
	return wait
}

// recordFailure records a failed attempt against an existing user id. Only
// these attempts charge the IP bucket; unknown ids use recordUnknownFailure so
// a flood of fake ids cannot penalise every household member sharing the
// proxy's IP.
func (l *pinLimiter) recordFailure(userID, ip string, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.evictLocked(now)
	if userID == "" {
		return
	}
	l.users[userID] = append(pruneAttempts(l.users[userID], l.window, now), now)
	if ip != "" {
		l.ips[ip] = append(pruneAttempts(l.ips[ip], l.ipWindow, now), now)
	}
}

// unknownRetryAfter reports how long unknown-id attempts must wait. It is only
// consulted after a user id fails to resolve, so no real member is affected.
func (l *pinLimiter) unknownRetryAfter(now time.Time) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.evictLocked(now)
	return waitFor(l.unknown, l.unknownMax, l.unknownWindow, now)
}

// recordUnknownFailure charges the global unknown-id bucket.
func (l *pinLimiter) recordUnknownFailure(now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.evictLocked(now)
	l.unknown = append(pruneAttempts(l.unknown, l.unknownWindow, now), now)
}

func (l *pinLimiter) reset(userID string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.users, userID)
}

// evictLocked drops expired entries from both buckets and removes empty keys.
func (l *pinLimiter) evictLocked(now time.Time) {
	for key, times := range l.users {
		recent := pruneAttempts(times, l.window, now)
		if len(recent) == 0 {
			delete(l.users, key)
			continue
		}
		l.users[key] = recent
	}
	for key, times := range l.ips {
		recent := pruneAttempts(times, l.ipWindow, now)
		if len(recent) == 0 {
			delete(l.ips, key)
			continue
		}
		l.ips[key] = recent
	}
	l.unknown = pruneAttempts(l.unknown, l.unknownWindow, now)
}

func pruneAttempts(times []time.Time, window time.Duration, now time.Time) []time.Time {
	cutoff := now.Add(-window)
	recent := times[:0]
	for _, at := range times {
		if at.After(cutoff) {
			recent = append(recent, at)
		}
	}
	return recent
}

func waitFor(times []time.Time, max int, window time.Duration, now time.Time) time.Duration {
	if max <= 0 || len(times) < max {
		return 0
	}
	wait := times[0].Add(window).Sub(now)
	if wait < time.Second {
		wait = time.Second
	}
	return wait
}
