package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/config"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/conversation"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/httpapi"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/opencode"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/provider"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/testutil"
)

type fakeProviderClient struct {
	models []opencode.Model
	usage  []opencode.UsageRow
	calls  int
}

func (f *fakeProviderClient) Models(ctx context.Context) ([]opencode.Model, error) {
	f.calls++
	return f.models, nil
}

func (f *fakeProviderClient) UsageExport(ctx context.Context, days int) ([]opencode.UsageRow, error) {
	return f.usage, nil
}

type settingsEnv struct {
	t      *testing.T
	cfg    config.Config
	router *gin.Engine
	store  *store.Store
	fake   *fakeProviderClient
	clock  time.Time
	// adminNow, when set, drives the admin console clock. It is read through a
	// closure so a test can install it after the router is built.
	adminNow func() time.Time
	// devices maps a session cookie value to the device id the session is
	// bound to; every authenticated request must echo it.
	devices map[string]string
}

func newSettingsEnv(t *testing.T) *settingsEnv {
	t.Helper()
	cfg := testutil.TestConfig(t.TempDir())
	cfg.DBPath = filepath.Join(t.TempDir(), "flo-settings.sqlite")
	cfg.AuthTTL = time.Hour
	cfg.AIProvider = "opencode"
	cfg.OpenCodeAPIKey = "sk-boot-default"
	cfg.OpenCodePlan = "go"
	cfg.AdminElevationTTL = 15 * time.Minute

	ctx := context.Background()
	db, err := store.Open(ctx, cfg.DBPath)
	if err != nil {
		t.Fatalf("open settings store: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	repo := store.New(db)

	for _, u := range []struct{ id, name, role, pin string }{
		{"u_owner", "Owner", auth.RoleOwner, "4821"},
		{"u_wife", "Wife", auth.RoleWife, "7392"},
	} {
		hash, err := auth.HashPIN(u.pin)
		if err != nil {
			t.Fatalf("hash pin: %v", err)
		}
		if err := repo.CreateUser(ctx, store.User{ID: u.id, DisplayName: u.name, Role: u.role, PINHash: hash}); err != nil {
			t.Fatalf("create user: %v", err)
		}
	}

	// The owner is the admin capability holder in these fixtures, and the admin
	// PIN is deliberately the same test value as the login PIN only because the
	// settings tests care about the gate, not the secret split.
	adminHash, err := auth.HashPIN("482196")
	if err != nil {
		t.Fatalf("hash admin pin: %v", err)
	}
	if err := repo.SetUserAdmin(ctx, "u_owner", true); err != nil {
		t.Fatalf("grant admin: %v", err)
	}
	if err := repo.SetAdminPINHash(ctx, "u_owner", adminHash); err != nil {
		t.Fatalf("set admin pin: %v", err)
	}

	fake := &fakeProviderClient{
		models: []opencode.Model{
			{
				ID:             "alpha",
				Name:           "Alpha",
				Family:         "test",
				ContextLimit:   200000,
				OutputLimit:    8192,
				MonthlyUsage:   map[string]float64{"go": 15},
				Featured:       true,
				ToolsSupported: true,
				PricingInput:   0.2,
				PricingOutput:  0.3,
			},
			{ID: "no-tools", Name: "No Tools", MonthlyUsage: map[string]float64{"go": 15}},
		},
		usage: []opencode.UsageRow{
			{Day: "2026-05-14", Model: "alpha", Requests: 2, CostUSD: 1.50},
		},
	}
	settings := provider.NewSettings(repo, cfg.DataKey, cfg)
	env := &settingsEnv{t: t, cfg: cfg, store: repo, fake: fake, clock: time.Date(2026, 5, 14, 12, 0, 0, 0, time.UTC), devices: map[string]string{}}
	settings.Now = func() time.Time { return env.clock }
	settings.NewClient = func(string) provider.ProviderClient { return fake }

	router := httpapi.NewRouterWithDeps(cfg, httpapi.RouterDeps{
		Store:            repo,
		Conversations:    conversation.New(repo),
		ChatClient:       &testutil.FakeChatClient{Reply: "ok"},
		ProviderSettings: settings,
		AdminNow: func() time.Time {
			if env.adminNow != nil {
				return env.adminNow()
			}
			return time.Now()
		},
	})
	env.router = router
	return env
}

func (e *settingsEnv) request(method, path string, body any, cookie *http.Cookie) *httptest.ResponseRecorder {
	e.t.Helper()
	var payload string
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			e.t.Fatalf("marshal body: %v", err)
		}
		payload = string(encoded)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, strings.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	if cookie != nil {
		req.AddCookie(cookie)
		if device, ok := e.devices[cookie.Value]; ok {
			req.Header.Set(httpapi.DeviceHeader, device)
		}
	}
	e.router.ServeHTTP(rec, req)
	return rec
}

func (e *settingsEnv) login(userID, pin, mode string) *http.Cookie {
	e.t.Helper()
	rec := e.request(http.MethodPost, "/api/auth/pin", map[string]string{
		"userId": userID, "pin": pin, "deviceId": "tablet", "mode": mode,
	}, nil)
	if rec.Code != http.StatusOK {
		e.t.Fatalf("login %s status = %d, body = %s", userID, rec.Code, rec.Body.String())
	}
	cookie := findCookie(e.t, rec, httpapi.SessionCookieName)
	e.devices[cookie.Value] = "tablet"
	return cookie
}

func (e *settingsEnv) guest() *http.Cookie {
	e.t.Helper()
	rec := e.request(http.MethodPost, "/api/auth/guest", map[string]string{
		"deviceId": "guest-device", "mode": auth.ModeOpen,
	}, nil)
	if rec.Code != http.StatusOK {
		e.t.Fatalf("guest status = %d, body = %s", rec.Code, rec.Body.String())
	}
	cookie := findCookie(e.t, rec, httpapi.SessionCookieName)
	e.devices[cookie.Value] = "guest-device"
	return cookie
}

func (e *settingsEnv) elevate(cookie *http.Cookie, pin string) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.request(http.MethodPost, "/api/admin/elevate", map[string]string{"pin": pin}, cookie)
}

func (e *settingsEnv) ownerCookie() *http.Cookie {
	return e.login("u_owner", "4821", auth.ModeDialogue)
}

func (e *settingsEnv) elevatedOwner() *http.Cookie {
	cookie := e.ownerCookie()
	if rec := e.elevate(cookie, "482196"); rec.Code != http.StatusOK {
		e.t.Fatalf("elevate status = %d, body = %s", rec.Code, rec.Body.String())
	}
	return cookie
}

func TestSettingsRoutesUnavailableWithoutProviderSettings(t *testing.T) {
	cfg := testutil.TestConfig(t.TempDir())
	// An unopenable DB path leaves the store (and thus auth) unconfigured,
	// which is the nil-provider startup path the routes must degrade on.
	// A regular file where a directory is expected makes Open fail.
	blocker := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatalf("write blocker: %v", err)
	}
	cfg.DBPath = filepath.Join(blocker, "flo.sqlite")
	router := httpapi.NewRouterWithDeps(cfg, httpapi.RouterDeps{})

	cases := []struct{ method, path string }{
		{http.MethodPost, "/api/admin/elevate"},
		{http.MethodGet, "/api/admin/provider"},
		{http.MethodPut, "/api/admin/provider/key"},
		{http.MethodPatch, "/api/admin/provider"},
		{http.MethodGet, "/api/admin/usage"},
	}
	for _, tc := range cases {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, nil))
		if rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%s %s status = %d, want 503", tc.method, tc.path, rec.Code)
			continue
		}
		if body := decodeAPIError(t, rec); body.Error.Code != "auth_unavailable" {
			t.Errorf("%s %s code = %q, want auth_unavailable", tc.method, tc.path, body.Error.Code)
		}
	}
}

func TestSettingsAuthMatrix(t *testing.T) {
	env := newSettingsEnv(t)

	// No cookie.
	rec := env.request(http.MethodGet, "/api/admin/provider", nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous status = %d, want 401", rec.Code)
	}
	if body := decodeAPIError(t, rec); body.Error.Code != "unauthenticated" {
		t.Errorf("anonymous code = %q, want unauthenticated", body.Error.Code)
	}

	// Member and guest are authenticated but not owner.
	for name, cookie := range map[string]*http.Cookie{
		"wife":  env.login("u_wife", "7392", auth.ModeDialogue),
		"guest": env.guest(),
	} {
		for _, path := range []string{
			"/api/admin/provider",
			"/api/admin/usage",
		} {
			rec := env.request(http.MethodGet, path, nil, cookie)
			if rec.Code != http.StatusForbidden {
				t.Errorf("%s GET %s status = %d, want 403", name, path, rec.Code)
				continue
			}
			if body := decodeAPIError(t, rec); body.Error.Code != "admin_forbidden" {
				t.Errorf("%s GET %s code = %q, want admin_forbidden", name, path, body.Error.Code)
			}
		}
		if rec := env.elevate(cookie, "482196"); rec.Code != http.StatusForbidden {
			t.Errorf("%s elevate status = %d, want 403", name, rec.Code)
		}
	}

	// Owner without elevation is forbidden on every data route.
	owner := env.ownerCookie()
	for _, path := range []string{
		"/api/admin/provider",
		"/api/admin/usage",
	} {
		rec := env.request(http.MethodGet, path, nil, owner)
		if rec.Code != http.StatusForbidden {
			t.Errorf("unelevated GET %s status = %d, want 403", path, rec.Code)
			continue
		}
		if body := decodeAPIError(t, rec); body.Error.Code != "elevation_required" {
			t.Errorf("unelevated GET %s code = %q, want elevation_required", path, body.Error.Code)
		}
	}
	rec = env.request(http.MethodPatch, "/api/admin/provider", map[string]string{"plan": "go-plus"}, owner)
	if rec.Code != http.StatusForbidden {
		t.Errorf("unelevated PATCH status = %d, want 403", rec.Code)
	}
	rec = env.request(http.MethodPut, "/api/admin/provider/key", map[string]string{"key": "sk-x"}, owner)
	if rec.Code != http.StatusForbidden {
		t.Errorf("unelevated PUT key status = %d, want 403", rec.Code)
	}

	// Wrong PIN does not elevate.
	if rec := env.elevate(owner, "000000"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong PIN status = %d, want 401", rec.Code)
	} else if body := decodeAPIError(t, rec); body.Error.Code != "invalid_admin_pin" {
		t.Errorf("wrong PIN code = %q, want invalid_admin_pin", body.Error.Code)
	}
	if rec := env.request(http.MethodGet, "/api/admin/provider", nil, owner); rec.Code != http.StatusForbidden {
		t.Errorf("GET after wrong PIN status = %d, want 403", rec.Code)
	}

	// Correct PIN elevates for the configured TTL.
	before := time.Now()
	rec = env.elevate(owner, "482196")
	if rec.Code != http.StatusOK {
		t.Fatalf("elevate status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var elevated struct {
		ElevatedUntil time.Time `json:"elevatedUntil"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &elevated); err != nil {
		t.Fatalf("decode elevate body: %v", err)
	}
	wantUntil := before.Add(10 * time.Minute)
	if elevated.ElevatedUntil.Before(wantUntil.Add(-time.Minute)) || elevated.ElevatedUntil.After(wantUntil.Add(time.Minute)) {
		t.Errorf("elevatedUntil = %s, want within a minute of %s", elevated.ElevatedUntil, wantUntil)
	}

	rec = env.request(http.MethodGet, "/api/admin/provider", nil, owner)
	if rec.Code != http.StatusOK {
		t.Fatalf("elevated GET status = %d, body = %s", rec.Code, rec.Body.String())
	}
}

func TestProviderSnapshotShape(t *testing.T) {
	env := newSettingsEnv(t)
	owner := env.elevatedOwner()

	rec := env.request(http.MethodGet, "/api/admin/provider", nil, owner)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET provider status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var snap struct {
		Provider      string   `json:"provider"`
		KeyConfigured bool     `json:"keyConfigured"`
		Plan          string   `json:"plan"`
		Plans         []string `json:"plans"`
		Selected      struct {
			Chat  string `json:"chat"`
			Guest string `json:"guest"`
		} `json:"selected"`
		Fallback []string `json:"fallback"`
		Models   []struct {
			ID             string `json:"id"`
			ToolsSupported bool   `json:"toolsSupported"`
		} `json:"models"`
		FallbackState *struct {
			Active bool   `json:"active"`
			Reason string `json:"reason"`
		} `json:"fallbackState"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil {
		t.Fatalf("decode snapshot: %v", err)
	}
	if snap.Provider != "opencode" || snap.Plan != "go" {
		t.Errorf("provider/plan = %q/%q", snap.Provider, snap.Plan)
	}
	if !snap.KeyConfigured {
		t.Error("keyConfigured = false, want true (boot default key)")
	}
	if len(snap.Plans) != 3 || snap.Plans[0] != "go" {
		t.Errorf("plans = %v", snap.Plans)
	}
	if len(snap.Models) != 2 || snap.Models[0].ID != "alpha" {
		t.Errorf("models = %+v", snap.Models)
	}
	if snap.Fallback == nil || len(snap.Fallback) != 0 {
		t.Errorf("fallback = %v, want empty array", snap.Fallback)
	}
	if snap.FallbackState != nil {
		t.Errorf("fallbackState = %+v, want null", snap.FallbackState)
	}
}

func TestProviderKeyNeverEchoed(t *testing.T) {
	env := newSettingsEnv(t)
	owner := env.elevatedOwner()

	const secret = "sk-opencode-super-secret-1234"
	rec := env.request(http.MethodPut, "/api/admin/provider/key", map[string]string{"key": secret}, owner)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT key status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), secret) {
		t.Fatalf("PUT response leaked the key: %s", rec.Body.String())
	}
	var setResp struct {
		KeyConfigured bool `json:"keyConfigured"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &setResp); err != nil {
		t.Fatalf("decode PUT response: %v", err)
	}
	if !setResp.KeyConfigured {
		t.Error("keyConfigured = false after a successful PUT")
	}

	rec = env.request(http.MethodGet, "/api/admin/provider", nil, owner)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET provider status = %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), secret) {
		t.Fatalf("GET provider leaked the key: %s", rec.Body.String())
	}
	var snap struct {
		KeyConfigured bool `json:"keyConfigured"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil {
		t.Fatalf("decode snapshot: %v", err)
	}
	if !snap.KeyConfigured {
		t.Error("keyConfigured = false with a stored key")
	}

	// Empty key is rejected without touching the stored one.
	rec = env.request(http.MethodPut, "/api/admin/provider/key", map[string]string{"key": "   "}, owner)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("empty key status = %d, want 400", rec.Code)
	}
}

func TestProviderPatchValidation(t *testing.T) {
	env := newSettingsEnv(t)
	owner := env.elevatedOwner()

	rec := env.request(http.MethodPatch, "/api/admin/provider", map[string]string{"modelChat": "ghost"}, owner)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown model status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if body := decodeAPIError(t, rec); body.Error.Code != "unknown_model" {
		t.Errorf("unknown model code = %q, want unknown_model", body.Error.Code)
	}

	rec = env.request(http.MethodPatch, "/api/admin/provider", map[string]string{"modelChat": "no-tools"}, owner)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("chat model without tools status = %d", rec.Code)
	}

	rec = env.request(http.MethodPatch, "/api/admin/provider", map[string]string{"plan": "go-ultra"}, owner)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad plan status = %d", rec.Code)
	}
	if body := decodeAPIError(t, rec); body.Error.Code != "invalid_setting" {
		t.Errorf("bad plan code = %q, want invalid_setting", body.Error.Code)
	}

	rec = env.request(http.MethodPatch, "/api/admin/provider", map[string]string{"provider": "openai"}, owner)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad provider status = %d", rec.Code)
	}

	rec = env.request(http.MethodPatch, "/api/admin/provider", map[string]any{
		"modelChat":  "alpha",
		"modelGuest": "no-tools",
		"plan":       "go-plus",
		"fallback":   []string{"alpha"},
	}, owner)
	if rec.Code != http.StatusOK {
		t.Fatalf("valid patch status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var snap struct {
		Selected struct {
			Chat  string `json:"chat"`
			Guest string `json:"guest"`
		} `json:"selected"`
		Plan     string   `json:"plan"`
		Fallback []string `json:"fallback"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil {
		t.Fatalf("decode patch response: %v", err)
	}
	if snap.Selected.Chat != "alpha" || snap.Selected.Guest != "no-tools" || snap.Plan != "go-plus" {
		t.Errorf("patched state = %+v", snap)
	}
	if strings.Join(snap.Fallback, ",") != "alpha" {
		t.Errorf("fallback = %v", snap.Fallback)
	}
}

func TestSettingsUsageRoute(t *testing.T) {
	env := newSettingsEnv(t)
	owner := env.elevatedOwner()

	rec := env.request(http.MethodGet, "/api/admin/usage?days=30", nil, owner)
	if rec.Code != http.StatusOK {
		t.Fatalf("usage status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var report struct {
		Plan        string `json:"plan"`
		MonthApprox bool   `json:"monthApprox"`
		Windows     struct {
			FiveHour struct {
				Used, Limit float64
			} `json:"fiveHour"`
			Week struct {
				Used, Limit float64
			} `json:"week"`
			Month struct {
				Used, Limit float64
			} `json:"month"`
		} `json:"windows"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &report); err != nil {
		t.Fatalf("decode usage: %v", err)
	}
	if report.Plan != "go" || !report.MonthApprox {
		t.Errorf("plan/monthApprox = %q/%v", report.Plan, report.MonthApprox)
	}
	if report.Windows.Month.Used != 10 || report.Windows.Month.Limit != 100 {
		t.Errorf("month window = %+v, want 10/100", report.Windows.Month)
	}
	if report.Windows.FiveHour.Limit != 20 || report.Windows.Week.Limit != 50 {
		t.Errorf("fiveHour/week limits = %v/%v", report.Windows.FiveHour.Limit, report.Windows.Week.Limit)
	}

	rec = env.request(http.MethodGet, "/api/admin/usage?days=999", nil, owner)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("days=999 status = %d, want 400", rec.Code)
	}
	rec = env.request(http.MethodGet, "/api/admin/usage?days=abc", nil, owner)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("days=abc status = %d, want 400", rec.Code)
	}
}

func TestElevationExpiresAndUsesItsOwnLimiter(t *testing.T) {
	env := newSettingsEnv(t)
	owner := env.ownerCookie()

	// Backdate the elevation past the TTL instead of sleeping.
	if rec := env.elevate(owner, "482196"); rec.Code != http.StatusOK {
		t.Fatalf("elevate status = %d", rec.Code)
	}
	var sessionID string
	if err := env.store.DB().QueryRow(
		`SELECT id FROM sessions WHERE user_id = ? ORDER BY created_at DESC LIMIT 1`, "u_owner",
	).Scan(&sessionID); err != nil {
		t.Fatalf("find session: %v", err)
	}
	if err := env.store.SetSessionElevatedAt(context.Background(), sessionID, time.Now().Add(-16*time.Minute)); err != nil {
		t.Fatalf("backdate elevation: %v", err)
	}
	rec := env.request(http.MethodGet, "/api/admin/provider", nil, owner)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expired elevation status = %d, want 403", rec.Code)
	}
	if body := decodeAPIError(t, rec); body.Error.Code != "elevation_required" {
		t.Errorf("expired elevation code = %q, want elevation_required", body.Error.Code)
	}

	// Exhaust the elevate bucket; login must still work.
	for i := 0; i < 5; i++ {
		if rec := env.elevate(owner, "000000"); rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d status = %d, want 401", i+1, rec.Code)
		}
	}
	if rec := env.elevate(owner, "482196"); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("locked elevate status = %d, want 429", rec.Code)
	}
	rec = env.request(http.MethodPost, "/api/auth/pin", map[string]string{
		"userId": "u_owner", "pin": "4821", "deviceId": "tablet", "mode": auth.ModeDialogue,
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("login after elevate lockout status = %d, want 200", rec.Code)
	}
}
