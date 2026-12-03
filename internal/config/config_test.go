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
	if cfg.ChatModel != DefaultChatModel {
		t.Errorf("ChatModel = %q, want %q", cfg.ChatModel, DefaultChatModel)
	}
	if cfg.GuestModel != DefaultGuestModel {
		t.Errorf("GuestModel = %q, want %q", cfg.GuestModel, DefaultGuestModel)
	}
	if cfg.GuestLiveModel != DefaultGuestLiveModel {
		t.Errorf("GuestLiveModel = %q, want %q", cfg.GuestLiveModel, DefaultGuestLiveModel)
	}
	if cfg.GuestLiveModel != DefaultLiveModel {
		t.Errorf("GuestLiveModel = %q, want the native-audio Live model %q", cfg.GuestLiveModel, DefaultLiveModel)
	}
	if len(cfg.AllowedOrigins) != 0 {
		t.Errorf("AllowedOrigins = %v, want empty (same-origin only)", cfg.AllowedOrigins)
	}
	if cfg.TTSModel != DefaultTTSModel {
		t.Errorf("TTSModel = %q, want %q", cfg.TTSModel, DefaultTTSModel)
	}
	if cfg.LiveModel != DefaultLiveModel {
		t.Errorf("LiveModel = %q, want %q", cfg.LiveModel, DefaultLiveModel)
	}
	if cfg.TTSVoice != DefaultTTSVoice {
		t.Errorf("TTSVoice = %q, want %q", cfg.TTSVoice, DefaultTTSVoice)
	}
	if cfg.TTSLanguage != DefaultTTSLanguage {
		t.Errorf("TTSLanguage = %q, want %q", cfg.TTSLanguage, DefaultTTSLanguage)
	}
	if DefaultTTSLanguage != "pt-PT" {
		t.Errorf("DefaultTTSLanguage = %q, want pt-PT", DefaultTTSLanguage)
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
		"FLO_ADDR":             "127.0.0.1:4040",
		"FLO_DB_PATH":          "/tmp/custom.sqlite",
		"FLO_WEB_DIR":          "/tmp/web",
		"FLO_AUTH_TTL":         "30m",
		"FLO_CHAT_MODEL":       "gemini-2.5-flash",
		"FLO_GUEST_MODEL":      "gemini-flash-custom",
		"FLO_GUEST_LIVE_MODEL": "gemini-guest-live-custom",
		"FLO_TTS_MODEL":        "gemini-tts-custom",
		"FLO_LIVE_MODEL":       "gemini-live-custom",
		"FLO_TTS_VOICE":        "Puck",
		"FLO_TTS_ENABLED":      "false",
		"FLO_TTS_LANGUAGE":     "pt-BR",
		"FLO_ALLOWED_ORIGINS":  " http://localhost:5173/ , https://flo.home ",
		"GEMINI_API_KEY":       geminiSecret,
		"FLO_DATA_KEY":         keyB64,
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
	if cfg.ChatModel != "gemini-2.5-flash" {
		t.Errorf("ChatModel = %q, want gemini-2.5-flash", cfg.ChatModel)
	}
	if cfg.GuestModel != "gemini-flash-custom" {
		t.Errorf("GuestModel = %q, want gemini-flash-custom", cfg.GuestModel)
	}
	if cfg.GuestLiveModel != "gemini-guest-live-custom" {
		t.Errorf("GuestLiveModel = %q, want gemini-guest-live-custom", cfg.GuestLiveModel)
	}
	if cfg.TTSModel != "gemini-tts-custom" {
		t.Errorf("TTSModel = %q, want gemini-tts-custom", cfg.TTSModel)
	}
	if cfg.LiveModel != "gemini-live-custom" {
		t.Errorf("LiveModel = %q, want gemini-live-custom", cfg.LiveModel)
	}
	if cfg.TTSVoice != "Puck" {
		t.Errorf("TTSVoice = %q, want Puck", cfg.TTSVoice)
	}
	if cfg.TTSLanguage != "pt-BR" {
		t.Errorf("TTSLanguage = %q, want pt-BR", cfg.TTSLanguage)
	}
	if cfg.TTSEnabled {
		t.Errorf("TTSEnabled = true, want false")
	}

	wantOrigins := []string{"http://localhost:5173", "https://flo.home"}
	if len(cfg.AllowedOrigins) != len(wantOrigins) {
		t.Fatalf("AllowedOrigins = %v, want %v", cfg.AllowedOrigins, wantOrigins)
	}
	for i, want := range wantOrigins {
		if cfg.AllowedOrigins[i] != want {
			t.Errorf("AllowedOrigins[%d] = %q, want %q", i, cfg.AllowedOrigins[i], want)
		}
	}

	rendered := cfg.String()
	for _, want := range []string{"gemini-2.5-flash", "gemini-flash-custom", "gemini-tts-custom", "gemini-live-custom", "Puck", "pt-BR"} {
		if !strings.Contains(rendered, want) {
			t.Errorf("Config.String() missing %q: %s", want, rendered)
		}
	}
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

func TestLoadDataKeyErrorMessagesNameTheFix(t *testing.T) {
	generate := "generate one with: head -c32 /dev/urandom | base64"

	t.Run("not base64", func(t *testing.T) {
		_, err := LoadFrom(makeLookup(map[string]string{"FLO_DATA_KEY": "not!valid!base64"}))
		if err == nil {
			t.Fatal("expected error for malformed FLO_DATA_KEY, got nil")
		}
		want := "FLO_DATA_KEY must be standard base64; " + generate
		if err.Error() != want {
			t.Fatalf("error = %q, want %q", err.Error(), want)
		}
	})

	t.Run("26 bytes", func(t *testing.T) {
		key := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x41}, 26))
		_, err := LoadFrom(makeLookup(map[string]string{"FLO_DATA_KEY": key}))
		if err == nil {
			t.Fatal("expected error for 26-byte FLO_DATA_KEY, got nil")
		}
		want := "FLO_DATA_KEY must decode to exactly 32 bytes (got 26); " + generate
		if err.Error() != want {
			t.Fatalf("error = %q, want %q", err.Error(), want)
		}
		if strings.Contains(err.Error(), key) {
			t.Fatalf("error message leaked FLO_DATA_KEY value: %v", err)
		}
	})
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
