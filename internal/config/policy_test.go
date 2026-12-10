package config_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/config"
)

func envMap(values map[string]string) func(string) (string, bool) {
	return func(key string) (string, bool) {
		value, ok := values[key]
		return value, ok
	}
}

func staticLoader(rows ...config.Row) config.RowLoader {
	return func(context.Context) ([]config.Row, error) { return rows, nil }
}

func TestResolvePrecedence(t *testing.T) {
	env := envMap(map[string]string{
		"FLO_CHAT_MODEL":     "env-model",
		"FLO_SEARCH_MODEL":   "env-search",
		"FLO_SECURE_COOKIES": "true",
	})
	dbRows := []config.Row{
		{Key: "chat.model", Value: "db-model", DType: "string", UpdatedBy: "usr_owner"},
		{Key: "FLO_SEARCH_MODEL", Value: "db-search", DType: "string"},
		{Key: "FLO_SECURE_COOKIES", Value: "false", DType: "bool"},
	}
	policy := config.NewPolicy(staticLoader(dbRows...), env, nil)

	value, source, err := policy.Resolve("FLO_CHAT_MODEL")
	if err != nil {
		t.Fatalf("runtime resolve: %v", err)
	}
	if source != config.SourceDB || value.Source != config.SourceDB || value.Raw != "db-model" {
		t.Errorf("runtime value = %+v source=%s, want db/db-model", value, source)
	}
	if value.ShadowedEnv != "env-model" {
		t.Errorf("shadowedEnv = %q, want env-model", value.ShadowedEnv)
	}
	if !value.Editable || value.UpdatedBy != "usr_owner" {
		t.Errorf("runtime editable/updatedBy = %v/%q", value.Editable, value.UpdatedBy)
	}

	value, source, err = policy.Resolve("FLO_SEARCH_MODEL")
	if err != nil {
		t.Fatalf("restart resolve: %v", err)
	}
	if source != config.SourceEnv || value.Raw != "env-search" || !value.Ignored {
		t.Errorf("restart value = %+v source=%s, want env env-search ignored", value, source)
	}

	value, source, err = policy.Resolve("FLO_SECURE_COOKIES")
	if err != nil {
		t.Fatalf("admin-forbidden resolve: %v", err)
	}
	if source != config.SourceEnv || value.Raw != "true" || !value.Ignored || value.Editable {
		t.Errorf("admin-forbidden value = %+v source=%s", value, source)
	}
}

func TestResolveEnvAndDefaultSources(t *testing.T) {
	policy := config.NewPolicy(staticLoader(), envMap(map[string]string{"FLO_GUEST_MODEL": "guest-env"}), nil)

	value, source, err := policy.Resolve("FLO_GUEST_MODEL")
	if err != nil || source != config.SourceEnv || value.Raw != "guest-env" {
		t.Fatalf("env value = %+v source=%s err=%v", value, source, err)
	}
	value, source, err = policy.Resolve("FLO_TTS_VOICE")
	if err != nil || source != config.SourceDefault || value.Raw != config.DefaultTTSVoice {
		t.Errorf("default value = %+v source=%s err=%v", value, source, err)
	}
	if _, _, err := policy.Resolve("nope.unknown"); !errors.Is(err, config.ErrUnknownSetting) {
		t.Errorf("unknown key error = %v, want ErrUnknownSetting", err)
	}
}

func TestResolveClampsAndZeroValueTraps(t *testing.T) {
	cases := []struct {
		name      string
		key       string
		row       string
		wantRaw   string
		wantError bool
	}{
		{"ttl zero", "auth.session_ttl_seconds", "0", "3600", true},
		{"ttl negative", "auth.session_ttl_seconds", "-1", "3600", true},
		{"ttl parse", "auth.session_ttl_seconds", "soon", "3600", true},
		{"ttl below floor", "auth.session_ttl_seconds", "299", "3600", true},
		{"ttl floor", "auth.session_ttl_seconds", "300", "300", false},
		{"ttl ceiling", "auth.session_ttl_seconds", "43200", "43200", false},
		{"ttl above ceiling", "auth.session_ttl_seconds", "43201", "3600", true},
		{"pin max zero", "auth.pin_max_failures", "0", "5", true},
		{"pin max floor", "auth.pin_max_failures", "3", "3", false},
		{"pin max ceiling", "auth.pin_max_failures", "20", "20", false},
		{"unknown guest bool", "guest.allowed", "perhaps", "true", true},
		{"unknown guest zero", "guest.allowed", "", "true", true},
		{"admin pin too short", "auth.admin_pin_min_length", "5", "6", true},
		{"admin pin floor", "auth.admin_pin_min_length", "6", "6", false},
		{"admin pin ceiling", "auth.admin_pin_min_length", "12", "12", false},
		{"admin pin too long", "auth.admin_pin_min_length", "13", "6", true},
		{"elevation below floor", "auth.admin_elevation_seconds", "59", "600", true},
		{"elevation floor", "auth.admin_elevation_seconds", "60", "60", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			policy := config.NewPolicy(staticLoader(config.Row{Key: tc.key, Value: tc.row, DType: "int"}), envMap(nil), nil)
			value, _, err := policy.Resolve(tc.key)
			if tc.wantError {
				if !errors.Is(err, config.ErrPolicyInvalid) {
					t.Fatalf("error = %v, want ErrPolicyInvalid", err)
				}
				if !value.Invalid {
					t.Error("Value.Invalid = false on a rejected value")
				}
			} else if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if value.Raw != tc.wantRaw {
				t.Errorf("raw = %q, want %q", value.Raw, tc.wantRaw)
			}
			if value.Raw == "" || value.Raw == "0" {
				t.Errorf("resolver returned a zero value %q; fail-closed requires the default", value.Raw)
			}
		})
	}
}

func TestResolvePinCapIsClampedToIPBudget(t *testing.T) {
	// pin_max_failures above the IP budget would make the IP limit unreachable.
	policy := config.NewPolicy(staticLoader(
		config.Row{Key: "auth.pin_max_failures", Value: "15"},
		config.Row{Key: "auth.pin_ip_max_failures", Value: "5"},
	), envMap(nil), nil)
	value, _, err := policy.Resolve("auth.pin_ip_max_failures")
	if !errors.Is(err, config.ErrPolicyInvalid) || value.Raw != "20" {
		t.Errorf("cross validation = %+v err=%v, want default 20 + ErrPolicyInvalid", value, err)
	}

	policy = config.NewPolicy(staticLoader(
		config.Row{Key: "auth.pin_max_failures", Value: "10"},
		config.Row{Key: "auth.pin_ip_max_failures", Value: "15"},
	), envMap(nil), nil)
	value, _, err = policy.Resolve("auth.pin_ip_max_failures")
	if err != nil || value.Raw != "15" {
		t.Errorf("valid pair = %+v err=%v, want 15", value, err)
	}
	if err := policy.ValidateBatch(map[string]string{"auth.pin_max_failures": "16"}); !errors.Is(err, config.ErrOutOfRange) {
		t.Errorf("batch with 16 users over 15 ips = %v, want ErrOutOfRange", err)
	}
	if err := policy.ValidateBatch(map[string]string{"auth.pin_ip_max_failures": "15"}); err != nil {
		t.Errorf("valid batch = %v", err)
	}
}

func TestResolveEnvDurationForSessionTTL(t *testing.T) {
	policy := config.NewPolicy(staticLoader(), envMap(map[string]string{"FLO_AUTH_TTL": "2h"}), nil)
	value, source, err := policy.Resolve("auth.session_ttl_seconds")
	if err != nil || source != config.SourceEnv || value.Raw != "7200" || value.Value != "2h" {
		t.Fatalf("env duration = %+v source=%s err=%v", value, source, err)
	}
	ttl, err := policy.Duration("auth.session_ttl_seconds")
	if err != nil || ttl != 2*time.Hour {
		t.Errorf("Duration = %s err=%v, want 2h", ttl, err)
	}

	bad := config.NewPolicy(staticLoader(), envMap(map[string]string{"FLO_AUTH_TTL": "0"}), nil)
	ttl, err = bad.Duration("auth.session_ttl_seconds")
	if !errors.Is(err, config.ErrPolicyInvalid) || ttl != time.Hour {
		t.Errorf("zero env duration = %s err=%v, want 1h + ErrPolicyInvalid", ttl, err)
	}
}

func TestValidateWrite(t *testing.T) {
	policy := config.NewPolicy(staticLoader(), envMap(nil), nil)

	cases := []struct {
		name      string
		key       string
		raw       string
		wantErr   error
		wantStore string
		wantType  string
	}{
		{"unknown", "nope.unknown", `1`, config.ErrUnknownSetting, "", ""},
		{"not editable", "FLO_SECURE_COOKIES", `true`, config.ErrNotEditable, "", ""},
		{"wrong type", "auth.session_ttl_seconds", `"soon"`, config.ErrInvalidType, "", ""},
		{"bool wrong type", "guest.allowed", `"yes"`, config.ErrInvalidType, "", ""},
		{"out of range", "auth.session_ttl_seconds", `0`, config.ErrOutOfRange, "", ""},
		{"seconds accepted", "auth.session_ttl_seconds", `7200`, nil, "7200", "int"},
		{"int accepted", "tts.enabled", `false`, nil, "false", "bool"},
		{"model accepted", "chat.model", `"gemini-3.5-flash-lite"`, nil, "gemini-3.5-flash-lite", "string"},
		{"model rejected", "chat.model", `"Not A Model"`, config.ErrInvalidType, "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stored, dtype, err := policy.ValidateWrite(tc.key, json.RawMessage(tc.raw))
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("error = %v, want %v", err, tc.wantErr)
			}
			if err != nil {
				return
			}
			if stored != tc.wantStore || dtype != tc.wantType {
				t.Errorf("stored/dtype = %q/%q, want %q/%q", stored, dtype, tc.wantStore, tc.wantType)
			}
		})
	}
}

func TestSecretRowsNeverCarryTheValue(t *testing.T) {
	rawKey := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	policy := config.NewPolicy(staticLoader(
		config.Row{Key: "FLO_DATA_KEY", Value: "db-ignored"},
	), envMap(map[string]string{
		"FLO_DATA_KEY":   rawKey,
		"GEMINI_API_KEY": "sk-super-secret-value",
	}), nil)

	value, source, err := policy.Resolve("FLO_DATA_KEY")
	if err != nil || source != config.SourceEnv {
		t.Fatalf("data key = %+v source=%s err=%v", value, source, err)
	}
	if value.Value != "set" || value.Raw != "" || value.Bytes != 32 || !value.Secret || value.Editable {
		t.Errorf("data key shape = %+v, want set/empty/32/secret/uneditable", value)
	}
	if value.Value == rawKey || value.Raw == rawKey {
		t.Fatal("data key leaked the raw secret")
	}

	gemini, _, err := policy.Resolve("GEMINI_API_KEY")
	if err != nil || gemini.Value != "set" || gemini.Raw != "" || !gemini.Secret {
		t.Errorf("gemini key shape = %+v err=%v", gemini, err)
	}

	missing := config.NewPolicy(staticLoader(), envMap(nil), nil)
	absent, _, err := missing.Resolve("GEMINI_API_KEY")
	if err != nil || absent.Value != "unset" || absent.Source != config.SourceDefault {
		t.Errorf("absent secret = %+v err=%v, want unset/default", absent, err)
	}
}

func TestPolicyCacheRefreshAndLazyWindow(t *testing.T) {
	now := time.Date(2026, 5, 14, 12, 0, 0, 0, time.UTC)
	rows := []config.Row{{Key: "chat.model", Value: "model-one"}}
	loads := 0
	policy := config.NewPolicy(func(context.Context) ([]config.Row, error) {
		loads++
		return rows, nil
	}, envMap(nil), func() time.Time { return now })

	if value, _, _ := policy.Resolve("chat.model"); value.Raw != "model-one" {
		t.Fatalf("initial value = %q", value.Raw)
	}
	if loads != 1 {
		t.Fatalf("loads = %d, want 1", loads)
	}

	rows = []config.Row{{Key: "chat.model", Value: "model-two"}}
	if value, _, _ := policy.Resolve("chat.model"); value.Raw != "model-one" {
		t.Fatalf("value inside cache window = %q, want model-one", value.Raw)
	}
	if loads != 1 {
		t.Fatalf("loads inside window = %d, want 1", loads)
	}

	now = now.Add(31 * time.Second)
	if value, _, _ := policy.Resolve("chat.model"); value.Raw != "model-two" {
		t.Fatalf("value after window = %q, want model-two", value.Raw)
	}
	if loads != 2 {
		t.Fatalf("loads after window = %d, want 2", loads)
	}

	rows = []config.Row{{Key: "chat.model", Value: "model-three"}}
	if err := policy.Refresh(context.Background()); err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if value, _, _ := policy.Resolve("chat.model"); value.Raw != "model-three" {
		t.Fatalf("value after refresh = %q, want model-three", value.Raw)
	}
}

func TestRowsCoversEveryDefinitionOnce(t *testing.T) {
	policy := config.NewPolicy(staticLoader(), envMap(nil), nil)
	rows := policy.Rows()
	if len(rows) < 30 {
		t.Fatalf("rows = %d, want the full inventory", len(rows))
	}
	seen := map[string]bool{}
	for _, row := range rows {
		if row.Key == "" {
			t.Error("row with empty key")
		}
		if seen[row.Key] {
			t.Errorf("duplicate row %q", row.Key)
		}
		seen[row.Key] = true
	}
	if !seen["FLO_AUTH_TTL"] || !seen["GEMINI_API_KEY"] {
		t.Errorf("inventory missing required keys: %v", seen)
	}
}
