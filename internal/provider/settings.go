// Package provider owns the OpenCode Go settings, catalog cache, model
// resolution and allowance accounting. It is the only package that reads the
// deployment-wide app_settings keys for the text-chat provider.
package provider

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/config"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/gemini"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/opencode"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
)

// app_settings keys. An absent row means "use the environment default", so
// resetting a setting is a DELETE.
const (
	KeyProvider      = "ai.provider"
	KeyModelChat     = "opencode.model.chat"
	KeyModelGuest    = "opencode.model.guest"
	KeyPlan          = "opencode.plan"
	KeyFallback      = "opencode.fallback"
	KeyAPIKey        = "opencode.api_key"
	KeyCatalog       = "opencode.catalog"
	KeyCatalogAt     = "opencode.catalog_at"
	KeyFallbackState = "opencode.fallback_state"
)

const (
	// catalogTTL is how long the fetched catalog is served before a refresh.
	catalogTTL = time.Hour
	// maxAPIKeyLength bounds a stored key so a paste error cannot fill SQLite.
	maxAPIKeyLength = 4096
)

// Plans is the accepted plan tier list, in panel order.
var Plans = []string{"go", "go-plus", "go-teams"}

// Providers is the accepted text-chat backend list.
var Providers = []string{"gemini", "opencode"}

var (
	// ErrUnknownModel reports a model id that is not in the catalog.
	ErrUnknownModel = errors.New("provider: unknown model")
	// ErrInvalidSetting reports an out-of-range provider, plan, or value.
	ErrInvalidSetting = errors.New("provider: invalid setting")
)

// ProviderClient is the part of opencode.Client the settings layer uses. Tests
// substitute it through Settings.NewClient.
type ProviderClient interface {
	Models(ctx context.Context) ([]opencode.Model, error)
	UsageExport(ctx context.Context, days int) ([]opencode.UsageRow, error)
}

// Settings is the provider settings service. It is safe for concurrent use as
// long as its Store and client factory are.
type Settings struct {
	st      *store.Store
	dataKey []byte
	cfg     config.Config
	// Now is the clock seam for catalog freshness, usage windows, and
	// elevation timestamps. Nil means time.Now.
	Now func() time.Time
	// NewClient builds a provider client for a resolved key. It is replaced
	// in tests, never in production.
	NewClient func(apiKey string) ProviderClient
	// ListGeminiModels fetches the Gemini catalog for the picker. Nil serves
	// whatever was cached (tests that never set it).
	ListGeminiModels func(ctx context.Context) ([]gemini.ModelInfo, error)

	geminiMu     sync.Mutex
	geminiModels []GeminiModel
	geminiAt     time.Time
}

// NewSettings builds the settings service. dataKey is the AES-256 key used for
// the stored API key; an empty slice falls back to cfg.DataKey.
func NewSettings(st *store.Store, dataKey []byte, cfg config.Config) *Settings {
	if len(dataKey) == 0 {
		dataKey = cfg.DataKey
	}
	console := consoleURL(cfg.OpenCodeBaseURL)
	return &Settings{
		st:      st,
		dataKey: dataKey,
		cfg:     cfg,
		Now:     time.Now,
		NewClient: func(apiKey string) ProviderClient {
			return opencode.New(opencode.Config{
				BaseURL:    cfg.OpenCodeBaseURL,
				ConsoleURL: console,
				APIKey:     apiKey,
			})
		},
		ListGeminiModels: gemini.NewClient(cfg.GeminiAPIKey).ListModels,
	}
}

// consoleURL derives the console origin from the inference base URL, because
// the usage export lives at https://opencode.ai/console/... regardless of the
// /inference/go path.
func consoleURL(base string) string {
	parsed, err := url.Parse(strings.TrimSpace(base))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "https://opencode.ai"
	}
	return parsed.Scheme + "://" + parsed.Host
}

func (s *Settings) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Key resolves the effective OpenCode API key: the encrypted app_settings copy
// first, then the boot-time environment value, else empty.
func (s *Settings) Key(ctx context.Context) (string, error) {
	raw, ok, err := s.st.GetAppSetting(ctx, KeyAPIKey)
	if err != nil {
		return "", err
	}
	if ok && strings.TrimSpace(raw) != "" {
		blob, err := base64.StdEncoding.DecodeString(raw)
		if err != nil {
			return "", fmt.Errorf("provider: stored key is not base64: %w", err)
		}
		plain, err := auth.Decrypt(s.dataKey, blob)
		if err != nil {
			return "", fmt.Errorf("provider: decrypt stored key: %w", err)
		}
		return string(plain), nil
	}
	return strings.TrimSpace(s.cfg.OpenCodeAPIKey), nil
}

// Configured reports whether any OpenCode key is available.
func (s *Settings) Configured(ctx context.Context) (bool, error) {
	key, err := s.Key(ctx)
	if err != nil {
		return false, err
	}
	return key != "", nil
}

// SetKey encrypts and stores the API key. The value is never logged or echoed.
func (s *Settings) SetKey(ctx context.Context, apiKey, updatedBy string) error {
	apiKey = strings.TrimSpace(apiKey)
	if apiKey == "" {
		return fmt.Errorf("%w: API key must not be empty", ErrInvalidSetting)
	}
	if len(apiKey) > maxAPIKeyLength {
		return fmt.Errorf("%w: API key is too long", ErrInvalidSetting)
	}
	blob, err := auth.Encrypt(s.dataKey, []byte(apiKey))
	if err != nil {
		return fmt.Errorf("provider: encrypt API key: %w", err)
	}
	return s.st.SetAppSetting(ctx, KeyAPIKey, base64.StdEncoding.EncodeToString(blob), updatedBy)
}

// FallbackState is the recorded reason the active model is not the selected one.
type FallbackState struct {
	Active bool      `json:"active"`
	From   string    `json:"from"`
	To     string    `json:"to"`
	Reason string    `json:"reason"`
	At     time.Time `json:"at"`
}

// SelectedModels is the household/guest model pair shown in the panel.
type SelectedModels struct {
	Chat  string `json:"chat"`
	Guest string `json:"guest"`
}

// ModelView is one catalog entry as exposed over HTTP.
type ModelView struct {
	ID             string             `json:"id"`
	Name           string             `json:"name"`
	Family         string             `json:"family"`
	ContextLimit   int                `json:"contextLimit"`
	OutputLimit    int                `json:"outputLimit"`
	MonthlyUsage   map[string]float64 `json:"monthlyUsage"`
	Featured       bool               `json:"featured"`
	ToolsSupported bool               `json:"toolsSupported"`
	PricingInput   float64            `json:"pricingInput"`
	PricingOutput  float64            `json:"pricingOutput"`
}

// Snapshot is the full provider state returned by GET/PATCH.
type Snapshot struct {
	Provider      string         `json:"provider"`
	KeyConfigured bool           `json:"keyConfigured"`
	Plan          string         `json:"plan"`
	Plans         []string       `json:"plans"`
	Selected      SelectedModels `json:"selected"`
	Functions     []FunctionView `json:"functions"`
	GeminiModels  []GeminiModel  `json:"geminiModels"`
	GeminiCatalog string         `json:"geminiCatalogError,omitempty"`
	Fallback      []string       `json:"fallback"`
	Models        []ModelView    `json:"models"`
	FallbackState *FallbackState `json:"fallbackState"`
	CatalogStale  bool           `json:"catalogStale"`
}

// Snapshot reads the current provider state, refreshing the catalog when its
// cache is older than an hour.
func (s *Settings) Snapshot(ctx context.Context) (Snapshot, error) {
	providerName, err := s.provider(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	plan, err := s.plan(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	chat := s.FunctionModel(ctx, FunctionChat)
	guest := s.FunctionModel(ctx, FunctionGuest)
	fallback, err := s.fallbackIDs(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	keyConfigured, err := s.Configured(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	state, err := s.readFallbackState(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	models, stale, err := s.catalog(ctx, false)
	if err != nil {
		return Snapshot{}, err
	}
	geminiModels, geminiErr := s.GeminiModels(ctx)
	geminiCatalog := ""
	if geminiErr != nil {
		geminiCatalog = geminiErr.Error()
	}

	snap := Snapshot{
		Provider:      providerName,
		KeyConfigured: keyConfigured,
		Plan:          plan,
		Plans:         append([]string(nil), Plans...),
		Selected:      SelectedModels{Chat: chat, Guest: guest},
		Functions:     s.Functions(ctx),
		GeminiModels:  geminiModels,
		GeminiCatalog: geminiCatalog,
		Fallback:      fallback,
		Models:        make([]ModelView, 0, len(models)),
		FallbackState: state,
		CatalogStale:  stale,
	}
	for _, model := range models {
		snap.Models = append(snap.Models, ModelView{
			ID:             model.ID,
			Name:           model.Name,
			Family:         model.Family,
			ContextLimit:   model.ContextLimit,
			OutputLimit:    model.OutputLimit,
			MonthlyUsage:   model.MonthlyUsage,
			Featured:       model.Featured,
			ToolsSupported: model.ToolsSupported,
			PricingInput:   model.PricingInput,
			PricingOutput:  model.PricingOutput,
		})
	}
	return snap, nil
}

// Patch is the PATCH /api/settings/provider body. Nil fields are untouched.
type Patch struct {
	Provider   *string            `json:"provider"`
	ModelChat  *string            `json:"modelChat"`
	ModelGuest *string            `json:"modelGuest"`
	Plan       *string            `json:"plan"`
	Fallback   *[]string          `json:"fallback"`
	Functions  map[string]*string `json:"functions"`
	// FunctionProviders pins a row to one provider (chat and guest only).
	FunctionProviders map[string]*string `json:"functionProviders"`
}

// Update validates and applies a settings patch, then returns the new state.
// An empty model or fallback value deletes the override so the environment
// default applies again.
func (s *Settings) Update(ctx context.Context, patch Patch, updatedBy string) (Snapshot, error) {
	if patch.Provider != nil {
		value := strings.ToLower(strings.TrimSpace(*patch.Provider))
		if !contains(Providers, value) {
			return Snapshot{}, fmt.Errorf("%w: provider must be one of %s", ErrInvalidSetting, strings.Join(Providers, ", "))
		}
		if err := s.st.SetAppSetting(ctx, KeyProvider, value, updatedBy); err != nil {
			return Snapshot{}, err
		}
	}
	if patch.Plan != nil {
		value := strings.ToLower(strings.TrimSpace(*patch.Plan))
		if !contains(Plans, value) {
			return Snapshot{}, fmt.Errorf("%w: plan must be one of %s", ErrInvalidSetting, strings.Join(Plans, ", "))
		}
		if err := s.st.SetAppSetting(ctx, KeyPlan, value, updatedBy); err != nil {
			return Snapshot{}, err
		}
	}

	if patch.ModelChat != nil || patch.ModelGuest != nil {
		models, _, err := s.catalog(ctx, false)
		if err != nil {
			return Snapshot{}, err
		}
		// Each row writes its own provider's key, so switching the global
		// default (or pinning one row) never overwrites the other side.
		chatKey, guestKey := KeyModelChat, KeyModelGuest
		if s.FunctionProvider(ctx, FunctionChat) == "gemini" {
			chatKey = KeyGeminiChat
		}
		if s.FunctionProvider(ctx, FunctionGuest) == "gemini" {
			guestKey = KeyGeminiGuest
		}
		if patch.ModelChat != nil {
			if err := s.updateModel(ctx, chatKey, *patch.ModelChat, true, models, updatedBy); err != nil {
				return Snapshot{}, err
			}
		}
		if patch.ModelGuest != nil {
			if err := s.updateModel(ctx, guestKey, *patch.ModelGuest, false, models, updatedBy); err != nil {
				return Snapshot{}, err
			}
		}
	}

	// Provider pins land first: a model patch in the same request has to
	// validate against the row's new provider, not the one it is leaving.
	if patch.FunctionProviders != nil {
		for id, value := range patch.FunctionProviders {
			if err := s.updateFunctionProvider(ctx, id, value, updatedBy); err != nil {
				return Snapshot{}, err
			}
		}
	}

	if patch.Functions != nil {
		models, _, err := s.catalog(ctx, false)
		if err != nil {
			return Snapshot{}, err
		}
		for id, value := range patch.Functions {
			if err := s.updateFunction(ctx, id, value, models, updatedBy); err != nil {
				return Snapshot{}, err
			}
		}
	}

	if patch.Fallback != nil {
		ids := make([]string, 0, len(*patch.Fallback))
		for _, id := range *patch.Fallback {
			id = strings.TrimSpace(id)
			if id != "" {
				ids = append(ids, id)
			}
		}
		if len(ids) == 0 {
			if err := s.st.DeleteAppSetting(ctx, KeyFallback); err != nil {
				return Snapshot{}, err
			}
		} else if err := s.st.SetAppSetting(ctx, KeyFallback, strings.Join(ids, ","), updatedBy); err != nil {
			return Snapshot{}, err
		}
	}

	return s.Snapshot(ctx)
}

func (s *Settings) updateModel(ctx context.Context, key, id string, requireTools bool, models []opencode.Model, updatedBy string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return s.st.DeleteAppSetting(ctx, key)
	}
	// Without a catalog (offline boot, no cache) validation is impossible, so
	// the id is stored and the resolver falls back later if it stays unknown.
	if len(models) > 0 {
		model, ok := findModel(models, id)
		if !ok {
			return fmt.Errorf("%w: %s", ErrUnknownModel, id)
		}
		if requireTools && !model.ToolsSupported {
			return fmt.Errorf("%w: %s does not support tools", ErrUnknownModel, id)
		}
	}
	return s.st.SetAppSetting(ctx, key, id, updatedBy)
}

// setting reads an app setting with an environment fallback.
func (s *Settings) setting(ctx context.Context, key, fallback string) (string, error) {
	value, ok, err := s.st.GetAppSetting(ctx, key)
	if err != nil {
		return "", err
	}
	if !ok || strings.TrimSpace(value) == "" {
		return fallback, nil
	}
	return strings.TrimSpace(value), nil
}

func (s *Settings) provider(ctx context.Context) (string, error) {
	value, err := s.setting(ctx, KeyProvider, s.cfg.AIProvider)
	if err != nil {
		return "", err
	}
	return strings.ToLower(strings.TrimSpace(value)), nil
}

func (s *Settings) plan(ctx context.Context) (string, error) {
	value, err := s.setting(ctx, KeyPlan, s.cfg.OpenCodePlan)
	if err != nil {
		return "", err
	}
	return strings.ToLower(strings.TrimSpace(value)), nil
}

func (s *Settings) fallbackIDs(ctx context.Context) ([]string, error) {
	value, err := s.setting(ctx, KeyFallback, "")
	if err != nil {
		return nil, err
	}
	if value == "" {
		return []string{}, nil
	}
	ids := make([]string, 0, 4)
	for _, id := range strings.Split(value, ",") {
		id = strings.TrimSpace(id)
		if id != "" {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

// catalog returns the model catalog, serving the cached copy while it is
// younger than catalogTTL. A failed fetch returns the cached copy with
// stale=true, or an empty slice when there is no cache at all.
// RefreshCatalog forces a catalog fetch so a model that was removed from the
// plan can be detected before the next turn. A failed fetch keeps the previous
// copy, exactly like the background refresh.
func (s *Settings) RefreshCatalog(ctx context.Context) error {
	_, _, err := s.catalog(ctx, true)
	return err
}

func (s *Settings) catalog(ctx context.Context, force bool) ([]opencode.Model, bool, error) {
	cached, cachedAt := s.readCatalog(ctx)
	if !force && len(cached) > 0 && s.now().Sub(cachedAt) < catalogTTL {
		return cached, false, nil
	}
	key, err := s.Key(ctx)
	if err != nil {
		return nil, false, err
	}
	models, fetchErr := s.NewClient(key).Models(ctx)
	if fetchErr != nil {
		if len(cached) > 0 {
			return cached, true, nil
		}
		return nil, true, nil
	}
	if err := s.writeCatalog(ctx, models); err != nil {
		return models, false, err
	}
	return models, false, nil
}

func (s *Settings) readCatalog(ctx context.Context) ([]opencode.Model, time.Time) {
	raw, ok, err := s.st.GetAppSetting(ctx, KeyCatalog)
	if err != nil || !ok || strings.TrimSpace(raw) == "" {
		return nil, time.Time{}
	}
	var models []opencode.Model
	if err := json.Unmarshal([]byte(raw), &models); err != nil {
		return nil, time.Time{}
	}
	atRaw, ok, err := s.st.GetAppSetting(ctx, KeyCatalogAt)
	if err != nil || !ok {
		return models, time.Time{}
	}
	at, err := time.Parse(time.RFC3339, atRaw)
	if err != nil {
		return models, time.Time{}
	}
	return models, at
}

func (s *Settings) writeCatalog(ctx context.Context, models []opencode.Model) error {
	encoded, err := json.Marshal(models)
	if err != nil {
		return fmt.Errorf("provider: encode catalog: %w", err)
	}
	if err := s.st.SetAppSetting(ctx, KeyCatalog, string(encoded), "provider"); err != nil {
		return err
	}
	return s.st.SetAppSetting(ctx, KeyCatalogAt, s.now().UTC().Format(time.RFC3339), "provider")
}

func (s *Settings) readFallbackState(ctx context.Context) (*FallbackState, error) {
	raw, ok, err := s.st.GetAppSetting(ctx, KeyFallbackState)
	if err != nil || !ok || strings.TrimSpace(raw) == "" {
		return nil, err
	}
	var state FallbackState
	if err := json.Unmarshal([]byte(raw), &state); err != nil {
		return nil, nil
	}
	return &state, nil
}

func (s *Settings) writeFallbackState(ctx context.Context, state FallbackState) error {
	encoded, err := json.Marshal(state)
	if err != nil {
		return fmt.Errorf("provider: encode fallback state: %w", err)
	}
	return s.st.SetAppSetting(ctx, KeyFallbackState, string(encoded), "provider")
}

func (s *Settings) clearFallbackState(ctx context.Context) error {
	_, ok, err := s.st.GetAppSetting(ctx, KeyFallbackState)
	if err != nil || !ok {
		return err
	}
	return s.st.DeleteAppSetting(ctx, KeyFallbackState)
}

func findModel(models []opencode.Model, id string) (opencode.Model, bool) {
	for _, model := range models {
		if model.ID == id {
			return model, true
		}
	}
	return opencode.Model{}, false
}

// cheapestFeatured picks the cheapest featured tool-capable paid chat model.
// Free models are excluded from the automatic choice — they stay selectable by
// hand — because a silent downgrade to a free model on every fallback would
// make Flo quietly weaker than the operator asked for. If every candidate is
// free, the cheapest of those is used rather than failing the turn.
// isPaid reports whether a model bills anything. Free models are still valid
// when selected explicitly, but they are skipped by every automatic choice.
func isPaid(model opencode.Model) bool {
	return model.PricingInput > 0 || model.PricingOutput > 0
}

func cheapestFeatured(models []opencode.Model) string {
	paid := isPaid
	candidates := make([]opencode.Model, 0, len(models))
	for _, model := range models {
		if model.ToolsSupported && model.Featured && paid(model) {
			candidates = append(candidates, model)
		}
	}
	if len(candidates) == 0 {
		for _, model := range models {
			if model.Featured && paid(model) {
				candidates = append(candidates, model)
			}
		}
	}
	if len(candidates) == 0 {
		for _, model := range models {
			if model.ToolsSupported {
				candidates = append(candidates, model)
			}
		}
	}
	if len(candidates) == 0 {
		return ""
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].PricingInput != candidates[j].PricingInput {
			return candidates[i].PricingInput < candidates[j].PricingInput
		}
		if candidates[i].PricingOutput != candidates[j].PricingOutput {
			return candidates[i].PricingOutput < candidates[j].PricingOutput
		}
		return candidates[i].ID < candidates[j].ID
	})
	return candidates[0].ID
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
