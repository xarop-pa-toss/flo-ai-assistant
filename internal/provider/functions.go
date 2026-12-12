package provider

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/opencode"
)

// Gemini-side function model keys. The chat and guest rows keep their
// OpenCode keys (opencode.model.chat / opencode.model.guest) because the
// provider setting decides which pair is live; these hold the Gemini ids so
// switching provider back and forth never loses either choice.
const (
	KeyGeminiChat      = "gemini.model.chat"
	KeyGeminiGuest     = "gemini.model.guest"
	KeyGeminiLive      = "gemini.model.live"
	KeyGeminiGuestLive = "gemini.model.guest_live"
	KeyGeminiSearch    = "gemini.model.search"
	KeyGeminiImage     = "gemini.model.image"
	KeyGeminiTTS       = "gemini.model.tts"
)

// Per-function provider pins. Only the rows that both providers can serve
// (chat and guest) honour them; an absent row means "follow ai.provider", so
// the drawer can switch one audience to Gemini without moving the other.
const (
	KeyFunctionProviderChat  = "function.provider.chat"
	KeyFunctionProviderGuest = "function.provider.guest"
)

// Function ids exposed in the settings drawer.
const (
	FunctionChat      = "chat"
	FunctionGuest     = "guest"
	FunctionLive      = "live"
	FunctionGuestLive = "guest_live"
	FunctionSearch    = "search"
	FunctionImage     = "image"
	FunctionTTS       = "tts"
)

// FunctionChoicedWith selects which catalog a row is picked from.
const (
	ChoiceProvider = "provider" // follows ai.provider: opencode or gemini
	ChoiceGemini   = "gemini"   // always Gemini (voice, search, image, speech)
)

// GeminiModel is one model the household's Gemini key can call.
type GeminiModel struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// FunctionView is one row of the "model per function" table.
type FunctionView struct {
	ID           string `json:"id"`
	Provider     string `json:"provider"`
	Model        string `json:"model"`
	DefaultModel string `json:"defaultModel"`
	ChoiceOf     string `json:"choiceOf"`
	// Pinned is true when this row carries its own provider pin, so the
	// drawer can show the pin instead of the inherited default.
	Pinned bool `json:"pinned,omitempty"`
}

// functionSpec describes one row without touching settings.
type functionSpec struct {
	id       string
	choiceOf string
	// key is the fixed app_settings key for Gemini-only rows. Empty means the
	// key depends on ai.provider (chat and guest).
	key     string
	def     func(cfg *configDefaults) string
	envName string
}

// configDefaults keeps the lookup declarative.
type configDefaults struct {
	chat, guest, live, guestLive, search, image, tts string
}

func (s *Settings) functionSpecs() []functionSpec {
	return []functionSpec{
		{id: FunctionChat, choiceOf: ChoiceProvider, def: func(d *configDefaults) string { return d.chat }},
		{id: FunctionGuest, choiceOf: ChoiceProvider, def: func(d *configDefaults) string { return d.guest }},
		{id: FunctionLive, choiceOf: ChoiceGemini, key: KeyGeminiLive, def: func(d *configDefaults) string { return d.live }},
		{id: FunctionGuestLive, choiceOf: ChoiceGemini, key: KeyGeminiGuestLive, def: func(d *configDefaults) string { return d.guestLive }},
		{id: FunctionSearch, choiceOf: ChoiceGemini, key: KeyGeminiSearch, def: func(d *configDefaults) string { return d.search }},
		{id: FunctionImage, choiceOf: ChoiceGemini, key: KeyGeminiImage, def: func(d *configDefaults) string { return d.image }},
		{id: FunctionTTS, choiceOf: ChoiceGemini, key: KeyGeminiTTS, def: func(d *configDefaults) string { return d.tts }},
	}
}

func (s *Settings) defaults() *configDefaults {
	return &configDefaults{
		chat:      s.cfg.ChatModel,
		guest:     s.cfg.GuestModel,
		live:      s.cfg.LiveModel,
		guestLive: s.cfg.GuestLiveModel,
		search:    s.cfg.SearchModel,
		image:     s.cfg.ImageModel,
		tts:       s.cfg.TTSModel,
	}
}

func (s *Settings) spec(id string) (functionSpec, bool) {
	for _, spec := range s.functionSpecs() {
		if spec.id == id {
			return spec, true
		}
	}
	return functionSpec{}, false
}

// providerKey returns the pin key for a provider-choice row, "false" when the
// row always runs on Gemini.
func providerKey(id string) (string, bool) {
	switch id {
	case FunctionChat:
		return KeyFunctionProviderChat, true
	case FunctionGuest:
		return KeyFunctionProviderGuest, true
	default:
		return "", false
	}
}

// FunctionProvider resolves which provider serves one row: the row's own pin
// when set, else ai.provider. Gemini-only rows always answer "gemini".
func (s *Settings) FunctionProvider(ctx context.Context, id string) string {
	if _, ok := s.spec(id); !ok {
		return ""
	}
	key, pinned := providerKey(id)
	if !pinned {
		return "gemini"
	}
	if value, err := s.setting(ctx, key, ""); err == nil {
		value = strings.ToLower(strings.TrimSpace(value))
		if contains(Providers, value) {
			return value
		}
	}
	providerName, err := s.provider(ctx)
	if err != nil {
		return strings.ToLower(strings.TrimSpace(s.cfg.AIProvider))
	}
	return providerName
}

// specKey returns the app_settings key a row writes to, resolving chat/guest
// against the row's provider. A function spec without a key must never reach
// here.
func (s *Settings) specKey(ctx context.Context, spec functionSpec) (string, error) {
	if spec.key != "" {
		return spec.key, nil
	}
	providerName := s.FunctionProvider(ctx, spec.id)
	if providerName == "gemini" {
		if spec.id == FunctionGuest {
			return KeyGeminiGuest, nil
		}
		return KeyGeminiChat, nil
	}
	if spec.id == FunctionGuest {
		return KeyModelGuest, nil
	}
	return KeyModelChat, nil
}

// FunctionModel resolves the model a function should call: the stored
// override when present, else the environment default.
func (s *Settings) FunctionModel(ctx context.Context, id string) string {
	spec, ok := s.spec(id)
	if !ok {
		return ""
	}
	def := spec.def(s.defaults())
	key, err := s.specKey(ctx, spec)
	if err != nil {
		return def
	}
	value, err := s.setting(ctx, key, def)
	if err != nil || strings.TrimSpace(value) == "" {
		return def
	}
	return strings.TrimSpace(value)
}

// FunctionModelKey resolves one explicit app_settings key with its default.
// Callers that must bypass the provider switch (the Gemini fallback) use it.
func (s *Settings) FunctionModelKey(ctx context.Context, key, def string) string {
	value, err := s.setting(ctx, key, def)
	if err != nil || strings.TrimSpace(value) == "" {
		return def
	}
	return strings.TrimSpace(value)
}

// Functions returns the table shown in the settings drawer, in a stable order.
func (s *Settings) Functions(ctx context.Context) []FunctionView {
	defaults := s.defaults()
	providerName, err := s.provider(ctx)
	if err != nil {
		providerName = strings.ToLower(strings.TrimSpace(s.cfg.AIProvider))
	}
	out := make([]FunctionView, 0, len(s.functionSpecs()))
	for _, spec := range s.functionSpecs() {
		rowProvider := providerName
		if spec.choiceOf == ChoiceGemini {
			rowProvider = "gemini"
		}
		rowPinned := false
		if key, pinned := providerKey(spec.id); pinned {
			rowProvider = s.FunctionProvider(ctx, spec.id)
			if value, err := s.setting(ctx, key, ""); err == nil && strings.TrimSpace(value) != "" {
				rowPinned = true
			}
		}
		out = append(out, FunctionView{
			ID:           spec.id,
			Provider:     rowProvider,
			Model:        s.FunctionModel(ctx, spec.id),
			DefaultModel: spec.def(defaults),
			ChoiceOf:     spec.choiceOf,
			Pinned:       rowPinned,
		})
	}
	return out
}

// GeminiModels returns the Gemini catalog for the picker, cached for
// catalogTTL. A failed fetch serves the previous list; the error is returned
// so the drawer can explain an empty picker instead of pretending it worked.
func (s *Settings) GeminiModels(ctx context.Context) ([]GeminiModel, error) {
	s.geminiMu.Lock()
	defer s.geminiMu.Unlock()

	if len(s.geminiModels) > 0 && s.now().Sub(s.geminiAt) < catalogTTL {
		return append([]GeminiModel(nil), s.geminiModels...), nil
	}
	if s.ListGeminiModels == nil {
		return append([]GeminiModel(nil), s.geminiModels...), nil
	}
	models, err := s.ListGeminiModels(ctx)
	if err != nil {
		return append([]GeminiModel(nil), s.geminiModels...), err
	}
	s.geminiModels = make([]GeminiModel, 0, len(models))
	for _, model := range models {
		if strings.TrimSpace(model.ID) == "" {
			continue
		}
		s.geminiModels = append(s.geminiModels, GeminiModel{ID: model.ID, Name: model.Name})
	}
	sort.Slice(s.geminiModels, func(i, j int) bool { return s.geminiModels[i].ID < s.geminiModels[j].ID })
	s.geminiAt = s.now()
	return append([]GeminiModel(nil), s.geminiModels...), nil
}

// geminiCatalogIDs is the validation set for Gemini-side rows; nil means the
// catalog is unknown (offline boot, missing key) and the id is trusted.
func (s *Settings) geminiCatalogIDs(ctx context.Context) map[string]struct{} {
	models, err := s.GeminiModels(ctx)
	if err != nil || len(models) == 0 {
		return nil
	}
	ids := make(map[string]struct{}, len(models))
	for _, model := range models {
		ids[model.ID] = struct{}{}
	}
	return ids
}

// updateFunction validates and stores one row of the function table. An empty
// value deletes the override so the environment default applies again.
func (s *Settings) updateFunction(ctx context.Context, id string, value *string, models []opencode.Model, updatedBy string) error {
	spec, ok := s.spec(id)
	if !ok {
		return fmt.Errorf("%w: unknown function %q", ErrInvalidSetting, id)
	}
	if value == nil {
		return nil
	}
	raw := strings.TrimSpace(*value)
	key, err := s.specKey(ctx, spec)
	if err != nil {
		return err
	}
	if raw == "" {
		return s.st.DeleteAppSetting(ctx, key)
	}
	if !validModelID(raw) {
		return fmt.Errorf("%w: %s", ErrUnknownModel, raw)
	}
	if spec.choiceOf == ChoiceProvider && s.FunctionProvider(ctx, id) != "gemini" {
		return s.updateModel(ctx, key, raw, id == FunctionChat, models, updatedBy)
	}
	// Refuse a Gemini id the key cannot call. An empty catalog means the list
	// was never fetched (offline boot, missing key): trust the id, like the
	// OpenCode path does with an empty catalog.
	if ids := s.geminiCatalogIDs(ctx); ids != nil {
		if _, ok := ids[raw]; !ok {
			return fmt.Errorf("%w: %s", ErrUnknownModel, raw)
		}
	}
	return s.st.SetAppSetting(ctx, key, raw, updatedBy)
}

// updateFunctionProvider pins or unpins the provider for one row. Only the
// rows both providers serve accept it; the rest would promise an OpenCode
// model that does not exist.
func (s *Settings) updateFunctionProvider(ctx context.Context, id string, value *string, updatedBy string) error {
	if _, ok := s.spec(id); !ok {
		return fmt.Errorf("%w: unknown function %q", ErrInvalidSetting, id)
	}
	key, pinned := providerKey(id)
	if !pinned {
		return fmt.Errorf("%w: function %q is always served by gemini", ErrInvalidSetting, id)
	}
	if value == nil {
		return nil
	}
	raw := strings.ToLower(strings.TrimSpace(*value))
	if raw == "" {
		return s.st.DeleteAppSetting(ctx, key)
	}
	if !contains(Providers, raw) {
		return fmt.Errorf("%w: provider must be one of %s", ErrInvalidSetting, strings.Join(Providers, ", "))
	}
	return s.st.SetAppSetting(ctx, key, raw, updatedBy)
}

// modelIDPattern keeps ids to the character set every provider uses.
func validModelID(id string) bool {
	if id == "" || len(id) > 100 {
		return false
	}
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '.', r == '-', r == '_', r == '/', r == ':':
		default:
			return false
		}
	}
	return true
}
