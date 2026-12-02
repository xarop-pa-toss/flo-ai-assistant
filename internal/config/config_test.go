package config

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"
	"time"
)

func makeLookup(values map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) {
		v, ok := values[k]
		return v, ok
	}
}

func validKeyBase64() (string, []byte) {
	raw := bytes.Repeat([]byte{0x5a}, DataKeyLength)
	return base64.StdEncoding.EncodeToString(raw), raw
}

func TestLoadDefaults(t *testing.T) {
	keyB64, keyRaw := validKeyBase64()
	cfg, err := LoadFrom(makeLookup(map[string]string{
		"FLO_DATA_KEY": keyB64,
	}))
	if err != nil {
		t.Fatalf("LoadFrom returned unexpected error: %v", err)
	}

	if cfg.Addr != DefaultAddr {
		t.Errorf("Addr = %q, want %q", cfg.Addr, DefaultAddr)
	}
	if cfg.DBPath != DefaultDBPath {
		t.Errorf("DBPath = %q, want %q", cfg.DBPath, DefaultDBPath)
	}
	if cfg.WebDir != DefaultWebDir {
		t.Errorf("WebDir = %q, want %q", cfg.WebDir, DefaultWebDir)
	}
	if cfg.AuthTTL != DefaultAuthTTL {
		t.Errorf("AuthTTL = %s, want %s", cfg.AuthTTL, DefaultAuthTTL)
	}
	if cfg.GuestModel != DefaultGuestModel {
		t.Errorf("GuestModel = %q, want %q", cfg.GuestModel, DefaultGuestModel)
	}
	if cfg.TTSEnabled != DefaultTTSEnabled {
		t.Errorf("TTSEnabled = %t, want %t", cfg.TTSEnabled, DefaultTTSEnabled)
	}
	if cfg.GeminiAPIKey != "" {
		t.Errorf("GeminiAPIKey = %q, want empty", cfg.GeminiAPIKey)
	}
	if !bytes.Equal(cfg.DataKey, keyRaw) {
		t.Errorf("DataKey mismatch: got %d bytes", len(cfg.DataKey))
	}
}

func TestLoadCustomValuesAndRedaction(t *testing.T) {
	keyB64, _ := validKeyBase64()
	geminiSecret := "AIzaSySuperSecretGeminiKey12345"

	cfg, err := LoadFrom(makeLookup(map[string]string{
		"FLO_ADDR":        "127.0.0.1:4040",
		"FLO_DB_PATH":     "/tmp/custom.sqlite",
		"FLO_WEB_DIR":     "/tmp/web",
		"FLO_AUTH_TTL":    "30m",
		"FLO_GUEST_MODEL": "gemini-flash-custom",
		"FLO_TTS_ENABLED": "false",
		"GEMINI_API_KEY":  geminiSecret,
		"FLO_DATA_KEY":    keyB64,
	}))
	if err != nil {
		t.Fatalf("LoadFrom returned unexpected error: %v", err)
	}

	if cfg.Addr != "127.0.0.1:4040" {
		t.Errorf("Addr = %q, want 127.0.0.1:4040", cfg.Addr)
	}
	if cfg.AuthTTL != 30*time.Minute {
		t.Errorf("AuthTTL = %s, want 30m", cfg.AuthTTL)
	}
	if cfg.TTSEnabled {
		t.Errorf("TTSEnabled = true, want false")
	}

	rendered := cfg.String()
	if strings.Contains(rendered, geminiSecret) {
		t.Fatalf("Config.String() leaked GEMINI_API_KEY")
	}
	if strings.Contains(rendered, keyB64) {
		t.Fatalf("Config.String() leaked base64 FLO_DATA_KEY")
	}
	if strings.Contains(rendered, string(cfg.DataKey)) {
		t.Fatalf("Config.String() leaked raw FLO_DATA_KEY")
	}
}

func TestLoadInvalidDataKey(t *testing.T) {
	shortKey := base64.StdEncoding.EncodeToString([]byte("too-short-secret-key"))
	longKey := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x33}, 40))
	malformedKey := "not!valid!base64!secret-payload"

	cases := []struct {
		name      string
		env       map[string]string
		secretRef string
	}{
		{name: "missing", env: map[string]string{}},
		{name: "empty", env: map[string]string{"FLO_DATA_KEY": "   "}},
		{name: "malformed", env: map[string]string{"FLO_DATA_KEY": malformedKey}, secretRef: malformedKey},
		{name: "too_short", env: map[string]string{"FLO_DATA_KEY": shortKey}, secretRef: shortKey},
		{name: "too_long", env: map[string]string{"FLO_DATA_KEY": longKey}, secretRef: longKey},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := LoadFrom(makeLookup(tc.env))
			if err == nil {
				t.Fatalf("expected error for %s FLO_DATA_KEY, got nil", tc.name)
			}
			if tc.secretRef != "" && strings.Contains(err.Error(), tc.secretRef) {
				t.Fatalf("error message leaked FLO_DATA_KEY value: %v", err)
			}
		})
	}
}

func TestLoadInvalidTTLAndBool(t *testing.T) {
	keyB64, _ := validKeyBase64()

	for _, badTTL := range []string{"notaduration", "0s", "-10m"} {
		t.Run("ttl_"+badTTL, func(t *testing.T) {
			_, err := LoadFrom(makeLookup(map[string]string{
				"FLO_DATA_KEY": keyB64,
				"FLO_AUTH_TTL": badTTL,
			}))
			if err == nil {
				t.Fatalf("expected error for FLO_AUTH_TTL=%q, got nil", badTTL)
			}
		})
	}

	_, err := LoadFrom(makeLookup(map[string]string{
		"FLO_DATA_KEY":    keyB64,
		"FLO_TTS_ENABLED": "sometimes",
	}))
	if err == nil {
		t.Fatalf("expected error for invalid FLO_TTS_ENABLED, got nil")
	}
}
