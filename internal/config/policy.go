package config

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Setting classes describe who owns a configuration value.
type SettingClass string

const (
	// ClassRuntime is runtime-editable: a database row may override the
	// environment and the consumer re-reads it after startup.
	ClassRuntime SettingClass = "runtime"
	// ClassRestart is restart-required: the process owns the value and a
	// database row is ignored until the operator edits the environment.
	ClassRestart SettingClass = "restart"
	// ClassAdmin is admin-forbidden: changing it would move a security
	// boundary, so it can only come from the environment.
	ClassAdmin SettingClass = "admin-forbidden"
)

// ValueKind is the stored representation of a setting.
type ValueKind string

const (
	KindInt    ValueKind = "int"
	KindBool   ValueKind = "bool"
	KindString ValueKind = "string"
	KindEnum   ValueKind = "enum"
)

// Source reports where a resolved value came from.
type Source string

const (
	SourceDB      Source = "db"
	SourceEnv     Source = "env"
	SourceDefault Source = "default"
)

// Typed resolver errors. Handlers map these to the API codes pinned in the
// admin console spec; callers never receive a zero value on error.
var (
	ErrUnknownSetting    = errors.New("config: unknown setting")
	ErrNotEditable       = errors.New("config: setting is not editable")
	ErrPolicyInvalid     = errors.New("config: policy_invalid")
	ErrOutOfRange        = errors.New("config: setting out of range")
	ErrInvalidType       = errors.New("config: setting has invalid type")
	ErrPolicyUnavailable = errors.New("config: policy unavailable")
)

// Validation is the machine-readable range shown next to a config row.
type Validation struct {
	Min     *int64 `json:"min,omitempty"`
	Max     *int64 `json:"max,omitempty"`
	Unit    string `json:"unit,omitempty"`
	Pattern string `json:"pattern,omitempty"`
}

// Value is one resolved configuration row. It is the JSON shape the admin
// console reads; secret values are never placed in Value or Raw.
type Value struct {
	Key         string       `json:"key"`
	SettingKey  string       `json:"settingKey,omitempty"`
	Value       string       `json:"value"`
	Raw         string       `json:"raw"`
	Source      Source       `json:"source"`
	Class       SettingClass `json:"class"`
	Editable    bool         `json:"editable"`
	ShadowedEnv string       `json:"shadowedEnv,omitempty"`
	Validation  *Validation  `json:"validation,omitempty"`
	UpdatedBy   string       `json:"updatedBy,omitempty"`
	UpdatedAt   string       `json:"updatedAt,omitempty"`
	Secret      bool         `json:"secret"`
	Bytes       int          `json:"bytes,omitempty"`
	Ignored     bool         `json:"ignored,omitempty"`
	Invalid     bool         `json:"invalid,omitempty"`
}

// Row is one database row as supplied by the store. Keeping a small local type
// avoids a store import in this package and keeps the resolver unit-testable.
type Row struct {
	Key       string
	Value     string
	DType     string
	UpdatedBy string
	UpdatedAt string
}

// RowLoader reads every app_settings row. It is called lazily at most once per
// cache window, never on the auth hot path.
type RowLoader func(context.Context) ([]Row, error)

// definition is the compiled description of one configuration key.
type definition struct {
	key        string
	env        string
	settingKey string
	class      SettingClass
	kind       ValueKind
	def        string
	min        int64
	max        int64
	hasRange   bool
	unit       string
	pattern    string
	enum       []string
	secret     bool
	duration   bool
	unused     bool
	consumed   bool
}

type snapshot struct {
	rows     map[string]Row
	loadedAt time.Time
}

const policyCacheTTL = 30 * time.Second

// Policy resolves configuration keys with the household precedence:
// database row, then environment, then compiled default.
//
// The database is the operator's most recent deliberate write, so it wins over
// an older .env edit. Restart-required and admin-forbidden keys ignore the
// database entirely and report ignored:true so the panel can explain why. Every
// parse or range failure resolves to the compiled default; returning a zero
// value here would disable auth or the PIN limiter.
type Policy struct {
	defs   map[string]*definition
	order  []string
	load   RowLoader
	lookup func(string) (string, bool)
	now    func() time.Time

	snap atomic.Pointer[snapshot]
	mu   sync.Mutex
}

// NewPolicy builds a resolver. A nil loader means no database rows; a nil
// lookup means the process environment; a nil clock means time.Now.
func NewPolicy(load RowLoader, lookup func(string) (string, bool), now func() time.Time) *Policy {
	if lookup == nil {
		lookup = os.LookupEnv
	}
	if now == nil {
		now = time.Now
	}
	p := &Policy{
		defs:   make(map[string]*definition),
		load:   load,
		lookup: lookup,
		now:    now,
	}
	for _, def := range policyDefinitions() {
		p.defs[def.key] = def
		if def.settingKey != "" {
			p.defs[def.settingKey] = def
		}
		p.order = append(p.order, def.key)
	}
	return p
}

// Resolve returns the effective value, its source, and a typed error. On any
// parse or range failure it returns the compiled default with ErrPolicyInvalid;
// the returned Value is always usable.
func (p *Policy) Resolve(key string) (Value, Source, error) {
	def, ok := p.defs[strings.TrimSpace(key)]
	if !ok {
		return Value{}, "", ErrUnknownSetting
	}
	snap := p.snapshot()

	if def.secret {
		return p.resolveSecret(def), SourceEnv, nil
	}

	rowKey := def.settingKey
	if rowKey == "" {
		rowKey = def.key
	}
	row, hasRow := snap.rows[rowKey]

	if def.class == ClassRuntime {
		if hasRow {
			// An unknown or mismatched dtype is a policy failure, not a
			// reason to reinterpret the bytes.
			if row.DType != "" && row.DType != string(def.kind) {
				return p.invalidValue(def, SourceDB, row), SourceDB, ErrPolicyInvalid
			}
			value, err := p.fromRow(def, row)
			if err != nil {
				return p.invalidValue(def, SourceDB, row), SourceDB, ErrPolicyInvalid
			}
			if !p.crossValid(def, value.Raw) {
				return p.invalidValue(def, SourceDB, row), SourceDB, ErrPolicyInvalid
			}
			if env, ok := p.lookup(def.env); ok {
				if parsed, perr := def.parseRaw(env, false); perr == nil && parsed != value.Raw {
					value.ShadowedEnv = def.display(parsed)
				}
			}
			return value, SourceDB, nil
		}
		if env, ok := p.lookup(def.env); ok {
			raw, err := def.parseRaw(env, false)
			if err != nil || !p.crossValid(def, raw) {
				return p.invalidValue(def, SourceEnv, Row{}), SourceEnv, ErrPolicyInvalid
			}
			return p.value(def, raw, SourceEnv, Row{}), SourceEnv, nil
		}
		return p.value(def, def.def, SourceDefault, Row{}), SourceDefault, nil
	}

	// Restart-required and admin-forbidden keys are environment-owned. A
	// database row is reported as ignored rather than silently applied.
	value := p.value(def, def.def, SourceDefault, Row{})
	if hasRow {
		value.Ignored = true
	}
	if env, ok := p.lookup(def.env); ok {
		raw, err := def.parseRaw(env, false)
		if err != nil {
			value.Invalid = true
			return value, SourceEnv, ErrPolicyInvalid
		}
		value = p.value(def, raw, SourceEnv, Row{})
		value.Ignored = hasRow
	}
	return value, value.Source, nil
}

// Rows resolves every known key in registry order. Invalid rows stay in the
// list with invalid:true so the panel can show policy_invalid instead of
// hiding the problem.
func (p *Policy) Rows() []Value {
	values := make([]Value, 0, len(p.order))
	for _, key := range p.order {
		value, _, _ := p.Resolve(key)
		values = append(values, value)
	}
	return values
}

// Refresh reloads the database snapshot. It is called after every settings
// write and lazily every policyCacheTTL otherwise.
func (p *Policy) Refresh(ctx context.Context) error {
	if p.load == nil {
		p.snap.Store(&snapshot{rows: map[string]Row{}, loadedAt: p.now()})
		return nil
	}
	rows, err := p.load(ctx)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrPolicyUnavailable, err)
	}
	indexed := make(map[string]Row, len(rows))
	for _, row := range rows {
		indexed[row.Key] = row
	}
	p.snap.Store(&snapshot{rows: indexed, loadedAt: p.now()})
	return nil
}

// ValidateWrite checks one PATCH entry and returns the canonical stored value
// and dtype. It never accepts a secret, a restart-required key, or a value out
// of the compiled clamp.
func (p *Policy) ValidateWrite(key string, raw json.RawMessage) (stored, dtype string, err error) {
	def, ok := p.defs[strings.TrimSpace(key)]
	if !ok {
		return "", "", ErrUnknownSetting
	}
	if def.class != ClassRuntime || def.settingKey == "" {
		return "", "", ErrNotEditable
	}
	text, kindErr := jsonScalar(raw, def.kind)
	if kindErr != nil {
		return "", "", ErrInvalidType
	}
	canonical, parseErr := def.parseRaw(text, true)
	if parseErr != nil {
		return "", "", parseErr
	}
	if !p.crossValid(def, canonical) {
		return "", "", ErrOutOfRange
	}
	return canonical, string(def.kind), nil
}

// ValidateBatch checks the cross-key rule against the state a PATCH would
// leave behind, not just against each value in isolation. The handler calls it
// after validating every entry and before opening the write transaction, so a
// batch can never land in a configuration the resolver would reject.
func (p *Policy) ValidateBatch(overrides map[string]string) error {
	effective := func(key string) (string, error) {
		value, _, err := p.Resolve(key)
		if err != nil {
			return "", err
		}
		if override, ok := overrides[value.SettingKey]; ok {
			return override, nil
		}
		return value.Raw, nil
	}
	userRaw, err := effective("auth.pin_max_failures")
	if err != nil {
		return ErrOutOfRange
	}
	ipRaw, err := effective("auth.pin_ip_max_failures")
	if err != nil {
		return ErrOutOfRange
	}
	userMax, userErr := strconv.ParseInt(userRaw, 10, 64)
	ipMax, ipErr := strconv.ParseInt(ipRaw, 10, 64)
	if userErr != nil || ipErr != nil || ipMax < userMax {
		return ErrOutOfRange
	}
	return nil
}

// SettingKey returns the app_settings key for a resolved configuration key.
func (p *Policy) SettingKey(key string) (string, error) {
	def, ok := p.defs[strings.TrimSpace(key)]
	if !ok || def.settingKey == "" {
		return "", ErrUnknownSetting
	}
	return def.settingKey, nil
}

// Duration resolves an integer-seconds policy key. Invalid values already fall
// back to the compiled default inside Resolve, so the error only reports
// policy_invalid for the admin surface.
func (p *Policy) Duration(key string) (time.Duration, error) {
	value, _, err := p.Resolve(key)
	seconds, convErr := strconv.ParseInt(value.Raw, 10, 64)
	if convErr != nil || seconds <= 0 {
		return 0, ErrPolicyInvalid
	}
	return time.Duration(seconds) * time.Second, err
}

// crossValid enforces the one clamp that spans two keys: the per-IP PIN budget
// may not be stricter than the per-user budget, or a single user could trip the
// IP bucket before their own budget is exhausted.
func (p *Policy) crossValid(def *definition, raw string) bool {
	if def.key != "auth.pin_ip_max_failures" {
		return true
	}
	ipMax, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return false
	}
	userValue, _, resolveErr := p.Resolve("auth.pin_max_failures")
	if resolveErr != nil {
		return false
	}
	userMax, err := strconv.ParseInt(userValue.Raw, 10, 64)
	if err != nil {
		return false
	}
	return ipMax >= userMax
}

func (p *Policy) snapshot() *snapshot {
	if current := p.snap.Load(); current != nil {
		if p.now().Sub(current.loadedAt) < policyCacheTTL {
			return current
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if current := p.snap.Load(); current != nil && p.now().Sub(current.loadedAt) < policyCacheTTL {
		return current
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := p.Refresh(ctx); err != nil {
		if current := p.snap.Load(); current != nil {
			return current
		}
		return &snapshot{rows: map[string]Row{}, loadedAt: p.now()}
	}
	return p.snap.Load()
}

func (p *Policy) fromRow(def *definition, row Row) (Value, error) {
	raw, err := def.parseRaw(row.Value, true)
	if err != nil {
		return Value{}, err
	}
	return p.value(def, raw, SourceDB, row), nil
}

func (p *Policy) value(def *definition, raw string, source Source, row Row) Value {
	value := Value{
		Key:        def.key,
		SettingKey: def.settingKey,
		Raw:        raw,
		Value:      def.display(raw),
		Source:     source,
		Class:      def.class,
		Editable:   def.class == ClassRuntime && def.settingKey != "",
		Validation: def.validation(),
		UpdatedBy:  row.UpdatedBy,
		UpdatedAt:  row.UpdatedAt,
		Secret:     def.secret,
	}
	if def.unused {
		value.Value = "unused"
	}
	if def.consumed {
		value.Value = "consumed"
	}
	return value
}

func (p *Policy) invalidValue(def *definition, source Source, row Row) Value {
	value := p.value(def, def.def, source, row)
	value.Invalid = true
	return value
}

func (p *Policy) resolveSecret(def *definition) Value {
	raw, ok := p.lookup(def.env)
	value := Value{
		Key:       def.key,
		Value:     "unset",
		Raw:       "",
		Source:    SourceDefault,
		Class:     def.class,
		Editable:  false,
		Secret:    true,
		UpdatedBy: "",
		UpdatedAt: "",
	}
	if ok && raw != "" {
		value.Value = "set"
		value.Source = SourceEnv
		if def.key == "FLO_DATA_KEY" {
			if decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(raw)); err == nil {
				value.Bytes = len(decoded)
			}
		}
	}
	return value
}

func (d *definition) validation() *Validation {
	if !d.hasRange && d.pattern == "" {
		return nil
	}
	v := &Validation{Unit: d.unit, Pattern: d.pattern}
	if d.hasRange {
		min, max := d.min, d.max
		v.Min = &min
		v.Max = &max
	}
	return v
}

func (d *definition) display(raw string) string {
	if d.duration {
		seconds, err := strconv.ParseInt(raw, 10, 64)
		if err == nil {
			duration := time.Duration(seconds) * time.Second
			switch {
			case duration%time.Hour == 0:
				return fmt.Sprintf("%dh", int64(duration/time.Hour))
			case duration%time.Minute == 0:
				return fmt.Sprintf("%dm", int64(duration/time.Minute))
			default:
				return duration.String()
			}
		}
	}
	if d.secret {
		return "set"
	}
	return raw
}

// parseRaw validates and canonicalises one stored or environment value.
// fromDB distinguishes the auth TTL row (integer seconds) from its environment
// form (a Go duration such as "1h").
func (d *definition) parseRaw(raw string, fromDB bool) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", ErrInvalidType
	}
	switch d.kind {
	case KindInt:
		if d.duration && !fromDB {
			duration, err := time.ParseDuration(raw)
			if err != nil {
				return "", err
			}
			raw = strconv.FormatInt(int64(duration/time.Second), 10)
		}
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return "", err
		}
		if d.hasRange && (n < d.min || n > d.max) {
			return "", ErrOutOfRange
		}
		return strconv.FormatInt(n, 10), nil
	case KindBool:
		parsed, err := strconv.ParseBool(raw)
		if err != nil {
			return "", err
		}
		return strconv.FormatBool(parsed), nil
	case KindEnum:
		for _, allowed := range d.enum {
			if raw == allowed {
				return raw, nil
			}
		}
		return "", ErrOutOfRange
	default:
		if d.pattern != "" {
			compiled, err := regexp.Compile(d.pattern)
			if err != nil {
				return "", err
			}
			if !compiled.MatchString(raw) {
				return "", ErrInvalidType
			}
		}
		return raw, nil
	}
}

// jsonScalar accepts only the JSON type that matches the setting's dtype. A
// string is not silently coerced to an integer.
func jsonScalar(raw json.RawMessage, kind ValueKind) (string, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return "", ErrInvalidType
	}
	switch kind {
	case KindInt:
		number, err := strconv.ParseInt(trimmed, 10, 64)
		if err != nil {
			return "", ErrInvalidType
		}
		return strconv.FormatInt(number, 10), nil
	case KindBool:
		if trimmed != "true" && trimmed != "false" {
			return "", ErrInvalidType
		}
		return trimmed, nil
	default:
		var text string
		if err := json.Unmarshal(raw, &text); err != nil {
			return "", ErrInvalidType
		}
		return text, nil
	}
}

func policyDefinitions() []*definition {
	return []*definition{
		{key: "FLO_ADDR", env: "FLO_ADDR", class: ClassRestart, kind: KindString, def: DefaultAddr},
		{key: "FLO_DB_PATH", env: "FLO_DB_PATH", class: ClassRestart, kind: KindString, def: DefaultDBPath},
		{key: "FLO_WEB_DIR", env: "FLO_WEB_DIR", class: ClassRestart, kind: KindString, def: DefaultWebDir},
		{key: "FLO_ENV_FILE", env: "FLO_ENV_FILE", class: ClassRestart, kind: KindString, def: ""},
		{key: "FLO_BIND_IP", env: "FLO_BIND_IP", class: ClassRestart, kind: KindString, def: ""},
		{key: "FLO_RETENTION_INTERVAL", env: "FLO_RETENTION_INTERVAL", class: ClassRestart, kind: KindString, def: "24h"},
		{key: "FLO_SEARCH_MODEL", env: "FLO_SEARCH_MODEL", class: ClassRestart, kind: KindString, def: DefaultSearchModel, pattern: modelPattern},
		{key: "FLO_IMAGE_MODEL", env: "FLO_IMAGE_MODEL", class: ClassRestart, kind: KindString, def: DefaultImageModel, pattern: modelPattern},
		{key: "FLO_SOULBEET_MCP_URL", env: "FLO_SOULBEET_MCP_URL", class: ClassRestart, kind: KindString, def: ""},

		{key: "FLO_DATA_KEY", env: "FLO_DATA_KEY", class: ClassAdmin, kind: KindString, def: "", secret: true},
		{key: "GEMINI_API_KEY", env: "GEMINI_API_KEY", class: ClassAdmin, kind: KindString, def: "", secret: true},
		{key: "FLO_SECURE_COOKIES", env: "FLO_SECURE_COOKIES", class: ClassAdmin, kind: KindBool, def: "false"},
		{key: "FLO_ALLOWED_ORIGINS", env: "FLO_ALLOWED_ORIGINS", class: ClassAdmin, kind: KindString, def: ""},
		{key: "FLO_TRUSTED_PROXIES", env: "FLO_TRUSTED_PROXIES", class: ClassAdmin, kind: KindString, def: ""},
		{key: "FLO_BOOTSTRAP_OWNER_PIN", env: "FLO_BOOTSTRAP_OWNER_PIN", class: ClassAdmin, kind: KindString, def: "", secret: true},
		{key: "FLO_BOOTSTRAP_WIFE_PIN", env: "FLO_BOOTSTRAP_WIFE_PIN", class: ClassAdmin, kind: KindString, def: "", secret: true},
		{key: "FLO_BOOTSTRAP_OWNER_NAME", env: "FLO_BOOTSTRAP_OWNER_NAME", class: ClassAdmin, kind: KindString, def: "", consumed: true},
		{key: "FLO_BOOTSTRAP_WIFE_NAME", env: "FLO_BOOTSTRAP_WIFE_NAME", class: ClassAdmin, kind: KindString, def: "", consumed: true},
		{key: "APP_URL", env: "APP_URL", class: ClassAdmin, kind: KindString, def: "", unused: true},
		{key: "NODE_ENV", env: "NODE_ENV", class: ClassAdmin, kind: KindString, def: "", unused: true},
		{key: "DISABLE_HMR", env: "DISABLE_HMR", class: ClassAdmin, kind: KindString, def: "", unused: true},
		{key: "GOOGLE_SEARCH_API_KEY", env: "GOOGLE_SEARCH_API_KEY", class: ClassAdmin, kind: KindString, def: "", unused: true},
		{key: "GOOGLE_SEARCH_ENGINE_ID", env: "GOOGLE_SEARCH_ENGINE_ID", class: ClassAdmin, kind: KindString, def: "", unused: true},
		{key: "GOOGLE_MAPS_API_KEY", env: "GOOGLE_MAPS_API_KEY", class: ClassAdmin, kind: KindString, def: "", unused: true},
		{key: "TICKTICK_CLIENT_ID", env: "TICKTICK_CLIENT_ID", class: ClassAdmin, kind: KindString, def: "", unused: true},
		{key: "TICKTICK_CLIENT_SECRET", env: "TICKTICK_CLIENT_SECRET", class: ClassAdmin, kind: KindString, def: "", unused: true},
		{key: "INFOMANIAK_API_TOKEN", env: "INFOMANIAK_API_TOKEN", class: ClassAdmin, kind: KindString, def: "", unused: true},

		{key: "FLO_CHAT_MODEL", env: "FLO_CHAT_MODEL", settingKey: "chat.model", class: ClassRuntime, kind: KindString, def: DefaultChatModel, pattern: modelPattern},
		{key: "FLO_GUEST_MODEL", env: "FLO_GUEST_MODEL", settingKey: "chat.guest_model", class: ClassRuntime, kind: KindString, def: DefaultGuestModel, pattern: modelPattern},
		{key: "FLO_LIVE_MODEL", env: "FLO_LIVE_MODEL", settingKey: "live.model", class: ClassRuntime, kind: KindString, def: DefaultLiveModel, pattern: modelPattern},
		{key: "FLO_GUEST_LIVE_MODEL", env: "FLO_GUEST_LIVE_MODEL", settingKey: "live.guest_model", class: ClassRuntime, kind: KindString, def: DefaultGuestLiveModel, pattern: modelPattern},
		{key: "FLO_TTS_MODEL", env: "FLO_TTS_MODEL", settingKey: "tts.model", class: ClassRuntime, kind: KindString, def: DefaultTTSModel, pattern: modelPattern},
		{key: "FLO_TTS_VOICE", env: "FLO_TTS_VOICE", settingKey: "tts.voice", class: ClassRuntime, kind: KindString, def: DefaultTTSVoice, pattern: `^[A-Za-z]{2,32}$`},
		{key: "FLO_TTS_ENABLED", env: "FLO_TTS_ENABLED", settingKey: "tts.enabled", class: ClassRuntime, kind: KindBool, def: strconv.FormatBool(DefaultTTSEnabled)},
		{key: "FLO_AUTH_TTL", env: "FLO_AUTH_TTL", settingKey: "auth.session_ttl_seconds", class: ClassRuntime, kind: KindInt, def: "3600", min: 300, max: 43200, hasRange: true, unit: "s", duration: true},

		{key: "auth.pin_max_failures", settingKey: "auth.pin_max_failures", class: ClassRuntime, kind: KindInt, def: "5", min: 3, max: 20, hasRange: true},
		{key: "auth.pin_window_seconds", settingKey: "auth.pin_window_seconds", class: ClassRuntime, kind: KindInt, def: "600", min: 60, max: 3600, hasRange: true, unit: "s"},
		{key: "auth.pin_ip_max_failures", settingKey: "auth.pin_ip_max_failures", class: ClassRuntime, kind: KindInt, def: "20", min: 3, max: 60, hasRange: true},
		{key: "auth.pin_unknown_max_failures", settingKey: "auth.pin_unknown_max_failures", class: ClassRuntime, kind: KindInt, def: "60", min: 3, max: 180, hasRange: true},
		{key: "auth.admin_elevation_seconds", settingKey: "auth.admin_elevation_seconds", class: ClassRuntime, kind: KindInt, def: "600", min: 60, max: 3600, hasRange: true, unit: "s"},
		{key: "auth.admin_pin_min_length", settingKey: "auth.admin_pin_min_length", class: ClassRuntime, kind: KindInt, def: "6", min: 6, max: 12, hasRange: true},
		{key: "guest.allowed", settingKey: "guest.allowed", class: ClassRuntime, kind: KindBool, def: "true"},
	}
}

const modelPattern = `^[a-z0-9.\-]{3,64}$`

// The registry above keeps FLO_AUTH_TTL and auth.session_ttl_seconds pointing at
// the same definition so either spelling resolves to the same row and clamp.
