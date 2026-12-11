package config

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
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
	DefaultTTSVoice       = "Leda"
	// DefaultTTSLanguage is the BCP-47 language of the primary household
	// language: European Portuguese. FLO_TTS_LANGUAGE overrides it.
	DefaultTTSLanguage = "pt-PT"
	DefaultTTSEnabled  = true
	// DefaultLiveGrounding keeps spoken answers current out of the box; the
	// dialer falls back to an ungrounded session when the model refuses.
	DefaultLiveGrounding = true
	// DefaultLiveTools turns the voice tool bridge on: the operator can fall
	// back to a pure conversation session with FLO_LIVE_TOOLS=false.
	DefaultLiveTools = true
	DataKeyLength    = 32

	// DefaultMusicDir holds the operator's own audio files, served by Go.
	DefaultMusicDir = "./data/music"
	// DefaultNavidromeURL is Soulbeet's same-origin Subsonic proxy. Flo keeps
	// credentials server-side and never exposes this URL to the browser.
	DefaultNavidromeURL = "https://music.home/api/navidrome-proxy/rest"
	// DefaultMusicGain is the room gain Flo starts a fresh playback at. It is
	// a policy value, not a per-user preference: the UI applies it on the
	// first music request unless the actor chooses their stored gain.
	DefaultMusicGain = 0.25
	// DefaultMusicUploadMB caps a browser upload, and 0 disables uploads.
	DefaultMusicUploadMB = 200
	// DefaultMusicAllowHTTP keeps stream sources https-only unless the
	// operator explicitly opts into a plain-http station.
	DefaultMusicAllowHTTP = false
	// DefaultSomaFMEnabled adds SomaFM's 51 curated channels to the music
	// sources.
	DefaultSomaFMEnabled = true
	// DefaultSomaFMFormat picks the stream quality suffix. SomaFM serves the
	// same channel at 128 kbps mp3/aac and 64/32 kbps aac.
	DefaultSomaFMFormat = "mp3"
	// DefaultSomaFMHost and DefaultSomaFMFallbackHost are the two ice hosts
	// verified to answer a browser User-Agent with 206; the fallback is used
	// when the primary fails a startup probe.
	DefaultSomaFMHost         = "ice5.somafm.com"
	DefaultSomaFMFallbackHost = "ice6.somafm.com"
	// DefaultSomaFMRefresh is how often the channel catalogue is refetched.
	DefaultSomaFMRefresh = 12 * time.Hour
	// DefaultRadioPTEnabled adds the curated Portuguese radio allowlist on top
	// of the configured sources and SomaFM.
	DefaultRadioPTEnabled = true
	// DefaultRadioBrowserURL lists Portuguese stations by popularity. It is
	// keyless; radio-browser asks only for a descriptive User-Agent.
	DefaultRadioBrowserURL = "https://de1.api.radio-browser.info/json/stations/search?countrycode=PT&hidebroken=true&order=clickcount&reverse=true"
	// DefaultRadioPTRefresh is how often the Portuguese catalogue is refetched.
	DefaultRadioPTRefresh = 12 * time.Hour
	// DefaultRadioPTStations is the curated visible list, in display order. It
	// deliberately excludes Rádio Comercial and RFM.
	DefaultRadioPTStations = "Antena 3, M80, Rádio Radar, Antena 1, Renascença, Mega Hits"

	// DefaultAIProvider selects the text-chat backend: gemini or opencode.
	DefaultAIProvider = "gemini"
	// DefaultOpenCodeBaseURL is the Go-plan inference base URL.
	DefaultOpenCodeBaseURL = "https://opencode.ai/inference/go"
	// DefaultOpenCodePlan is the Go plan tier used for allowance math.
	DefaultOpenCodePlan = "go"
	// DefaultAdminElevationTTL is how long an owner PIN unlock lasts.
	DefaultAdminElevationTTL = 15 * time.Minute
	// MinAdminElevationTTL and MaxAdminElevationTTL clamp the configured value.
	MinAdminElevationTTL = time.Minute
	MaxAdminElevationTTL = time.Hour

	// DefaultMusicSourcesJSON is the validated default static station list.
	// Empty on purpose: Portuguese radio now comes from the curated
	// radio-browser catalogue (internal/music/radioplaylist), so a compiled-in
	// TSF and Rádio Comercial pair would only duplicate it — and the operator
	// asked for the allowlist without Comercial.
	DefaultMusicSourcesJSON = `[]`
)

// musicSourceIDPattern bounds a stream id: lowercase letters, digits, dash.
var musicSourceIDPattern = regexp.MustCompile(`^[a-z0-9-]{1,32}$`)

// MusicSource is one configured radio stream. URLs never reach the browser
// through GET /api/music/sources; only id and label do.
type MusicSource struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	URL   string `json:"url"`
}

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
	// LiveGrounding enables the google_search tool on the Gemini Live session,
	// so spoken turns can answer fresh questions without leaving the low-latency
	// audio path. A model that rejects the tool retries once without it.
	LiveGrounding bool
	// LiveTools lets the voice model call the non-destructive Flo tools
	// (music, todo reads, calendar reads, maps). Destructive tools stay on the
	// typed path, which has an approval surface.
	LiveTools bool
	MusicDir  string
	// MusicUploadMaxBytes is the browser upload cap in bytes; 0 disables the
	// owner upload endpoint.
	MusicUploadMaxBytes int64
	// MusicDefaultGain is the default playback gain in [0,1]; the percent
	// shown to users is round(MusicDefaultGain*100).
	MusicDefaultGain float64
	MusicSources     []MusicSource
	MusicAllowHTTP   bool
	// SomaFM catalogue settings. The snapshot is always served; these only
	// control enrichment and the derived stream URLs.
	MusicSomaFMEnabled      bool
	MusicSomaFMFormat       string
	MusicSomaFMHost         string
	MusicSomaFMFallbackHost string
	MusicSomaFMRefresh      time.Duration
	// Portuguese radio (radio-browser) settings. Only MusicRadioPTStations is
	// visible; the allowlist keeps the whole country out of the UI.
	MusicRadioPTEnabled  bool
	MusicRadioBrowserURL string
	MusicRadioPTRefresh  time.Duration
	MusicRadioPTStations []string
	GeminiAPIKey         string
	// AIProvider is the text-chat backend: "gemini" or "opencode".
	AIProvider string
	// OpenCode settings drive the Go-plan client and the settings panel.
	OpenCodeBaseURL       string
	OpenCodePlan          string
	OpenCodeFallbackModel string
	OpenCodeAPIKey        string
	// AdminElevationTTL bounds how long an owner PIN unlock lasts.
	AdminElevationTTL time.Duration
	// SoulbeetMCPURL is the absolute URL of the household remote MCP server,
	// normally https://music.home/mcp. Empty disables the integration.
	SoulbeetMCPURL string
	// HubServicesURL is the absolute URL of the house's published hostname
	// list, a flat JSON array such as ["docs.home","photos.home"]. Empty
	// means the hand-written list in src/hub/services.ts is the whole hub.
	HubServicesURL string
	// NavidromeURL, NavidromeUser and NavidromePassword reach the household
	// music server's Subsonic API. Missing user or password disables the
	// remote library; the credentials never leave the server.
	NavidromeURL      string
	NavidromeUser     string
	NavidromePassword string
	DataKey           []byte
	SecureCookies     bool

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
		Addr:          envOrDefault(lookup, "FLO_ADDR", DefaultAddr),
		DBPath:        envOrDefault(lookup, "FLO_DB_PATH", DefaultDBPath),
		WebDir:        envOrDefault(lookup, "FLO_WEB_DIR", DefaultWebDir),
		AuthTTL:       DefaultAuthTTL,
		ChatModel:     envOrDefault(lookup, "FLO_CHAT_MODEL", DefaultChatModel),
		GuestModel:    envOrDefault(lookup, "FLO_GUEST_MODEL", DefaultGuestModel),
		TTSModel:      envOrDefault(lookup, "FLO_TTS_MODEL", DefaultTTSModel),
		LiveModel:     envOrDefault(lookup, "FLO_LIVE_MODEL", DefaultLiveModel),
		TTSVoice:      envOrDefault(lookup, "FLO_TTS_VOICE", DefaultTTSVoice),
		TTSLanguage:   envOrDefault(lookup, "FLO_TTS_LANGUAGE", DefaultTTSLanguage),
		TTSEnabled:    DefaultTTSEnabled,
		LiveGrounding: DefaultLiveGrounding,
		LiveTools:     DefaultLiveTools,
	}
	cfg.SearchModel = envOrDefault(lookup, "FLO_SEARCH_MODEL", DefaultSearchModel)
	cfg.ImageModel = envOrDefault(lookup, "FLO_IMAGE_MODEL", DefaultImageModel)
	cfg.GuestLiveModel = envOrDefault(lookup, "FLO_GUEST_LIVE_MODEL", DefaultGuestLiveModel)
	cfg.MusicDir = envOrDefault(lookup, "FLO_MUSIC_DIR", DefaultMusicDir)
	cfg.MusicUploadMaxBytes = int64(DefaultMusicUploadMB) << 20
	cfg.MusicDefaultGain = DefaultMusicGain
	cfg.MusicAllowHTTP = DefaultMusicAllowHTTP
	cfg.MusicSomaFMEnabled = DefaultSomaFMEnabled
	cfg.MusicSomaFMFormat = DefaultSomaFMFormat
	cfg.MusicSomaFMHost = DefaultSomaFMHost
	cfg.MusicSomaFMFallbackHost = DefaultSomaFMFallbackHost
	cfg.MusicSomaFMRefresh = DefaultSomaFMRefresh
	cfg.MusicRadioPTEnabled = DefaultRadioPTEnabled
	cfg.MusicRadioBrowserURL = DefaultRadioBrowserURL
	cfg.MusicRadioPTRefresh = DefaultRadioPTRefresh
	cfg.MusicRadioPTStations = splitRadioStations(DefaultRadioPTStations)
	cfg.BootstrapOwnerName = envOrDefault(lookup, "FLO_BOOTSTRAP_OWNER_NAME", "Owner")
	cfg.BootstrapWifeName = envOrDefault(lookup, "FLO_BOOTSTRAP_WIFE_NAME", "Wife")
	cfg.AIProvider = strings.ToLower(envOrDefault(lookup, "FLO_AI_PROVIDER", DefaultAIProvider))
	cfg.OpenCodeBaseURL = strings.TrimRight(strings.TrimSpace(envOrDefault(lookup, "FLO_OPENCODE_BASE_URL", DefaultOpenCodeBaseURL)), "/")
	cfg.OpenCodePlan = strings.ToLower(envOrDefault(lookup, "FLO_OPENCODE_PLAN", DefaultOpenCodePlan))
	cfg.OpenCodeFallbackModel = strings.TrimSpace(envOrDefault(lookup, "FLO_OPENCODE_FALLBACK_MODEL", ""))
	cfg.OpenCodeAPIKey = strings.TrimSpace(envOrDefault(lookup, "FLO_OPENCODE_API_KEY", ""))
	cfg.SoulbeetMCPURL = strings.TrimRight(strings.TrimSpace(envOrDefault(lookup, "FLO_SOULBEET_MCP_URL", "")), "/")
	cfg.HubServicesURL = strings.TrimRight(strings.TrimSpace(envOrDefault(lookup, "FLO_HUB_SERVICES_URL", "")), "/")
	cfg.NavidromeURL = strings.TrimRight(strings.TrimSpace(envOrDefault(lookup, "FLO_NAVIDROME_URL", DefaultNavidromeURL)), "/")
	cfg.NavidromeUser = strings.TrimSpace(envOrDefault(lookup, "FLO_NAVIDROME_USER", ""))
	if raw, ok := lookup("FLO_NAVIDROME_PASSWORD"); ok {
		cfg.NavidromePassword = strings.TrimSpace(raw)
	}
	cfg.AdminElevationTTL = DefaultAdminElevationTTL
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

	switch cfg.AIProvider {
	case "gemini", "opencode":
	default:
		return Config{}, fmt.Errorf("FLO_AI_PROVIDER must be one of gemini, opencode (got %q)", cfg.AIProvider)
	}

	switch cfg.OpenCodePlan {
	case "go", "go-plus", "go-teams":
	default:
		return Config{}, fmt.Errorf("FLO_OPENCODE_PLAN must be one of go, go-plus, go-teams (got %q)", cfg.OpenCodePlan)
	}

	if cfg.SoulbeetMCPURL != "" {
		parsed, err := url.Parse(cfg.SoulbeetMCPURL)
		if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
			return Config{}, errors.New("FLO_SOULBEET_MCP_URL must be an absolute http(s) URL such as https://music.home/mcp")
		}
	}

	if cfg.HubServicesURL != "" {
		parsed, err := url.Parse(cfg.HubServicesURL)
		if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
			return Config{}, errors.New("FLO_HUB_SERVICES_URL must be an absolute http(s) URL such as https://caddy.home/hub/services.json")
		}
	}

	if parsed, err := url.Parse(cfg.NavidromeURL); err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return Config{}, errors.New("FLO_NAVIDROME_URL must be an absolute http(s) URL such as https://music.home/api/navidrome-proxy/rest")
	}
	if (cfg.NavidromeUser == "") != (cfg.NavidromePassword == "") {
		return Config{}, errors.New("FLO_NAVIDROME_USER and FLO_NAVIDROME_PASSWORD must be set together")
	}

	if rawElevation, ok := lookup("FLO_ADMIN_ELEVATION_TTL"); ok && strings.TrimSpace(rawElevation) != "" {
		d, err := time.ParseDuration(strings.TrimSpace(rawElevation))
		if err != nil {
			return Config{}, errors.New("FLO_ADMIN_ELEVATION_TTL must be a duration such as 15m")
		}
		if d < MinAdminElevationTTL {
			d = MinAdminElevationTTL
		}
		if d > MaxAdminElevationTTL {
			d = MaxAdminElevationTTL
		}
		cfg.AdminElevationTTL = d
	}

	if rawUpload, ok := lookup("FLO_MUSIC_UPLOAD_MB"); ok && strings.TrimSpace(rawUpload) != "" {
		mb, err := strconv.ParseInt(strings.TrimSpace(rawUpload), 10, 64)
		if err != nil || mb < 0 {
			return Config{}, errors.New("FLO_MUSIC_UPLOAD_MB must be a non-negative integer (0 disables uploads)")
		}
		cfg.MusicUploadMaxBytes = mb << 20
	}

	if rawGain, ok := lookup("FLO_DEFAULT_MUSIC_GAIN"); ok && strings.TrimSpace(rawGain) != "" {
		gain, err := strconv.ParseFloat(strings.TrimSpace(rawGain), 64)
		if err != nil || math.IsNaN(gain) || math.IsInf(gain, 0) || gain < 0 || gain > 1 {
			return Config{}, errors.New("FLO_DEFAULT_MUSIC_GAIN must be a number between 0 and 1")
		}
		cfg.MusicDefaultGain = gain
	}

	if rawAllow, ok := lookup("FLO_MUSIC_ALLOW_HTTP"); ok && strings.TrimSpace(rawAllow) != "" {
		b, err := strconv.ParseBool(strings.TrimSpace(rawAllow))
		if err != nil {
			return Config{}, errors.New("FLO_MUSIC_ALLOW_HTTP must be a valid boolean")
		}
		cfg.MusicAllowHTTP = b
	}

	if rawEnabled, ok := lookup("FLO_MUSIC_SOMAFM_ENABLED"); ok && strings.TrimSpace(rawEnabled) != "" {
		b, err := strconv.ParseBool(strings.TrimSpace(rawEnabled))
		if err != nil {
			return Config{}, errors.New("FLO_MUSIC_SOMAFM_ENABLED must be a valid boolean")
		}
		cfg.MusicSomaFMEnabled = b
	}

	if rawFormat, ok := lookup("FLO_MUSIC_SOMAFM_FORMAT"); ok && strings.TrimSpace(rawFormat) != "" {
		format := strings.ToLower(strings.TrimSpace(rawFormat))
		switch format {
		case "mp3", "aac", "aac-64", "aac-32":
			cfg.MusicSomaFMFormat = format
		default:
			return Config{}, errors.New("FLO_MUSIC_SOMAFM_FORMAT must be one of mp3, aac, aac-64, aac-32")
		}
	}

	if rawHost, ok := lookup("FLO_MUSIC_SOMAFM_HOST"); ok && strings.TrimSpace(rawHost) != "" {
		host, err := parseSomaFMHost(rawHost)
		if err != nil {
			return Config{}, fmt.Errorf("FLO_MUSIC_SOMAFM_HOST %w", err)
		}
		cfg.MusicSomaFMHost = host
	}
	if rawHost, ok := lookup("FLO_MUSIC_SOMAFM_FALLBACK_HOST"); ok && strings.TrimSpace(rawHost) != "" {
		host, err := parseSomaFMHost(rawHost)
		if err != nil {
			return Config{}, fmt.Errorf("FLO_MUSIC_SOMAFM_FALLBACK_HOST %w", err)
		}
		cfg.MusicSomaFMFallbackHost = host
	}

	if rawRefresh, ok := lookup("FLO_MUSIC_SOMAFM_REFRESH"); ok && strings.TrimSpace(rawRefresh) != "" {
		d, err := time.ParseDuration(strings.TrimSpace(rawRefresh))
		if err != nil || d < 0 {
			return Config{}, errors.New("FLO_MUSIC_SOMAFM_REFRESH must be a non-negative duration (0 disables the repeating refresh)")
		}
		cfg.MusicSomaFMRefresh = d
	}

	if rawEnabled, ok := lookup("FLO_RADIO_PT_ENABLED"); ok && strings.TrimSpace(rawEnabled) != "" {
		b, err := strconv.ParseBool(strings.TrimSpace(rawEnabled))
		if err != nil {
			return Config{}, errors.New("FLO_RADIO_PT_ENABLED must be a valid boolean")
		}
		cfg.MusicRadioPTEnabled = b
	}

	if rawURL, ok := lookup("FLO_RADIO_BROWSER_URL"); ok && strings.TrimSpace(rawURL) != "" {
		catalogueURL, err := parseRadioBrowserURL(rawURL)
		if err != nil {
			return Config{}, fmt.Errorf("FLO_RADIO_BROWSER_URL %w", err)
		}
		cfg.MusicRadioBrowserURL = catalogueURL
	}

	if rawRefresh, ok := lookup("FLO_RADIO_PT_REFRESH"); ok && strings.TrimSpace(rawRefresh) != "" {
		d, err := time.ParseDuration(strings.TrimSpace(rawRefresh))
		if err != nil || d < 0 {
			return Config{}, errors.New("FLO_RADIO_PT_REFRESH must be a non-negative duration (0 disables the repeating refresh)")
		}
		cfg.MusicRadioPTRefresh = d
	}

	rawRadioStations := DefaultRadioPTStations
	if v, ok := lookup("FLO_RADIO_PT_STATIONS"); ok && strings.TrimSpace(v) != "" {
		rawRadioStations = v
	}
	stations := splitRadioStations(rawRadioStations)
	if len(stations) == 0 {
		return Config{}, errors.New("FLO_RADIO_PT_STATIONS must name at least one station")
	}
	cfg.MusicRadioPTStations = stations

	rawSources := DefaultMusicSourcesJSON
	if v, ok := lookup("FLO_MUSIC_SOURCES"); ok && strings.TrimSpace(v) != "" {
		rawSources = strings.TrimSpace(v)
	}
	sources, err := parseMusicSources(rawSources, cfg.MusicAllowHTTP)
	if err != nil {
		return Config{}, err
	}
	cfg.MusicSources = sources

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

	if rawLiveTools, ok := lookup("FLO_LIVE_TOOLS"); ok && strings.TrimSpace(rawLiveTools) != "" {
		b, err := strconv.ParseBool(strings.TrimSpace(rawLiveTools))
		if err != nil {
			return Config{}, errors.New("FLO_LIVE_TOOLS must be a valid boolean")
		}
		cfg.LiveTools = b
	}

	if rawGrounding, ok := lookup("FLO_LIVE_GROUNDING"); ok && strings.TrimSpace(rawGrounding) != "" {
		b, err := strconv.ParseBool(strings.TrimSpace(rawGrounding))
		if err != nil {
			return Config{}, errors.New("FLO_LIVE_GROUNDING must be a valid boolean")
		}
		cfg.LiveGrounding = b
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
// NavidromeEnabled reports whether the remote library has usable credentials.
// The URL alone is not enough: streaming without an account would fail.
func (c Config) NavidromeEnabled() bool {
	return c.NavidromeUser != "" && c.NavidromePassword != ""
}

func (c Config) String() string {
	geminiStatus := "unset"
	if c.GeminiAPIKey != "" {
		geminiStatus = "[REDACTED]"
	}
	dataKeyStatus := "unset"
	if len(c.DataKey) > 0 {
		dataKeyStatus = "[REDACTED]"
	}
	openCodeKeyStatus := "unset"
	if c.OpenCodeAPIKey != "" {
		openCodeKeyStatus = "set"
	}
	bootstrapStatus := func(pin string) string {
		if pin != "" {
			return "[REDACTED]"
		}
		return "unset"
	}
	musicSourceIDs := make([]string, 0, len(c.MusicSources))
	for _, source := range c.MusicSources {
		musicSourceIDs = append(musicSourceIDs, source.ID)
	}
	return fmt.Sprintf(
		"Config{Addr:%q DBPath:%q WebDir:%q AuthTTL:%s ChatModel:%q GuestModel:%q SearchModel:%q ImageModel:%q GuestLiveModel:%q TTSModel:%q LiveModel:%q LiveGrounding:%t LiveTools:%t TTSVoice:%q TTSLanguage:%q TTSEnabled:%t MusicDir:%q MusicDefaultGain:%g NavidromeURL:%q NavidromeUser:%q NavidromeConfigured:%t MusicSources:%v MusicAllowHTTP:%t HubServicesURL:%q MusicSomaFMEnabled:%t MusicSomaFMFormat:%q MusicSomaFMHost:%q MusicSomaFMFallbackHost:%q MusicSomaFMRefresh:%s SecureCookies:%t AllowedOrigins:%q TrustedProxies:%q AIProvider:%q OpenCodeBaseURL:%q OpenCodePlan:%q OpenCodeFallbackModel:%q AdminElevationTTL:%s SoulbeetMCPURL:%q OpenCodeAPIKey:%s GeminiAPIKey:%s DataKey:%s BootstrapOwnerPIN:%s BootstrapWifePIN:%s}",
		c.Addr, c.DBPath, c.WebDir, c.AuthTTL, c.ChatModel, c.GuestModel, c.SearchModel, c.ImageModel, c.GuestLiveModel, c.TTSModel, c.LiveModel, c.LiveGrounding, c.LiveTools, c.TTSVoice, c.TTSLanguage, c.TTSEnabled, c.MusicDir, c.MusicDefaultGain, c.NavidromeURL, c.NavidromeUser, c.NavidromeEnabled(), musicSourceIDs, c.MusicAllowHTTP, c.HubServicesURL, c.MusicSomaFMEnabled, c.MusicSomaFMFormat, c.MusicSomaFMHost, c.MusicSomaFMFallbackHost, c.MusicSomaFMRefresh, c.SecureCookies, c.AllowedOrigins, c.TrustedProxies, c.AIProvider, c.OpenCodeBaseURL, c.OpenCodePlan, c.OpenCodeFallbackModel, c.AdminElevationTTL, c.SoulbeetMCPURL, openCodeKeyStatus, geminiStatus, dataKeyStatus, bootstrapStatus(c.BootstrapOwnerPIN), bootstrapStatus(c.BootstrapWifePIN),
	)
}

// somaFMHostPattern accepts a bare hostname: no scheme, port, or path, since
// the URL is built as https://<host>/<id>-<quality>.
var somaFMHostPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$`)

func parseSomaFMHost(raw string) (string, error) {
	host := strings.ToLower(strings.TrimSpace(raw))
	if !somaFMHostPattern.MatchString(host) || strings.Contains(host, "..") {
		return "", errors.New("must be a bare hostname such as ice5.somafm.com")
	}
	return host, nil
}

// parseRadioBrowserURL accepts an absolute http(s) catalogue endpoint.
func parseRadioBrowserURL(raw string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", errors.New("must be an absolute http(s) URL")
	}
	return parsed.String(), nil
}

// splitRadioStations parses the comma-separated allowlist, trimming each name
// and dropping blanks and case-insensitive duplicates while keeping order.
func splitRadioStations(raw string) []string {
	parts := strings.Split(raw, ",")
	stations := make([]string, 0, len(parts))
	seen := make(map[string]struct{}, len(parts))
	for _, part := range parts {
		name := strings.TrimSpace(part)
		if name == "" {
			continue
		}
		key := strings.ToLower(name)
		if _, duplicate := seen[key]; duplicate {
			continue
		}
		seen[key] = struct{}{}
		stations = append(stations, name)
	}
	return stations
}

// parseMusicSources validates FLO_MUSIC_SOURCES. Malformed JSON, duplicate or
// malformed ids, out-of-range labels, and insecure URLs are startup errors so
// a typo can never silently drop a station.
func parseMusicSources(raw string, allowHTTP bool) ([]MusicSource, error) {
	var sources []MusicSource
	if err := json.Unmarshal([]byte(raw), &sources); err != nil {
		return nil, fmt.Errorf("FLO_MUSIC_SOURCES must be a JSON array of {\"id\",\"label\",\"url\"}: %v", err)
	}
	seen := make(map[string]struct{}, len(sources))
	for i := range sources {
		source := &sources[i]
		source.ID = strings.TrimSpace(source.ID)
		if !musicSourceIDPattern.MatchString(source.ID) {
			return nil, fmt.Errorf("FLO_MUSIC_SOURCES[%d].id must match ^[a-z0-9-]{1,32}$", i)
		}
		if _, duplicate := seen[source.ID]; duplicate {
			return nil, fmt.Errorf("FLO_MUSIC_SOURCES has duplicate id %q", source.ID)
		}
		seen[source.ID] = struct{}{}

		source.Label = strings.TrimSpace(source.Label)
		if labelRunes := utf8.RuneCountInString(source.Label); labelRunes < 1 || labelRunes > 60 {
			return nil, fmt.Errorf("FLO_MUSIC_SOURCES[%d].label must be 1 to 60 characters", i)
		}

		parsed, err := url.Parse(strings.TrimSpace(source.URL))
		if err != nil || parsed.Scheme == "" || parsed.Host == "" {
			return nil, fmt.Errorf("FLO_MUSIC_SOURCES[%d].url must be an absolute URL", i)
		}
		if !allowHTTP && parsed.Scheme != "https" {
			return nil, fmt.Errorf("FLO_MUSIC_SOURCES[%d].url must use https (set FLO_MUSIC_ALLOW_HTTP=true to allow http)", i)
		}
		if allowHTTP && parsed.Scheme != "https" && parsed.Scheme != "http" {
			return nil, fmt.Errorf("FLO_MUSIC_SOURCES[%d].url must use http or https", i)
		}
		source.URL = parsed.String()
	}
	return sources, nil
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
