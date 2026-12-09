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

func TestLoadMusicDefaults(t *testing.T) {
	keyB64, _ := validKeyBase64()
	cfg, err := LoadFrom(makeLookup(map[string]string{"FLO_DATA_KEY": keyB64}))
	if err != nil {
		t.Fatalf("LoadFrom returned unexpected error: %v", err)
	}
	if cfg.TTSVoice != "Leda" {
		t.Errorf("TTSVoice = %q, want Leda", cfg.TTSVoice)
	}
	if cfg.MusicDir != "./data/music" {
		t.Errorf("MusicDir = %q, want ./data/music", cfg.MusicDir)
	}
	if cfg.MusicDefaultGain != 0.25 {
		t.Errorf("MusicDefaultGain = %v, want 0.25", cfg.MusicDefaultGain)
	}
	if cfg.MusicAllowHTTP {
		t.Error("MusicAllowHTTP = true, want false")
	}
	if !cfg.MusicRadioPTEnabled {
		t.Error("MusicRadioPTEnabled = false, want true")
	}
	if cfg.MusicRadioBrowserURL != DefaultRadioBrowserURL {
		t.Errorf("MusicRadioBrowserURL = %q, want the radio-browser default", cfg.MusicRadioBrowserURL)
	}
	if cfg.MusicRadioPTRefresh != DefaultRadioPTRefresh {
		t.Errorf("MusicRadioPTRefresh = %v, want %v", cfg.MusicRadioPTRefresh, DefaultRadioPTRefresh)
	}
	if len(cfg.MusicRadioPTStations) != 6 || cfg.MusicRadioPTStations[0] != "Antena 3" || cfg.MusicRadioPTStations[5] != "Mega Hits" {
		t.Fatalf("MusicRadioPTStations = %+v, want the six curated names in order", cfg.MusicRadioPTStations)
	}
	for _, name := range cfg.MusicRadioPTStations {
		if name == "Rádio Comercial" || name == "RFM" {
			t.Fatalf("MusicRadioPTStations includes excluded station %q", name)
		}
	}
	// No compiled-in stations: Portuguese radio comes from the curated
	// radio-browser catalogue, and a hardcoded Comercial would contradict the
	// allowlist the operator asked for.
	if len(cfg.MusicSources) != 0 {
		t.Fatalf("MusicSources = %+v, want no static defaults", cfg.MusicSources)
	}
	if line := cfg.String(); !strings.Contains(line, "MusicDir:") || !strings.Contains(line, "MusicDefaultGain:0.25") {
		t.Errorf("String() = %q, want the music fields", line)
	}
}

func TestLoadInvalidMusicSettings(t *testing.T) {
	keyB64, _ := validKeyBase64()
	cases := []struct {
		name   string
		env    map[string]string
		wantIn string
	}{
		{"gain above range", map[string]string{"FLO_DEFAULT_MUSIC_GAIN": "1.5"}, "FLO_DEFAULT_MUSIC_GAIN"},
		{"gain not a number", map[string]string{"FLO_DEFAULT_MUSIC_GAIN": "louder"}, "FLO_DEFAULT_MUSIC_GAIN"},
		{"allow-http not a bool", map[string]string{"FLO_MUSIC_ALLOW_HTTP": "maybe"}, "FLO_MUSIC_ALLOW_HTTP"},
		{"malformed sources", map[string]string{"FLO_MUSIC_SOURCES": "not json"}, "FLO_MUSIC_SOURCES"},
		{"http source without opt-in", map[string]string{
			"FLO_MUSIC_SOURCES": `[{"id":"a","label":"A","url":"http://example.com/stream.mp3"}]`,
		}, "FLO_MUSIC_ALLOW_HTTP"},
		{"duplicate id", map[string]string{
			"FLO_MUSIC_SOURCES": `[{"id":"a","label":"A","url":"https://a"},{"id":"a","label":"B","url":"https://b"}]`,
		}, "duplicate id"},
		{"bad id", map[string]string{
			"FLO_MUSIC_SOURCES": `[{"id":"A B","label":"A","url":"https://a"}]`,
		}, "id must match"},
		{"blank label", map[string]string{
			"FLO_MUSIC_SOURCES": `[{"id":"a","label":"  ","url":"https://a"}]`,
		}, "label"},
		{"relative url", map[string]string{
			"FLO_MUSIC_SOURCES": `[{"id":"a","label":"A","url":"/stream.mp3"}]`,
		}, "absolute URL"},
		{"gain below range", map[string]string{"FLO_DEFAULT_MUSIC_GAIN": "-0.1"}, "FLO_DEFAULT_MUSIC_GAIN"},
		{"somafm format not whitelisted", map[string]string{"FLO_MUSIC_SOMAFM_FORMAT": "ogg"}, "FLO_MUSIC_SOMAFM_FORMAT"},
		{"somafm refresh garbage", map[string]string{"FLO_MUSIC_SOMAFM_REFRESH": "often"}, "FLO_MUSIC_SOMAFM_REFRESH"},
		{"somafm refresh negative", map[string]string{"FLO_MUSIC_SOMAFM_REFRESH": "-5m"}, "FLO_MUSIC_SOMAFM_REFRESH"},
		{"somafm host with scheme", map[string]string{"FLO_MUSIC_SOMAFM_HOST": "https://ice5.somafm.com"}, "FLO_MUSIC_SOMAFM_HOST"},
		{"somafm host with port", map[string]string{"FLO_MUSIC_SOMAFM_HOST": "ice5.somafm.com:80"}, "FLO_MUSIC_SOMAFM_HOST"},
		{"somafm host with path", map[string]string{"FLO_MUSIC_SOMAFM_HOST": "ice5.somafm.com/stream"}, "FLO_MUSIC_SOMAFM_HOST"},
		{"somafm host with dot-dot", map[string]string{"FLO_MUSIC_SOMAFM_HOST": "ice5..somafm.com"}, "FLO_MUSIC_SOMAFM_HOST"},
		{"somafm fallback host invalid", map[string]string{"FLO_MUSIC_SOMAFM_FALLBACK_HOST": "ice6.somafm.com/"}, "FLO_MUSIC_SOMAFM_FALLBACK_HOST"},
		{"radio enabled not a bool", map[string]string{"FLO_RADIO_PT_ENABLED": "maybe"}, "FLO_RADIO_PT_ENABLED"},
		{"radio refresh garbage", map[string]string{"FLO_RADIO_PT_REFRESH": "often"}, "FLO_RADIO_PT_REFRESH"},
		{"radio refresh negative", map[string]string{"FLO_RADIO_PT_REFRESH": "-5m"}, "FLO_RADIO_PT_REFRESH"},
		{"radio url not absolute", map[string]string{"FLO_RADIO_BROWSER_URL": "/stations"}, "FLO_RADIO_BROWSER_URL"},
		{"radio url wrong scheme", map[string]string{"FLO_RADIO_BROWSER_URL": "ftp://example.com/stations"}, "FLO_RADIO_BROWSER_URL"},
		{"radio stations blank", map[string]string{"FLO_RADIO_PT_STATIONS": " , "}, "FLO_RADIO_PT_STATIONS"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := map[string]string{"FLO_DATA_KEY": keyB64}
			for key, value := range tc.env {
				env[key] = value
			}
			_, err := LoadFrom(makeLookup(env))
			if err == nil {
				t.Fatalf("LoadFrom accepted invalid music config")
			}
			if !strings.Contains(err.Error(), tc.wantIn) {
				t.Fatalf("error = %q, want it to mention %q", err, tc.wantIn)
			}
		})
	}
}

func TestLoadMusicHTTPSourceWithOptIn(t *testing.T) {
	keyB64, _ := validKeyBase64()
	cfg, err := LoadFrom(makeLookup(map[string]string{
		"FLO_DATA_KEY":           keyB64,
		"FLO_MUSIC_ALLOW_HTTP":   "true",
		"FLO_MUSIC_SOURCES":      `[{"id":"local","label":" Local ","url":"http://192.168.1.9:8000/radio.mp3"}]`,
		"FLO_DEFAULT_MUSIC_GAIN": "0",
	}))
	if err != nil {
		t.Fatalf("LoadFrom returned unexpected error: %v", err)
	}
	if !cfg.MusicAllowHTTP {
		t.Error("MusicAllowHTTP = false, want true")
	}
	if cfg.MusicDefaultGain != 0 {
		t.Errorf("MusicDefaultGain = %v, want 0", cfg.MusicDefaultGain)
	}
	if got := cfg.MusicSources; len(got) != 1 || got[0].Label != "Local" || got[0].URL != "http://192.168.1.9:8000/radio.mp3" {
		t.Fatalf("MusicSources = %+v, want the trimmed local stream", got)
	}
}

func TestLoadSomaFMSettings(t *testing.T) {
	keyB64, _ := validKeyBase64()
	cfg, err := LoadFrom(makeLookup(map[string]string{
		"FLO_DATA_KEY":             keyB64,
		"FLO_MUSIC_SOMAFM_ENABLED": "false",
		"FLO_MUSIC_SOMAFM_FORMAT":  "AAC-64",
		"FLO_MUSIC_SOMAFM_HOST":    "ICE5.SomaFM.com",
		"FLO_MUSIC_SOMAFM_REFRESH": "0",
	}))
	if err != nil {
		t.Fatalf("LoadFrom returned unexpected error: %v", err)
	}
	if cfg.MusicSomaFMEnabled {
		t.Error("MusicSomaFMEnabled = true, want false")
	}
	if cfg.MusicSomaFMFormat != "aac-64" {
		t.Errorf("MusicSomaFMFormat = %q, want aac-64", cfg.MusicSomaFMFormat)
	}
	if cfg.MusicSomaFMHost != "ice5.somafm.com" {
		t.Errorf("MusicSomaFMHost = %q, want the lowercased bare host", cfg.MusicSomaFMHost)
	}
	if cfg.MusicSomaFMRefresh != 0 {
		t.Errorf("MusicSomaFMRefresh = %s, want 0 (repeating refresh disabled)", cfg.MusicSomaFMRefresh)
	}
}

func TestParseSomaFMHost(t *testing.T) {
	valid := map[string]string{
		"ice5.somafm.com":     "ice5.somafm.com",
		"  ICE6.SomaFM.com  ": "ice6.somafm.com",
		"localhost":           "localhost",
	}
	for raw, want := range valid {
		got, err := parseSomaFMHost(raw)
		if err != nil {
			t.Errorf("parseSomaFMHost(%q) error = %v", raw, err)
			continue
		}
		if got != want {
			t.Errorf("parseSomaFMHost(%q) = %q, want %q", raw, got, want)
		}
	}
	for _, raw := range []string{"https://ice5.somafm.com", "ice5.somafm.com:80", "ice5.somafm.com/x", "ice5..somafm.com", "", " ", "-ice5.somafm.com"} {
		if got, err := parseSomaFMHost(raw); err == nil {
			t.Errorf("parseSomaFMHost(%q) = %q, want an error", raw, got)
		}
	}
}
