package httpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/config"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/conversation"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/httpapi"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/testutil"
)

type authTestEnv struct {
	t      *testing.T
	cfg    config.Config
	router *gin.Engine
	store  *store.Store
	conv   *conversation.Store
}

type apiErrorBody struct {
	Error struct {
		Code      string `json:"code"`
		Message   string `json:"message"`
		RequestID string `json:"requestId"`
	} `json:"error"`
}

// sessionBody mirrors the wire DTO. It deliberately has no id field so a
// regression that re-exposes the bearer token cannot decode into it.
type sessionBody struct {
	Session struct {
		UserID       string    `json:"userId"`
		Role         string    `json:"role"`
		DeviceID     string    `json:"deviceId"`
		Mode         string    `json:"mode"`
		ExpiresAt    time.Time `json:"expiresAt"`
		AuthorizedAt time.Time `json:"authorizedAt"`
	} `json:"session"`
	User *struct {
		ID          string `json:"id"`
		DisplayName string `json:"displayName"`
		Role        string `json:"role"`
	} `json:"user"`
}

func newAuthTestEnv(t *testing.T) *authTestEnv {
	t.Helper()
	cfg := testutil.TestConfig(t.TempDir())
	cfg.DBPath = filepath.Join(t.TempDir(), "flo-auth.sqlite")
	cfg.AuthTTL = time.Hour

	db, err := store.Open(context.Background(), cfg.DBPath)
	if err != nil {
		t.Fatalf("open auth store: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	repo := store.New(db)

	for _, u := range []struct{ id, name, role, pin string }{
		{"u_owner", "Owner", auth.RoleOwner, "4821"},
		{"u_wife", "Wife", auth.RoleWife, "7392"},
	} {
		hash, err := auth.HashPIN(u.pin)
		if err != nil {
			t.Fatalf("hash %s pin: %v", u.id, err)
		}
		if err := repo.CreateUser(context.Background(), store.User{ID: u.id, DisplayName: u.name, Role: u.role, PINHash: hash}); err != nil {
			t.Fatalf("create %s: %v", u.id, err)
		}
	}

	conv := conversation.New(repo)
	router := httpapi.NewRouterWithDeps(cfg, httpapi.RouterDeps{
		Store:         repo,
		Conversations: conv,
		ChatClient:    &testutil.FakeChatClient{Reply: "ok"},
	})
	return &authTestEnv{t: t, cfg: cfg, router: router, store: repo, conv: conv}
}

func (e *authTestEnv) request(method, path string, body any, cookie *http.Cookie, device string) *httptest.ResponseRecorder {
	e.t.Helper()
	var reader *strings.Reader
	if body == nil {
		reader = strings.NewReader("")
	} else {
		encoded, err := json.Marshal(body)
		if err != nil {
			e.t.Fatalf("marshal request: %v", err)
		}
		reader = strings.NewReader(string(encoded))
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, reader)
	req.Header.Set("Content-Type", "application/json")
	if cookie != nil {
		req.AddCookie(cookie)
	}
	if device != "" {
		req.Header.Set(httpapi.DeviceHeader, device)
	}
	e.router.ServeHTTP(rec, req)
	return rec
}

func (e *authTestEnv) login(userID, pin, device, mode string) (*http.Cookie, sessionBody) {
	e.t.Helper()
	rec := e.request(http.MethodPost, "/api/auth/pin", map[string]string{
		"userId": userID, "pin": pin, "deviceId": device, "mode": mode,
	}, nil, "")
	if rec.Code != http.StatusOK {
		e.t.Fatalf("login %s status = %d, body = %s", userID, rec.Code, rec.Body.String())
	}
	cookie := findCookie(e.t, rec, httpapi.SessionCookieName)
	var body sessionBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		e.t.Fatalf("decode login body: %v", err)
	}
	return cookie, body
}

func findCookie(t *testing.T, rec *httptest.ResponseRecorder, name string) *http.Cookie {
	t.Helper()
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == name {
			return cookie
		}
	}
	t.Fatalf("response did not set %s cookie: headers = %v", name, rec.Header())
	return nil
}

func decodeAPIError(t *testing.T, rec *httptest.ResponseRecorder) apiErrorBody {
	t.Helper()
	var body apiErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode API error %q: %v", rec.Body.String(), err)
	}
	if body.Error.RequestID == "" {
		t.Fatalf("error requestId is empty: %s", rec.Body.String())
	}
	return body
}

func TestAuthConfigListsUsersWithoutHashes(t *testing.T) {
	env := newAuthTestEnv(t)
	rec := env.request(http.MethodGet, "/api/auth/config", nil, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	raw := rec.Body.String()
	for _, forbidden := range []string{"pinHash", "pin_hash", "$argon2", "4821", "7392"} {
		if strings.Contains(raw, forbidden) {
			t.Fatalf("config leaked %q: %s", forbidden, raw)
		}
	}
	var body struct {
		TTLMinutes   int  `json:"ttlMinutes"`
		GuestAllowed bool `json:"guestAllowed"`
		Users        []struct {
			ID          string `json:"id"`
			DisplayName string `json:"displayName"`
			Role        string `json:"role"`
		} `json:"users"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode config: %v", err)
	}
	if body.TTLMinutes != 60 || !body.GuestAllowed || len(body.Users) != 2 {
		t.Fatalf("config = %+v, want ttl 60, guest allowed, 2 users", body)
	}
}

func TestPINWrongAndRateLimit(t *testing.T) {
	env := newAuthTestEnv(t)
	for i := 0; i < 5; i++ {
		rec := env.request(http.MethodPost, "/api/auth/pin", map[string]string{
			"userId": "u_owner", "pin": "0000", "deviceId": "dev-owner", "mode": auth.ModeDialogue,
		}, nil, "")
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d status = %d, body = %s", i+1, rec.Code, rec.Body.String())
		}
		if body := decodeAPIError(t, rec); body.Error.Code != "invalid_pin" {
			t.Fatalf("attempt %d code = %q, want invalid_pin", i+1, body.Error.Code)
		}
	}

	rec := env.request(http.MethodPost, "/api/auth/pin", map[string]string{
		"userId": "u_owner", "pin": "0000", "deviceId": "dev-owner", "mode": auth.ModeDialogue,
	}, nil, "")
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("sixth attempt status = %d, want 429 (body %s)", rec.Code, rec.Body.String())
	}
	if body := decodeAPIError(t, rec); body.Error.Code != "too_many_attempts" {
		t.Fatalf("sixth attempt code = %q, want too_many_attempts", body.Error.Code)
	}
	if retry := rec.Header().Get("Retry-After"); retry == "" || retry == "0" {
		t.Fatalf("Retry-After = %q, want positive seconds", retry)
	}
}

func TestPINLockoutDoesNotLockOtherMembersBehindOneIP(t *testing.T) {
	env := newAuthTestEnv(t)
	for i := 0; i < 5; i++ {
		rec := env.request(http.MethodPost, "/api/auth/pin", map[string]string{
			"userId": "u_owner", "pin": "0000", "deviceId": "dev-owner", "mode": auth.ModeDialogue,
		}, nil, "")
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("owner attempt %d status = %d, body = %s", i+1, rec.Code, rec.Body.String())
		}
	}

	// The failing member is now locked out, but the shared proxy IP must not
	// lock the rest of the household out of their own PINs.
	cookie, body := env.login("u_wife", "7392", "dev-wife", auth.ModeDialogue)
	if cookie == nil || body.Session.UserID != "u_wife" {
		t.Fatalf("wife login = %+v, want a session for u_wife", body)
	}
}

func TestPINUnknownUserAttemptsDoNotChargeIPBucket(t *testing.T) {
	env := newAuthTestEnv(t)
	for i := 0; i < 10; i++ {
		rec := env.request(http.MethodPost, "/api/auth/pin", map[string]string{
			"userId": "u_does_not_exist", "pin": "0000", "deviceId": "dev-x", "mode": auth.ModeDialogue,
		}, nil, "")
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("unknown attempt %d status = %d, body = %s", i+1, rec.Code, rec.Body.String())
		}
	}

	if _, body := env.login("u_owner", "4821", "dev-owner", auth.ModeDialogue); body.Session.UserID != "u_owner" {
		t.Fatalf("owner login = %+v, want u_owner", body)
	}
}

// TestPINUnknownUserHammeringTripsGlobalBucketOnly proves unknown user ids are
// charged to a shared decoy bucket: enumeration is bounded, the response stays
// byte-identical to a wrong PIN (same 401 code/message) so known-vs-unknown is
// not an oracle, and no real member is locked out by the enumeration.
func TestPINUnknownUserHammeringTripsGlobalBucketOnly(t *testing.T) {
	env := newAuthTestEnv(t)

	attempts := 0
	for attempts = 0; attempts < 200; attempts++ {
		rec := env.request(http.MethodPost, "/api/auth/pin", map[string]string{
			"userId": "u_enum_probe", "pin": "0000", "deviceId": "dev-x", "mode": auth.ModeDialogue,
		}, nil, "")
		if rec.Code == http.StatusTooManyRequests {
			if body := decodeAPIError(t, rec); body.Error.Code != "too_many_attempts" {
				t.Fatalf("unknown-id rate limit code = %q, want too_many_attempts", body.Error.Code)
			}
			break
		}
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("unknown attempt %d status = %d, body = %s", attempts+1, rec.Code, rec.Body.String())
		}
		body := decodeAPIError(t, rec)
		if body.Error.Code != "invalid_pin" || body.Error.Message != "PIN is incorrect" {
			t.Fatalf("unknown attempt %d error = %+v, want the wrong-PIN response", attempts+1, body.Error)
		}
	}
	if attempts >= 200 {
		t.Fatal("unknown-id attempts were never rate limited")
	}
	if attempts > 90 {
		t.Fatalf("unknown-id bucket tripped after %d attempts, want a loose but bounded budget", attempts)
	}

	// Enumeration must not spend a real member's budget: a wrong PIN there still
	// reports a plain invalid_pin rather than the global bucket's 429.
	rec := env.request(http.MethodPost, "/api/auth/pin", map[string]string{
		"userId": "u_owner", "pin": "0000", "deviceId": "dev-owner", "mode": auth.ModeDialogue,
	}, nil, "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("owner wrong PIN status = %d, want 401 (body %s)", rec.Code, rec.Body.String())
	}

	// And the member's next correct PIN still succeeds.
	if _, body := env.login("u_owner", "4821", "dev-owner", auth.ModeDialogue); body.Session.UserID != "u_owner" {
		t.Fatalf("owner login = %+v, want a session for u_owner", body)
	}
}

func TestAuthLockRequiresSessionAndDeviceBinding(t *testing.T) {
	env := newAuthTestEnv(t)
	rec := env.request(http.MethodPost, "/api/auth/lock", nil, nil, "dev-owner")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("lock without session status = %d, body = %s", rec.Code, rec.Body.String())
	}

	cookie, _ := env.login("u_owner", "4821", "dev-owner", auth.ModeDialogue)
	rec = env.request(http.MethodPost, "/api/auth/lock", nil, cookie, "dev-other")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("lock with wrong device status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if body := decodeAPIError(t, rec); body.Error.Code != "device_mismatch" {
		t.Fatalf("lock wrong device code = %q, want device_mismatch", body.Error.Code)
	}

	rec = env.request(http.MethodPost, "/api/auth/lock", nil, cookie, "dev-owner")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("lock with bound device status = %d, body = %s", rec.Code, rec.Body.String())
	}
}

func TestPINLoginCookieSessionAndDeviceBinding(t *testing.T) {
	env := newAuthTestEnv(t)
	cookie, body := env.login("u_owner", "4821", "dev-owner", auth.ModeDialogue)

	if cookie.Value == "" {
		t.Fatal("login did not issue a session cookie")
	}
	if body.Session.UserID != "u_owner" || body.Session.Role != auth.RoleOwner || body.Session.DeviceID != "dev-owner" {
		t.Fatalf("session = %+v, want owner/u_owner/dev-owner view", body.Session)
	}
	if body.User == nil || body.User.ID != "u_owner" || body.User.DisplayName != "Owner" {
		t.Fatalf("user = %+v, want Owner", body.User)
	}
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode || cookie.Path != "/" {
		t.Fatalf("cookie = %+v, want HttpOnly SameSite=Strict Path=/", cookie)
	}
	if cookie.MaxAge != 3600 {
		t.Fatalf("cookie MaxAge = %d, want 3600", cookie.MaxAge)
	}
	if cookie.Secure {
		t.Fatal("plain-HTTP login set Secure cookie without FLO_SECURE_COOKIES")
	}
	rec := env.request(http.MethodGet, "/api/auth/session", nil, cookie, "dev-owner")
	if rec.Code != http.StatusOK {
		t.Fatalf("session status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var got sessionBody
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode session: %v", err)
	}
	if got.Session.UserID != "u_owner" || got.User == nil || got.User.ID != "u_owner" {
		t.Fatalf("session = %+v, want u_owner and Owner", got)
	}

	for _, device := range []string{"dev-other", ""} {
		rec = env.request(http.MethodGet, "/api/auth/session", nil, cookie, device)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("device %q status = %d, want 401", device, rec.Code)
		}
		if body := decodeAPIError(t, rec); body.Error.Code != "device_mismatch" {
			t.Fatalf("device %q code = %q, want device_mismatch", device, body.Error.Code)
		}
	}
}

func TestPINLoginRotatesSessionIDAndInvalidatesDifferentUserOnSameDevice(t *testing.T) {
	env := newAuthTestEnv(t)
	first, firstBody := env.login("u_owner", "4821", "shared-device", auth.ModeDialogue)
	second, secondBody := env.login("u_owner", "4821", "shared-device", auth.ModeDialogue)
	if first.Value == second.Value {
		t.Fatalf("same-user login reused session id %q", first.Value)
	}
	if firstBody.Session.UserID != "u_owner" || secondBody.Session.UserID != "u_owner" {
		t.Fatalf("session views = %+v / %+v, want u_owner", firstBody.Session, secondBody.Session)
	}
	if rec := env.request(http.MethodGet, "/api/auth/session", nil, first, "shared-device"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("rotated-away cookie status = %d, want 401", rec.Code)
	}
	if rec := env.request(http.MethodGet, "/api/auth/session", nil, second, "shared-device"); rec.Code != http.StatusOK {
		t.Fatalf("new cookie status = %d, want 200", rec.Code)
	}

	third, _ := env.login("u_wife", "7392", "shared-device", auth.ModeDialogue)
	if third.Value == second.Value {
		t.Fatal("wife login on the owner's device reused the owner session")
	}
	if rec := env.request(http.MethodGet, "/api/auth/session", nil, second, "shared-device"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("owner cookie after wife login status = %d, want 401", rec.Code)
	}
	if rec := env.request(http.MethodGet, "/api/auth/session", nil, third, "shared-device"); rec.Code != http.StatusOK {
		t.Fatalf("wife cookie status = %d, want 200", rec.Code)
	}
}

func TestGuestSessionIsDeniedHistoryAndChatsWithGuestModel(t *testing.T) {
	env := newAuthTestEnv(t)
	env.cfg.GuestModel = "guest-model"
	rec := env.request(http.MethodPost, "/api/auth/guest", map[string]string{
		"deviceId": "guest-device", "mode": auth.ModeOpen,
	}, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("guest login status = %d, body = %s", rec.Code, rec.Body.String())
	}
	cookie := findCookie(t, rec, httpapi.SessionCookieName)
	var body sessionBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode guest body: %v", err)
	}
	if body.User != nil || body.Session.Role != auth.RoleGuest || body.Session.UserID != "" {
		t.Fatalf("guest body = %+v, want null user and guest role", body)
	}
	if !body.Session.AuthorizedAt.IsZero() {
		t.Fatalf("guest AuthorizedAt = %v, want zero (never authorized)", body.Session.AuthorizedAt)
	}

	rec = env.request(http.MethodGet, "/api/history", nil, cookie, "guest-device")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("guest history status = %d, want 403", rec.Code)
	}
	if body := decodeAPIError(t, rec); body.Error.Code != "guest_history_denied" {
		t.Fatalf("guest history code = %q", body.Error.Code)
	}
}

func TestChatRequiresSessionButAcceptsGuest(t *testing.T) {
	env := newAuthTestEnv(t)

	rec := env.request(http.MethodPost, "/api/chat", map[string]any{
		"messages": []map[string]string{{"role": "user", "content": "hi"}},
	}, nil, "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("chat without session status = %d, want 401 (body %s)", rec.Code, rec.Body.String())
	}
	if body := decodeAPIError(t, rec); body.Error.Code != "unauthenticated" {
		t.Fatalf("chat without session code = %q", body.Error.Code)
	}

	rec = env.request(http.MethodPost, "/api/auth/guest", map[string]string{
		"deviceId": "guest-device", "mode": auth.ModeDialogue,
	}, nil, "")
	cookie := findCookie(t, rec, httpapi.SessionCookieName)
	rec = env.request(http.MethodPost, "/api/chat", map[string]any{
		"messages": []map[string]string{{"role": "user", "content": "hi"}},
	}, cookie, "guest-device")
	if rec.Code != http.StatusOK {
		t.Fatalf("guest chat status = %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}
	var reply httpapi.ChatResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil {
		t.Fatalf("decode guest chat: %v", err)
	}
	if reply.Model != env.cfg.GuestModel {
		t.Fatalf("guest chat model = %q, want %q", reply.Model, env.cfg.GuestModel)
	}
}

func TestCrossAccountHistoryMatrix(t *testing.T) {
	env := newAuthTestEnv(t)
	ownerCookie, _ := env.login("u_owner", "4821", "dev-owner", auth.ModeDialogue)
	wifeCookie, _ := env.login("u_wife", "7392", "dev-wife", auth.ModeDialogue)

	if err := env.conv.RecordTurn(context.Background(), "u_owner", "owner-secret", "owner-reply"); err != nil {
		t.Fatalf("record owner turn: %v", err)
	}
	if err := env.conv.RecordTurn(context.Background(), "u_wife", "wife-secret", "wife-reply"); err != nil {
		t.Fatalf("record wife turn: %v", err)
	}

	check := func(cookie *http.Cookie, device, want, forbidden string) {
		t.Helper()
		rec := env.request(http.MethodGet, "/api/history", nil, cookie, device)
		if rec.Code != http.StatusOK {
			t.Fatalf("history status = %d, body = %s", rec.Code, rec.Body.String())
		}
		raw := rec.Body.String()
		if !strings.Contains(raw, want) {
			t.Fatalf("history missing %q: %s", want, raw)
		}
		if strings.Contains(raw, forbidden) {
			t.Fatalf("history leaked %q: %s", forbidden, raw)
		}
	}
	check(ownerCookie, "dev-owner", "owner-secret", "wife-secret")
	check(wifeCookie, "dev-wife", "wife-secret", "owner-secret")
}

func TestLockDeletesSessionAndExpiredCookieIsRejected(t *testing.T) {
	env := newAuthTestEnv(t)
	cookie, _ := env.login("u_owner", "4821", "dev-owner", auth.ModeDialogue)

	rec := env.request(http.MethodPost, "/api/auth/lock", nil, cookie, "dev-owner")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("lock status = %d, want 204", rec.Code)
	}
	cleared := findCookie(t, rec, httpapi.SessionCookieName)
	if cleared.Value != "" || cleared.MaxAge >= 0 {
		t.Fatalf("cleared cookie = %+v, want empty MaxAge<0", cleared)
	}
	if rec := env.request(http.MethodGet, "/api/auth/session", nil, cookie, "dev-owner"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("session after lock status = %d, want 401", rec.Code)
	}
}

func TestExpiredSessionIsRejectedAndDeletedLazily(t *testing.T) {
	env := newAuthTestEnv(t)
	now := time.Now().UTC()
	expired := store.Session{
		ID: "sess_expired", UserID: "u_owner", DeviceID: "dev-owner", Mode: auth.ModeDialogue,
		ExpiresAt: now.Add(-time.Minute), AuthorizedAt: now.Add(-time.Hour), CreatedAt: now.Add(-time.Hour),
	}
	if err := env.store.CreateSession(context.Background(), expired); err != nil {
		t.Fatalf("create expired session: %v", err)
	}
	cookie := &http.Cookie{Name: httpapi.SessionCookieName, Value: expired.ID}
	rec := env.request(http.MethodGet, "/api/auth/session", nil, cookie, "dev-owner")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expired session status = %d, want 401", rec.Code)
	}
	if _, err := env.store.SessionByID(context.Background(), expired.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expired session still present: %v", err)
	}
}

func TestLiveRejectsUnknownSessionAndAcceptsCookieBoundSession(t *testing.T) {
	env := newAuthTestEnv(t)
	cookie, _ := env.login("u_owner", "4821", "dev-live", auth.ModeDialogue)
	dialer := &testutil.ScriptedLiveDialer{}
	router := httpapi.NewRouterWithDeps(env.cfg, httpapi.RouterDeps{
		Store:         env.store,
		Conversations: env.conv,
		LiveDialer:    dialer,
		ChatClient:    &testutil.FakeChatClient{Reply: "ok"},
	})
	server := httptest.NewServer(router)
	t.Cleanup(server.Close)

	dial := func(cookieHeader string) *websocket.Conn {
		header := http.Header{}
		if cookieHeader != "" {
			header.Set("Cookie", cookieHeader)
		}
		conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/live", header)
		if err != nil {
			t.Fatalf("dial /live: %v", err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		return conn
	}

	conn := dial("")
	if err := conn.WriteJSON(httpapi.ClientFrame{Type: "auth", SessionID: "sess_does_not_exist", DeviceID: "dev-live", Mode: auth.ModeDialogue}); err != nil {
		t.Fatalf("write invalid auth frame: %v", err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	var frame httpapi.ServerFrame
	if err := conn.ReadJSON(&frame); err != nil {
		t.Fatalf("read invalid-session frame: %v", err)
	}
	if frame.Type != "error" || frame.Code != "auth_failed" {
		t.Fatalf("invalid session frame = %+v, want auth_failed", frame)
	}

	conn = dial(httpapi.SessionCookieName + "=" + cookie.Value)
	if err := conn.WriteJSON(httpapi.ClientFrame{Type: "auth", DeviceID: "dev-live", Mode: auth.ModeDialogue}); err != nil {
		t.Fatalf("write cookie auth frame: %v", err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	if err := conn.ReadJSON(&frame); err != nil {
		t.Fatalf("read cookie-session frame: %v", err)
	}
	if frame.Type != "connected" {
		t.Fatalf("cookie-bound /live frame = %+v (session %q), want connected", frame, cookie.Value)
	}

	conn = dial("")
	if err := conn.WriteJSON(httpapi.ClientFrame{Type: "auth", SessionID: cookie.Value, DeviceID: "dev-live", Mode: auth.ModeDialogue}); err != nil {
		t.Fatalf("write frame-session auth: %v", err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	if err := conn.ReadJSON(&frame); err != nil {
		t.Fatalf("read frame-session frame: %v", err)
	}
	if frame.Type != "connected" {
		t.Fatalf("frame session /live = %+v, want connected", frame)
	}
}

func TestChatPersistsMemberTurnButNotGuestTurns(t *testing.T) {
	env := newAuthTestEnv(t)
	ownerCookie, _ := env.login("u_owner", "4821", "dev-owner", auth.ModeDialogue)

	rec := env.request(http.MethodPost, "/api/chat", map[string]any{
		"messages": []map[string]string{{"role": "user", "content": "remember-me"}},
	}, ownerCookie, "dev-owner")
	if rec.Code != http.StatusOK {
		t.Fatalf("member chat status = %d, body = %s", rec.Code, rec.Body.String())
	}
	history, err := env.conv.Recent(context.Background(), "u_owner", 50)
	if err != nil {
		t.Fatalf("owner history: %v", err)
	}
	if len(history.Messages) != 2 || history.Messages[0].Content != "remember-me" || history.Messages[0].Role != "user" || history.Messages[1].Role != "assistant" {
		t.Fatalf("owner history = %+v, want stored user+assistant pair", history.Messages)
	}

	rec = env.request(http.MethodPost, "/api/auth/guest", map[string]string{
		"deviceId": "guest-device", "mode": auth.ModeDialogue,
	}, nil, "")
	guestCookie := findCookie(t, rec, httpapi.SessionCookieName)
	rec = env.request(http.MethodPost, "/api/chat", map[string]any{
		"messages": []map[string]string{{"role": "user", "content": "guest-secret"}},
	}, guestCookie, "guest-device")
	if rec.Code != http.StatusOK {
		t.Fatalf("guest chat status = %d, body = %s", rec.Code, rec.Body.String())
	}
	history, err = env.conv.Recent(context.Background(), "u_owner", 50)
	if err != nil {
		t.Fatalf("owner history after guest: %v", err)
	}
	for _, msg := range history.Messages {
		if strings.Contains(msg.Content, "guest-secret") {
			t.Fatalf("guest turn leaked into member history: %+v", history.Messages)
		}
	}
}

// assertSessionHasNoID fails when the wire body exposes the bearer id inside
// the session object. The user object legitimately has an id field.
func assertSessionHasNoID(t *testing.T, raw string) {
	t.Helper()
	var envelope struct {
		Session map[string]json.RawMessage `json:"session"`
	}
	if err := json.Unmarshal([]byte(raw), &envelope); err != nil {
		t.Fatalf("decode session envelope %q: %v", raw, err)
	}
	if _, ok := envelope.Session["id"]; ok {
		t.Fatalf("session JSON exposes the bearer id: %s", raw)
	}
}

func TestAuthResponsesNeverExposeSessionID(t *testing.T) {
	env := newAuthTestEnv(t)

	pinRec := env.request(http.MethodPost, "/api/auth/pin", map[string]string{
		"userId": "u_owner", "pin": "4821", "deviceId": "dev-owner", "mode": auth.ModeDialogue,
	}, nil, "")
	if pinRec.Code != http.StatusOK {
		t.Fatalf("pin status = %d, body = %s", pinRec.Code, pinRec.Body.String())
	}
	cookie := findCookie(t, pinRec, httpapi.SessionCookieName)
	assertSessionHasNoID(t, pinRec.Body.String())
	if strings.Contains(pinRec.Body.String(), cookie.Value) {
		t.Fatalf("PIN response contains the cookie value: %s", pinRec.Body.String())
	}

	guestRec := env.request(http.MethodPost, "/api/auth/guest", map[string]string{
		"deviceId": "guest-device", "mode": auth.ModeOpen,
	}, nil, "")
	if guestRec.Code != http.StatusOK {
		t.Fatalf("guest status = %d, body = %s", guestRec.Code, guestRec.Body.String())
	}
	guestCookie := findCookie(t, guestRec, httpapi.SessionCookieName)
	assertSessionHasNoID(t, guestRec.Body.String())
	if strings.Contains(guestRec.Body.String(), guestCookie.Value) {
		t.Fatalf("guest response contains the cookie value: %s", guestRec.Body.String())
	}

	sessionRec := env.request(http.MethodGet, "/api/auth/session", nil, cookie, "dev-owner")
	if sessionRec.Code != http.StatusOK {
		t.Fatalf("session status = %d, body = %s", sessionRec.Code, sessionRec.Body.String())
	}
	assertSessionHasNoID(t, sessionRec.Body.String())
	if strings.Contains(sessionRec.Body.String(), cookie.Value) {
		t.Fatalf("session response contains the cookie value: %s", sessionRec.Body.String())
	}
}

func TestGuestLoginDoesNotInvalidateOtherDeviceSessions(t *testing.T) {
	env := newAuthTestEnv(t)
	ownerCookie, _ := env.login("u_owner", "4821", "shared-device", auth.ModeDialogue)

	rec := env.request(http.MethodPost, "/api/auth/guest", map[string]string{
		"deviceId": "shared-device", "mode": auth.ModeOpen,
	}, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("guest status = %d, body = %s", rec.Code, rec.Body.String())
	}

	rec = env.request(http.MethodGet, "/api/auth/session", nil, ownerCookie, "shared-device")
	if rec.Code != http.StatusOK {
		t.Fatalf("owner session after guest login status = %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}
}

func TestHistoryRejectsDeviceMismatch(t *testing.T) {
	env := newAuthTestEnv(t)
	cookie, _ := env.login("u_owner", "4821", "dev-owner", auth.ModeDialogue)

	rec := env.request(http.MethodGet, "/api/history", nil, cookie, "dev-other")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("history device mismatch status = %d, want 401 (body %s)", rec.Code, rec.Body.String())
	}
	if body := decodeAPIError(t, rec); body.Error.Code != "device_mismatch" {
		t.Fatalf("history device mismatch code = %q, want device_mismatch", body.Error.Code)
	}
}

func TestResetHistoryDropsTodaysConversation(t *testing.T) {
	env := newAuthTestEnv(t)
	ownerCookie, _ := env.login("u_owner", "4821", "dev-owner", auth.ModeDialogue)
	wifeCookie, _ := env.login("u_wife", "7392", "dev-wife", auth.ModeDialogue)
	ctx := context.Background()
	if err := env.conv.RecordTurn(ctx, "u_owner", "olá", "olá de volta"); err != nil {
		t.Fatalf("record owner turn: %v", err)
	}
	if err := env.conv.RecordTurn(ctx, "u_wife", "hi", "hello"); err != nil {
		t.Fatalf("record wife turn: %v", err)
	}

	guestRec := env.request(http.MethodPost, "/api/auth/guest", map[string]string{
		"deviceId": "guest-device", "mode": auth.ModeDialogue,
	}, nil, "")
	guestCookie := findCookie(t, guestRec, httpapi.SessionCookieName)
	if rec := env.request(http.MethodDelete, "/api/history", nil, guestCookie, "guest-device"); rec.Code != http.StatusForbidden {
		t.Fatalf("guest reset status = %d, want 403 (body %s)", rec.Code, rec.Body.String())
	}

	rec := env.request(http.MethodDelete, "/api/history", nil, ownerCookie, "dev-owner")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("reset status = %d, want 204 (body %s)", rec.Code, rec.Body.String())
	}

	rec = env.request(http.MethodGet, "/api/history", nil, ownerCookie, "dev-owner")
	if rec.Code != http.StatusOK {
		t.Fatalf("history status = %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}
	var ownerHistory conversation.History
	if err := json.Unmarshal(rec.Body.Bytes(), &ownerHistory); err != nil {
		t.Fatalf("decode owner history: %v", err)
	}
	if len(ownerHistory.Messages) != 0 {
		t.Fatalf("owner history after reset = %d messages, want 0", len(ownerHistory.Messages))
	}

	rec = env.request(http.MethodGet, "/api/history", nil, wifeCookie, "dev-wife")
	if rec.Code != http.StatusOK {
		t.Fatalf("wife history status = %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}
	var wifeHistory conversation.History
	if err := json.Unmarshal(rec.Body.Bytes(), &wifeHistory); err != nil {
		t.Fatalf("decode wife history: %v", err)
	}
	if len(wifeHistory.Messages) != 2 {
		t.Fatalf("wife history after owner reset = %d messages, want 2", len(wifeHistory.Messages))
	}
}

func TestLockLeavesSecondDeviceSessionAlive(t *testing.T) {
	env := newAuthTestEnv(t)
	first, _ := env.login("u_owner", "4821", "dev-a", auth.ModeDialogue)
	second, _ := env.login("u_owner", "4821", "dev-b", auth.ModeDialogue)

	rec := env.request(http.MethodPost, "/api/auth/lock", nil, first, "dev-a")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("lock status = %d, want 204", rec.Code)
	}
	if rec := env.request(http.MethodGet, "/api/auth/session", nil, first, "dev-a"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("locked session status = %d, want 401", rec.Code)
	}
	if rec := env.request(http.MethodGet, "/api/auth/session", nil, second, "dev-b"); rec.Code != http.StatusOK {
		t.Fatalf("second device session status = %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}
}

func TestLiveRejectsDeviceMismatch(t *testing.T) {
	env := newAuthTestEnv(t)
	cookie, _ := env.login("u_owner", "4821", "dev-live", auth.ModeDialogue)
	server := httptest.NewServer(env.router)
	t.Cleanup(server.Close)

	header := http.Header{}
	header.Set("Cookie", httpapi.SessionCookieName+"="+cookie.Value)
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/live", header)
	if err != nil {
		t.Fatalf("dial /live: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	if err := conn.WriteJSON(httpapi.ClientFrame{Type: "auth", DeviceID: "dev-other", Mode: auth.ModeDialogue}); err != nil {
		t.Fatalf("write mismatch auth frame: %v", err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	var frame httpapi.ServerFrame
	if err := conn.ReadJSON(&frame); err != nil {
		t.Fatalf("read mismatch frame: %v", err)
	}
	if frame.Type != "error" || frame.Code != "auth_failed" {
		t.Fatalf("device mismatch frame = %+v, want auth_failed", frame)
	}
}
