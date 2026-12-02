package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultAddr       = ":3000"
	DefaultDBPath     = "./data/flo.sqlite"
	DefaultWebDir     = "./dist"
	DefaultAuthTTL    = time.Hour
	DefaultChatModel  = "gemini-2.5-flash-lite"
	DefaultGuestModel = "gemini-2.5-flash-lite"
	DefaultTTSModel   = "gemini-2.5-flash-preview-tts"
	DefaultLiveModel  = "gemini-2.5-flash-native-audio-preview-09-2025"
	DefaultTTSVoice   = "Kore"
	DefaultTTSEnabled = true
	DataKeyLength     = 32
)

// Config holds validated runtime configuration for the Flo backend.
type Config struct {
	Addr         string
	DBPath       string
	WebDir       string
	AuthTTL      time.Duration
	ChatModel    string
	GuestModel   string
	TTSModel     string
	LiveModel    string
	TTSVoice     string
	TTSEnabled   bool
	GeminiAPIKey string
	DataKey      []byte
}

// Load reads and validates configuration from process environment variables.
func Load() (Config, error) {
	return LoadFrom(os.LookupEnv)
}

// LoadFrom reads and validates configuration using the supplied env lookup function.
func LoadFrom(lookup func(string) (string, bool)) (Config, error) {
	cfg := Config{
		Addr:       envOrDefault(lookup, "FLO_ADDR", DefaultAddr),
		DBPath:     envOrDefault(lookup, "FLO_DB_PATH", DefaultDBPath),
		WebDir:     envOrDefault(lookup, "FLO_WEB_DIR", DefaultWebDir),
		AuthTTL:    DefaultAuthTTL,
		ChatModel:  envOrDefault(lookup, "FLO_CHAT_MODEL", DefaultChatModel),
		GuestModel: envOrDefault(lookup, "FLO_GUEST_MODEL", DefaultGuestModel),
		TTSModel:   envOrDefault(lookup, "FLO_TTS_MODEL", DefaultTTSModel),
		LiveModel:  envOrDefault(lookup, "FLO_LIVE_MODEL", DefaultLiveModel),
		TTSVoice:   envOrDefault(lookup, "FLO_TTS_VOICE", DefaultTTSVoice),
		TTSEnabled: DefaultTTSEnabled,
	}

	if rawKey, ok := lookup("GEMINI_API_KEY"); ok {
		cfg.GeminiAPIKey = strings.TrimSpace(rawKey)
	}

	if rawTTL, ok := lookup("FLO_AUTH_TTL"); ok && strings.TrimSpace(rawTTL) != "" {
		d, err := time.ParseDuration(strings.TrimSpace(rawTTL))
		if err != nil || d <= 0 {
			return Config{}, errors.New("FLO_AUTH_TTL must be a positive duration")
		}
		cfg.AuthTTL = d
	}

	if rawTTS, ok := lookup("FLO_TTS_ENABLED"); ok && strings.TrimSpace(rawTTS) != "" {
		b, err := strconv.ParseBool(strings.TrimSpace(rawTTS))
		if err != nil {
			return Config{}, errors.New("FLO_TTS_ENABLED must be a valid boolean")
		}
		cfg.TTSEnabled = b
	}

	rawDataKey, ok := lookup("FLO_DATA_KEY")
	rawDataKey = strings.TrimSpace(rawDataKey)
	if !ok || rawDataKey == "" {
		return Config{}, errors.New("FLO_DATA_KEY is required")
	}

	decoded, err := base64.StdEncoding.DecodeString(rawDataKey)
	if err != nil {
		return Config{}, errors.New("FLO_DATA_KEY must be valid standard base64")
	}
	if len(decoded) != DataKeyLength {
		return Config{}, fmt.Errorf("FLO_DATA_KEY must decode to %d bytes, got %d", DataKeyLength, len(decoded))
	}
	cfg.DataKey = decoded

	return cfg, nil
}

// String returns a redacted representation safe for logs.
func (c Config) String() string {
	geminiStatus := "unset"
	if c.GeminiAPIKey != "" {
		geminiStatus = "[REDACTED]"
	}
	dataKeyStatus := "unset"
	if len(c.DataKey) > 0 {
		dataKeyStatus = "[REDACTED]"
	}
	return fmt.Sprintf(
		"Config{Addr:%q DBPath:%q WebDir:%q AuthTTL:%s ChatModel:%q GuestModel:%q TTSModel:%q LiveModel:%q TTSVoice:%q TTSEnabled:%t GeminiAPIKey:%s DataKey:%s}",
		c.Addr, c.DBPath, c.WebDir, c.AuthTTL, c.ChatModel, c.GuestModel, c.TTSModel, c.LiveModel, c.TTSVoice, c.TTSEnabled, geminiStatus, dataKeyStatus,
	)
}

func envOrDefault(lookup func(string) (string, bool), key, fallback string) string {
	if v, ok := lookup(key); ok {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return fallback
}
