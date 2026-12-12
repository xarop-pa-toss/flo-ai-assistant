package httpapi_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
)

type adminConfigRow struct {
	Key         string `json:"key"`
	SettingKey  string `json:"settingKey"`
	Value       string `json:"value"`
	Raw         string `json:"raw"`
	Source      string `json:"source"`
	Class       string `json:"class"`
	Editable    bool   `json:"editable"`
	ShadowedEnv string `json:"shadowedEnv"`
	Validation  *struct {
		Min  *int64 `json:"min"`
		Max  *int64 `json:"max"`
		Unit string `json:"unit"`
	} `json:"validation"`
	UpdatedBy string `json:"updatedBy"`
	Secret    bool   `json:"secret"`
	Bytes     int    `json:"bytes"`
	Ignored   bool   `json:"ignored"`
	Invalid   bool   `json:"invalid"`
}

func (e *settingsEnv) configRows(t *testing.T, cookie *http.Cookie) []adminConfigRow {
	t.Helper()
	rec := e.request(http.MethodGet, "/api/admin/config", nil, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET config status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Rows []adminConfigRow `json:"rows"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode config rows: %v", err)
	}
	return body.Rows
}

func findConfigRow(t *testing.T, rows []adminConfigRow, key string) adminConfigRow {
	t.Helper()
	for _, row := range rows {
		if row.Key == key || row.SettingKey == key {
			return row
		}
	}
	t.Fatalf("config row %q not found", key)
	return adminConfigRow{}
}

func TestAdminAuthMatrix(t *testing.T) {
	env := newSettingsEnv(t)

	// Missing cookie.
	rec := env.request(http.MethodGet, "/api/admin/config", nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous status = %d, want 401", rec.Code)
	}
	if body := decodeAPIError(t, rec); body.Error.Code != "unauthenticated" {
		t.Errorf("anonymous code = %q, want unauthenticated", body.Error.Code)
	}

	// Guest and ordinary member are authenticated but lack the capability.
	for name, cookie := range map[string]*http.Cookie{
		"guest": env.guest(),
		"wife":  env.login("u_wife", "7392", auth.ModeDialogue),
	} {
		rec := env.request(http.MethodGet, "/api/admin/config", nil, cookie)
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s config status = %d, want 403", name, rec.Code)
		} else if body := decodeAPIError(t, rec); body.Error.Code != "admin_forbidden" {
			t.Errorf("%s config code = %q, want admin_forbidden", name, body.Error.Code)
		}
		rec = env.request(http.MethodPost, "/api/admin/elevate", map[string]string{"pin": "482196"}, cookie)
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s elevate status = %d, want 403", name, rec.Code)
		}
	}

	// An owner row without is_admin is still not an admin.
	hash, err := auth.HashPIN("246813")
	if err != nil {
		t.Fatalf("hash pin: %v", err)
	}
	if err := env.store.CreateUser(context.Background(), store.User{
		ID: "u_owner2", DisplayName: "Owner Two", Role: auth.RoleOwner, PINHash: hash,
	}); err != nil {
		t.Fatalf("create second owner: %v", err)
	}
	nonAdmin := env.login("u_owner2", "246813", auth.ModeDialogue)
	rec = env.request(http.MethodGet, "/api/admin/config", nil, nonAdmin)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("non-admin owner status = %d, want 403", rec.Code)
	}
	if body := decodeAPIError(t, rec); body.Error.Code != "admin_forbidden" {
		t.Errorf("non-admin owner code = %q, want admin_forbidden", body.Error.Code)
	}

	// Admin without elevation may read, but every write requires elevation.
	owner := env.ownerCookie()
	if rec := env.request(http.MethodGet, "/api/admin/config", nil, owner); rec.Code != http.StatusOK {
		t.Fatalf("unelevated config status = %d, want 200", rec.Code)
	}
	rec = env.request(http.MethodPatch, "/api/admin/settings", map[string]any{
		"settings": []map[string]any{{"key": "auth.session_ttl_seconds", "value": 7200}},
	}, owner)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("unelevated write status = %d, want 403", rec.Code)
	}
	if body := decodeAPIError(t, rec); body.Error.Code != "elevation_required" {
		t.Errorf("unelevated write code = %q, want elevation_required", body.Error.Code)
	}
	rec = env.request(http.MethodPost, "/api/admin/settings/auth.session_ttl_seconds/reset", nil, owner)
	if rec.Code != http.StatusForbidden {
		t.Errorf("unelevated reset status = %d, want 403", rec.Code)
	}

	// Device binding is enforced before the admin capability.
	req := httptest.NewRequest(http.MethodGet, "/api/admin/config", nil)
	req.AddCookie(owner)
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("device mismatch status = %d, want 401", rec.Code)
	}
	if body := decodeAPIError(t, rec); body.Error.Code != "device_mismatch" {
		t.Errorf("device mismatch code = %q, want device_mismatch", body.Error.Code)
	}

	// Elevated admin may write. A second login on the same device retires the
	// first session, so use the cookie the helper returns.
	elevated := env.elevatedOwner()
	if rec := env.request(http.MethodGet, "/api/admin/config", nil, elevated); rec.Code != http.StatusOK {
		t.Errorf("elevated config status = %d, want 200", rec.Code)
	}
}

func TestOldSettingsPathsAnswerNotFound(t *testing.T) {
	env := newSettingsEnv(t)
	owner := env.elevatedOwner()

	cases := []struct{ method, path string }{
		{http.MethodPost, "/api/settings/elevate"},
		{http.MethodGet, "/api/settings/provider"},
		{http.MethodPut, "/api/settings/provider/key"},
		{http.MethodPatch, "/api/settings/provider"},
		{http.MethodGet, "/api/settings/usage"},
	}
	for _, tc := range cases {
		rec := env.request(tc.method, tc.path, map[string]any{}, owner)
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s %s status = %d, want 404", tc.method, tc.path, rec.Code)
			continue
		}
		if body := decodeAPIError(t, rec); body.Error.Code != "not_found" {
			t.Errorf("%s %s code = %q, want not_found", tc.method, tc.path, body.Error.Code)
		}
	}
}

func TestAdminConfigPatchResetFlow(t *testing.T) {
	env := newSettingsEnv(t)
	owner := env.elevatedOwner()

	rows := env.configRows(t, owner)
	ttl := findConfigRow(t, rows, "FLO_AUTH_TTL")
	if ttl.SettingKey != "auth.session_ttl_seconds" || ttl.Source != "default" || !ttl.Editable || ttl.Class != "runtime" {
		t.Errorf("default ttl row = %+v", ttl)
	}
	if ttl.Raw != "3600" || ttl.Value != "1h" {
		t.Errorf("default ttl value = %q/%q, want 3600/1h", ttl.Raw, ttl.Value)
	}
	if ttl.Validation == nil || ttl.Validation.Min == nil || *ttl.Validation.Min != 300 || ttl.Validation.Max == nil || *ttl.Validation.Max != 43200 {
		t.Errorf("ttl validation = %+v", ttl.Validation)
	}

	rec := env.request(http.MethodPatch, "/api/admin/settings", map[string]any{
		"settings": []map[string]any{{"key": "auth.session_ttl_seconds", "value": 7200}},
	}, owner)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var patched struct {
		Rows []adminConfigRow `json:"rows"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &patched); err != nil {
		t.Fatalf("decode PATCH rows: %v", err)
	}
	if len(patched.Rows) != 1 {
		t.Fatalf("PATCH rows = %d, want 1", len(patched.Rows))
	}
	if patched.Rows[0].Source != "db" || patched.Rows[0].Raw != "7200" || patched.Rows[0].Value != "2h" || patched.Rows[0].UpdatedBy != "u_owner" {
		t.Errorf("patched row = %+v", patched.Rows[0])
	}

	ttl = findConfigRow(t, env.configRows(t, owner), "FLO_AUTH_TTL")
	if ttl.Source != "db" || ttl.Raw != "7200" {
		t.Errorf("persisted ttl = %+v", ttl)
	}

	rec = env.request(http.MethodPost, "/api/admin/settings/auth.session_ttl_seconds/reset", nil, owner)
	if rec.Code != http.StatusOK {
		t.Fatalf("reset status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var reset struct {
		Row adminConfigRow `json:"row"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &reset); err != nil {
		t.Fatalf("decode reset row: %v", err)
	}
	if reset.Row.Source != "default" || reset.Row.Raw != "3600" {
		t.Errorf("reset row = %+v", reset.Row)
	}
}

func TestAdminPatchIsAllOrNothingAndTyped(t *testing.T) {
	env := newSettingsEnv(t)
	owner := env.elevatedOwner()

	// A later invalid entry must reject the whole batch and leave the first
	// entry unwritten.
	rec := env.request(http.MethodPatch, "/api/admin/settings", map[string]any{
		"settings": []map[string]any{
			{"key": "auth.session_ttl_seconds", "value": 7200},
			{"key": "auth.pin_max_failures", "value": 1},
		},
	}, owner)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("batch status = %d, want 400", rec.Code)
	}
	if body := decodeAPIError(t, rec); body.Error.Code != "setting_out_of_range" {
		t.Errorf("batch code = %q, want setting_out_of_range", body.Error.Code)
	}
	ttl := findConfigRow(t, env.configRows(t, owner), "FLO_AUTH_TTL")
	if ttl.Source != "default" || ttl.Raw != "3600" {
		t.Errorf("ttl after rejected batch = %+v, want default 3600", ttl)
	}

	// Cross-key rule: 15 per-user attempts over a 5-per-IP budget is rejected
	// even though each value is in range on its own.
	rec = env.request(http.MethodPatch, "/api/admin/settings", map[string]any{
		"settings": []map[string]any{{"key": "auth.pin_ip_max_failures", "value": 5}},
	}, owner)
	if rec.Code != http.StatusOK {
		t.Fatalf("set ip budget status = %d, body = %s", rec.Code, rec.Body.String())
	}
	rec = env.request(http.MethodPatch, "/api/admin/settings", map[string]any{
		"settings": []map[string]any{{"key": "auth.pin_max_failures", "value": 15}},
	}, owner)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("cross-key batch status = %d, want 400", rec.Code)
	}
	if body := decodeAPIError(t, rec); body.Error.Code != "setting_out_of_range" {
		t.Errorf("cross-key code = %q, want setting_out_of_range", body.Error.Code)
	}

	cases := []struct {
		name string
		body map[string]any
		code string
	}{
		{"unknown", map[string]any{"settings": []map[string]any{{"key": "nope.unknown", "value": 1}}}, "unknown_setting"},
		{"not editable", map[string]any{"settings": []map[string]any{{"key": "FLO_SECURE_COOKIES", "value": true}}}, "setting_not_editable"},
		{"out of range", map[string]any{"settings": []map[string]any{{"key": "auth.session_ttl_seconds", "value": 0}}}, "setting_out_of_range"},
		{"wrong type", map[string]any{"settings": []map[string]any{{"key": "auth.session_ttl_seconds", "value": "soon"}}}, "setting_invalid_type"},
		{"unknown field", map[string]any{"settings": []map[string]any{{"key": "tts.enabled", "value": false}}, "extra": true}, "bad_request"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := env.request(http.MethodPatch, "/api/admin/settings", tc.body, owner)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400", rec.Code)
			}
			if body := decodeAPIError(t, rec); body.Error.Code != tc.code {
				t.Errorf("code = %q, want %q", body.Error.Code, tc.code)
			}
		})
	}
}

func TestAdminSecretsNeverEchoed(t *testing.T) {
	const gemini = "sk-admin-secret-value"
	dataKey := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	t.Setenv("GEMINI_API_KEY", gemini)
	t.Setenv("FLO_DATA_KEY", dataKey)

	env := newSettingsEnv(t)
	owner := env.ownerCookie()
	rows := env.configRows(t, owner)

	gem := findConfigRow(t, rows, "GEMINI_API_KEY")
	if gem.Value != "set" || gem.Raw != "" || !gem.Secret || gem.Editable {
		t.Errorf("gemini row = %+v, want set/empty/secret/uneditable", gem)
	}
	key := findConfigRow(t, rows, "FLO_DATA_KEY")
	if key.Value != "set" || key.Raw != "" || !key.Secret || key.Bytes != 32 {
		t.Errorf("data key row = %+v, want set/empty/secret/32 bytes", key)
	}

	raw := env.request(http.MethodGet, "/api/admin/config", nil, owner).Body.String()
	for _, secret := range []string{gemini, dataKey} {
		if strings.Contains(raw, secret) {
			t.Errorf("config response leaked %q", secret)
		}
	}
	if !strings.Contains(raw, `"value":"set"`) {
		t.Errorf("config response does not report the secret as set: %s", raw)
	}
}

func TestAdminElevationExpiryAndLockWithInjectedClock(t *testing.T) {
	env := newSettingsEnv(t)
	clock := time.Date(2026, 5, 14, 12, 0, 0, 0, time.UTC)
	env.adminNow = func() time.Time { return clock }
	owner := env.ownerCookie()

	if rec := env.elevate(owner, "482196"); rec.Code != http.StatusOK {
		t.Fatalf("elevate status = %d, body = %s", rec.Code, rec.Body.String())
	}
	write := func() *httptest.ResponseRecorder {
		return env.request(http.MethodPatch, "/api/admin/settings", map[string]any{
			"settings": []map[string]any{{"key": "tts.enabled", "value": false}},
		}, owner)
	}
	if rec := write(); rec.Code != http.StatusOK {
		t.Fatalf("write inside window status = %d, body = %s", rec.Code, rec.Body.String())
	}

	clock = clock.Add(9*time.Minute + 59*time.Second)
	if rec := write(); rec.Code != http.StatusOK {
		t.Fatalf("write at 9m59s status = %d, want 200", rec.Code)
	}
	clock = clock.Add(2 * time.Second)
	rec := write()
	if rec.Code != http.StatusForbidden {
		t.Fatalf("write after expiry status = %d, want 403", rec.Code)
	}
	if body := decodeAPIError(t, rec); body.Error.Code != "elevation_required" {
		t.Errorf("expired code = %q, want elevation_required", body.Error.Code)
	}

	// Lock drops elevation only; the session stays usable for reads.
	if rec := env.elevate(owner, "482196"); rec.Code != http.StatusOK {
		t.Fatalf("re-elevate status = %d", rec.Code)
	}
	if rec := env.request(http.MethodPost, "/api/admin/lock", nil, owner); rec.Code != http.StatusNoContent {
		t.Fatalf("lock status = %d, want 204", rec.Code)
	}
	if rec := env.request(http.MethodGet, "/api/admin/config", nil, owner); rec.Code != http.StatusOK {
		t.Errorf("read after lock status = %d, want 200", rec.Code)
	}
	if rec := write(); rec.Code != http.StatusForbidden {
		t.Errorf("write after lock status = %d, want 403", rec.Code)
	}
}

func TestAdminElevationRateLimitUsesItsOwnBucket(t *testing.T) {
	env := newSettingsEnv(t)
	owner := env.ownerCookie()

	for i := 0; i < 5; i++ {
		if rec := env.elevate(owner, "000000"); rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d status = %d, want 401", i+1, rec.Code)
		}
	}
	rec := env.elevate(owner, "482196")
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("locked elevate status = %d, want 429", rec.Code)
	}
	if body := decodeAPIError(t, rec); body.Error.Code != "too_many_attempts" {
		t.Errorf("locked code = %q, want too_many_attempts", body.Error.Code)
	}
	// The household login bucket is untouched.
	rec = env.request(http.MethodPost, "/api/auth/pin", map[string]string{
		"userId": "u_owner", "pin": "4821", "deviceId": "tablet", "mode": auth.ModeDialogue,
	}, nil)
	if rec.Code != http.StatusOK {
		t.Errorf("login after admin lockout status = %d, want 200", rec.Code)
	}
}

func TestAdminAuditRecordsStateChangesWithoutSecrets(t *testing.T) {
	env := newSettingsEnv(t)
	owner := env.elevatedOwner()

	if rec := env.request(http.MethodPatch, "/api/admin/settings", map[string]any{
		"settings": []map[string]any{{"key": "tts.enabled", "value": false}},
	}, owner); rec.Code != http.StatusOK {
		t.Fatalf("patch status = %d", rec.Code)
	}
	if rec := env.request(http.MethodPost, "/api/admin/settings/tts.enabled/reset", nil, owner); rec.Code != http.StatusOK {
		t.Fatalf("reset status = %d", rec.Code)
	}

	rec := env.request(http.MethodGet, "/api/admin/audit?limit=10", nil, owner)
	if rec.Code != http.StatusOK {
		t.Fatalf("audit status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Rows []struct {
			Action  string          `json:"action"`
			Target  string          `json:"targetId"`
			Detail  json.RawMessage `json:"detail"`
			Request string          `json:"requestId"`
		} `json:"rows"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode audit: %v", err)
	}
	actions := map[string]bool{}
	for _, row := range body.Rows {
		actions[row.Action] = true
		if strings.Contains(string(row.Detail), "482196") {
			t.Errorf("audit detail leaked the admin PIN: %s", row.Detail)
		}
	}
	for _, want := range []string{"auth.elevate", "setting.update", "setting.reset"} {
		if !actions[want] {
			t.Errorf("audit actions missing %q: %v", want, actions)
		}
	}

	rows, err := env.store.ListAdminAudit(context.Background(), 50, "")
	if err != nil {
		t.Fatalf("store audit: %v", err)
	}
	if len(rows) == 0 {
		t.Fatal("no admin_audit rows written")
	}
	for _, row := range rows {
		if strings.Contains(row.Detail, "482196") || strings.Contains(row.Detail, "$argon2") {
			t.Errorf("stored audit detail leaked a secret: %s", row.Detail)
		}
	}

	rec = env.request(http.MethodGet, "/api/admin/audit?limit=0", nil, owner)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("limit=0 status = %d, want 400", rec.Code)
	}
	rec = env.request(http.MethodGet, "/api/admin/audit?before=yesterday", nil, owner)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("bad before status = %d, want 400", rec.Code)
	}
}

// TestFirstAdminPINIsDefinedByTheOwner covers the only provisioning path the
// household has: bootstrap sets login PINs and never invents an admin secret, so
// the first unlock defines one. A mistyped confirmation must leave the console
// unprovisioned rather than store a PIN the owner cannot read back.
func TestFirstAdminPINIsDefinedByTheOwner(t *testing.T) {
	env := newSettingsEnv(t)
	if err := env.store.SetAdminPINHash(context.Background(), "u_owner", ""); err != nil {
		t.Fatalf("clear admin PIN: %v", err)
	}
	owner := env.ownerCookie()

	state := func() map[string]any {
		t.Helper()
		rec := env.request(http.MethodGet, "/api/admin/state", nil, owner)
		if rec.Code != http.StatusOK {
			t.Fatalf("state status = %d, want 200 (body %s)", rec.Code, rec.Body.String())
		}
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode state: %v", err)
		}
		return body
	}

	if body := state(); body["adminPinSet"] != false {
		t.Fatalf("adminPinSet = %v before any PIN exists, want false", body["adminPinSet"])
	}

	rec := env.request(http.MethodPost, "/api/admin/elevate", map[string]string{
		"pin": "482196", "confirm": "482195",
	}, owner)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("mismatched confirm status = %d, want 400 (body %s)", rec.Code, rec.Body.String())
	}
	if body := decodeAPIError(t, rec); body.Error.Code != "admin_pin_mismatch" {
		t.Errorf("mismatched confirm code = %q, want admin_pin_mismatch", body.Error.Code)
	}
	if body := state(); body["adminPinSet"] != false {
		t.Fatalf("a mismatched confirm stored a PIN")
	}

	rec = env.request(http.MethodPost, "/api/admin/elevate", map[string]string{
		"pin": "482196", "confirm": "482196",
	}, owner)
	if rec.Code != http.StatusOK {
		t.Fatalf("first set status = %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}
	body := state()
	if body["adminPinSet"] != true {
		t.Fatalf("adminPinSet = %v after the first PIN, want true", body["adminPinSet"])
	}
	if _, ok := body["elevatedUntil"]; !ok {
		t.Errorf("state right after the set has no elevatedUntil")
	}
	if rec := env.request(http.MethodGet, "/api/admin/config", nil, owner); rec.Code != http.StatusOK {
		t.Errorf("elevated config status = %d, want 200", rec.Code)
	}
}

// TestDefinedAdminPINStopsAcceptingDefinitions proves the set branch runs once:
// afterwards a fresh pin/confirm pair is just a wrong PIN and cannot overwrite
// the stored hash.
func TestDefinedAdminPINStopsAcceptingDefinitions(t *testing.T) {
	env := newSettingsEnv(t)
	owner := env.elevatedOwner()

	rec := env.request(http.MethodPost, "/api/admin/elevate", map[string]string{
		"pin": "999999", "confirm": "999999",
	}, owner)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("second definition status = %d, want 401 (body %s)", rec.Code, rec.Body.String())
	}
	if body := decodeAPIError(t, rec); body.Error.Code != "invalid_admin_pin" {
		t.Errorf("code = %q, want invalid_admin_pin", body.Error.Code)
	}

	if cookie := env.elevatedOwner(); cookie == nil {
		t.Fatal("original admin PIN no longer elevates")
	}
}
