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
	DefaultAddr        = ":3000"
	DefaultDBPath      = "./data/flo.sqlite"
	DefaultWebDir      = "./dist"
	DefaultAuthTTL     = time.Hour
	DefaultChatModel   = "gemini-3.5-flash-lite"
	DefaultGuestModel  = "gemini-3.5-flash-lite"
	DefaultSearchModel = "gemini-3.5-flash-lite"
	DefaultImageModel  = "gemini-3.1-flash-lite-image"
	DefaultTTSModel    = "gemini-3.8-flash-lite-tts"
	// DefaultLiveModel is the only Live model family Flo supports today. Live
	// voice requires a native-audio model, so it is also the guest default:
	// guests are constrained by prompt and tool scoping, not by a cheaper
	// (and non-audio-capable) model id. Operators can still override it with
	// FLO_GUEST_LIVE_MODEL.
	DefaultLiveModel      = "gemini-3.8-live"
	DefaultGuestLiveModel = DefaultLiveModel
	DefaultTTSVoice       = "Kore"
	// DefaultTTSLanguage is the BCP-47 language of the primary household
	// language: European Portuguese. FLO_TTS_LANGUAGE overrides it.
	DefaultTTSLanguage = "pt-PT"
	DefaultTTSEnabled  = true
	DataKeyLength      = 32
)

// Config holds validated runtime configuration for the Flo backend.
type Config struct {
	Addr           string
	DBPath         string
	WebDir         string
	AuthTTL        time.Duration
	ChatModel      string
	GuestModel     string
	SearchModel    string
	ImageModel     string
	GuestLiveModel string
	AllowedOrigins []string
	// TrustedProxies lists the CIDRs/IPs whose forwarding headers may be
	// trusted for client-IP attribution (FLO_TRUSTED_PROXIES). Empty means no
	// proxy is trusted, so RemoteAddr is used verbatim.
	TrustedProxies []string
	TTSModel       string
	LiveModel      string
	TTSVoice       string
	TTSLanguage    string
	TTSEnabled     bool
	GeminiAPIKey   string
	DataKey        []byte
	SecureCookies  bool

	BootstrapOwnerPIN  string
	BootstrapOwnerName string
	BootstrapWifePIN   string
	BootstrapWifeName  string
}

// Load reads and validates configuration from process environment variables.
func Load() (Config, error) {
	return LoadFrom(os.LookupEnv)
}

// LoadFrom reads and validates configuration using the supplied env lookup function.
func LoadFrom(lookup func(string) (string, bool)) (Config, error) {
	cfg := Config{
		Addr:        envOrDefault(lookup, "FLO_ADDR", DefaultAddr),
		DBPath:      envOrDefault(lookup, "FLO_DB_PATH", DefaultDBPath),
		WebDir:      envOrDefault(lookup, "FLO_WEB_DIR", DefaultWebDir),
		AuthTTL:     DefaultAuthTTL,
		ChatModel:   envOrDefault(lookup, "FLO_CHAT_MODEL", DefaultChatModel),
		GuestModel:  envOrDefault(lookup, "FLO_GUEST_MODEL", DefaultGuestModel),
		TTSModel:    envOrDefault(lookup, "FLO_TTS_MODEL", DefaultTTSModel),
		LiveModel:   envOrDefault(lookup, "FLO_LIVE_MODEL", DefaultLiveModel),
		TTSVoice:    envOrDefault(lookup, "FLO_TTS_VOICE", DefaultTTSVoice),
		TTSLanguage: envOrDefault(lookup, "FLO_TTS_LANGUAGE", DefaultTTSLanguage),
		TTSEnabled:  DefaultTTSEnabled,
	}
	cfg.SearchModel = envOrDefault(lookup, "FLO_SEARCH_MODEL", DefaultSearchModel)
	cfg.ImageModel = envOrDefault(lookup, "FLO_IMAGE_MODEL", DefaultImageModel)
	cfg.GuestLiveModel = envOrDefault(lookup, "FLO_GUEST_LIVE_MODEL", DefaultGuestLiveModel)
	cfg.BootstrapOwnerName = envOrDefault(lookup, "FLO_BOOTSTRAP_OWNER_NAME", "Owner")
	cfg.BootstrapWifeName = envOrDefault(lookup, "FLO_BOOTSTRAP_WIFE_NAME", "Wife")
	if raw, ok := lookup("FLO_ALLOWED_ORIGINS"); ok {
		cfg.AllowedOrigins = parseAllowedOrigins(raw)
	}
	if raw, ok := lookup("FLO_TRUSTED_PROXIES"); ok {
		cfg.TrustedProxies = parseTrustedProxies(raw)
	}
	if raw, ok := lookup("FLO_BOOTSTRAP_OWNER_PIN"); ok {
		cfg.BootstrapOwnerPIN = strings.TrimSpace(raw)
	}
	if raw, ok := lookup("FLO_BOOTSTRAP_WIFE_PIN"); ok {
		cfg.BootstrapWifePIN = strings.TrimSpace(raw)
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

	if rawSecure, ok := lookup("FLO_SECURE_COOKIES"); ok && strings.TrimSpace(rawSecure) != "" {
		b, err := strconv.ParseBool(strings.TrimSpace(rawSecure))
		if err != nil {
			return Config{}, errors.New("FLO_SECURE_COOKIES must be a valid boolean")
		}
		cfg.SecureCookies = b
	}

	rawDataKey, ok := lookup("FLO_DATA_KEY")
	rawDataKey = strings.TrimSpace(rawDataKey)
	if !ok || rawDataKey == "" {
		return Config{}, errors.New("FLO_DATA_KEY is required")
	}

	decoded, err := base64.StdEncoding.DecodeString(rawDataKey)
	if err != nil {
		return Config{}, errors.New("FLO_DATA_KEY must be standard base64; generate one with: head -c32 /dev/urandom | base64")
	}
	if len(decoded) != DataKeyLength {
		return Config{}, fmt.Errorf("FLO_DATA_KEY must decode to exactly %d bytes (got %d); generate one with: head -c32 /dev/urandom | base64", DataKeyLength, len(decoded))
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
	bootstrapStatus := func(pin string) string {
		if pin != "" {
			return "[REDACTED]"
		}
		return "unset"
	}
	return fmt.Sprintf(
		"Config{Addr:%q DBPath:%q WebDir:%q AuthTTL:%s ChatModel:%q GuestModel:%q SearchModel:%q ImageModel:%q GuestLiveModel:%q TTSModel:%q LiveModel:%q TTSVoice:%q TTSLanguage:%q TTSEnabled:%t SecureCookies:%t AllowedOrigins:%q TrustedProxies:%q GeminiAPIKey:%s DataKey:%s BootstrapOwnerPIN:%s BootstrapWifePIN:%s}",
		c.Addr, c.DBPath, c.WebDir, c.AuthTTL, c.ChatModel, c.GuestModel, c.SearchModel, c.ImageModel, c.GuestLiveModel, c.TTSModel, c.LiveModel, c.TTSVoice, c.TTSLanguage, c.TTSEnabled, c.SecureCookies, c.AllowedOrigins, c.TrustedProxies, geminiStatus, dataKeyStatus, bootstrapStatus(c.BootstrapOwnerPIN), bootstrapStatus(c.BootstrapWifePIN),
	)
}

// parseAllowedOrigins splits FLO_ALLOWED_ORIGINS into normalized entries:
// surrounding whitespace and a single trailing slash are removed, empty
// entries are ignored. Matching is case-insensitive at comparison time.
func parseAllowedOrigins(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		entry := strings.TrimSpace(part)
		entry = strings.TrimSuffix(entry, "/")
		if entry == "" {
			continue
		}
		out = append(out, entry)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// parseTrustedProxies splits FLO_TRUSTED_PROXIES into trimmed, non-empty
// CIDR/IP entries. An empty or all-blank value trusts no proxy.
func parseTrustedProxies(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		entry := strings.TrimSpace(part)
		if entry == "" {
			continue
		}
		out = append(out, entry)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func envOrDefault(lookup func(string) (string, bool), key, fallback string) string {
	if v, ok := lookup(key); ok {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return fallback
}
