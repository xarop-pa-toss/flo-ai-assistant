package provider

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"strings"
)

// Resolver roles.
const (
	RoleChat  = "chat"
	RoleGuest = "guest"
)

// Fallback reasons recorded in fallback_state.
const (
	ReasonNoKey            = "no_key"
	ReasonModelUnavailable = "model_unavailable"
)

// Selection is the provider + model pair resolved for one turn.
type Selection struct {
	Provider string
	Model    string
	// SessionSeed is a stable id the chat path should keep for the whole Flo
	// conversation. OpenCode Go rejects requests without one.
	SessionSeed string
}

// Resolve selects the provider and model for a role ("chat" or "guest").
// Gemini is used only when the provider setting says gemini or OpenCode is
// selected but has no key; the latter records a fallback with reason "no_key".
func (s *Settings) Resolve(ctx context.Context, role string) (Selection, error) {
	// Each audience row can be pinned to its own provider: the household may
	// run on OpenCode Go while guests stay on Gemini (or the other way round).
	row := FunctionChat
	if role == RoleGuest {
		row = FunctionGuest
	}
	providerName := s.FunctionProvider(ctx, row)
	if providerName == "" {
		value, err := s.provider(ctx)
		if err != nil {
			return Selection{}, err
		}
		providerName = value
	}

	if providerName == "opencode" {
		key, err := s.Key(ctx)
		if err != nil {
			return Selection{}, err
		}
		if key == "" {
			state := FallbackState{
				Active: true,
				From:   "opencode",
				To:     "gemini",
				Reason: ReasonNoKey,
				At:     s.now().UTC(),
			}
			if err := s.writeFallbackState(ctx, state); err != nil {
				return Selection{}, err
			}
			return Selection{Provider: "gemini", Model: s.geminiModel(ctx, role)}, nil
		}
		return s.resolveOpenCode(ctx, role)
	}

	// The provider setting is gemini: any earlier OpenCode fallback is stale.
	if err := s.clearFallbackState(ctx); err != nil {
		return Selection{}, err
	}
	return Selection{Provider: "gemini", Model: s.geminiModel(ctx, role)}, nil
}

func (s *Settings) resolveOpenCode(ctx context.Context, role string) (Selection, error) {
	selected, err := s.selectedModel(ctx, role)
	if err != nil {
		return Selection{}, err
	}

	models, _, err := s.catalog(ctx, false)
	if err != nil {
		return Selection{}, err
	}
	// No catalog at all (offline boot with no cache): trust the configured id.
	// The first completion decides, and ClassifyError can retry it.
	if len(models) == 0 {
		return Selection{Provider: "opencode", Model: selected, SessionSeed: newSessionSeed()}, nil
	}

	if _, ok := findModel(models, selected); ok {
		if err := s.clearFallbackState(ctx); err != nil {
			return Selection{}, err
		}
		return Selection{Provider: "opencode", Model: selected, SessionSeed: newSessionSeed()}, nil
	}

	fallbackIDs, err := s.fallbackIDs(ctx)
	if err != nil {
		return Selection{}, err
	}
	candidates := append([]string(nil), fallbackIDs...)
	if env := strings.TrimSpace(s.cfg.OpenCodeFallbackModel); env != "" {
		candidates = append(candidates, env)
	}

	chosen := ""
	for _, id := range candidates {
		// Free models are excluded here for the same reason cheapestFeatured
		// excludes them: an automatic downgrade to a free third-party model
		// would quietly change who serves the household's turns. Selecting one
		// by hand stays allowed.
		if model, ok := findModel(models, id); ok && model.ToolsSupported && isPaid(model) {
			chosen = model.ID
			break
		}
	}
	if chosen == "" {
		chosen = cheapestFeatured(models)
	}
	if chosen == "" || chosen == selected {
		// Nothing usable in the catalog: keep the configured id so the
		// completion error path can report a typed model_unavailable.
		return Selection{Provider: "opencode", Model: selected, SessionSeed: newSessionSeed()}, nil
	}

	state := FallbackState{
		Active: true,
		From:   selected,
		To:     chosen,
		Reason: ReasonModelUnavailable,
		At:     s.now().UTC(),
	}
	if err := s.writeFallbackState(ctx, state); err != nil {
		return Selection{}, err
	}
	return Selection{Provider: "opencode", Model: chosen, SessionSeed: newSessionSeed()}, nil
}

// selectedModel returns the override, else the environment default for the
// role. The environment default is a plain model id, so it works for both
// providers.
func (s *Settings) selectedModel(ctx context.Context, role string) (string, error) {
	if role == RoleGuest {
		return s.setting(ctx, KeyModelGuest, s.cfg.GuestModel)
	}
	return s.setting(ctx, KeyModelChat, s.cfg.ChatModel)
}

// geminiModel reads the Gemini-side chat model directly. It must not go
// through FunctionModel here: the provider setting may still say opencode
// while the turn is falling back to Gemini, and an OpenCode id would then be
// handed to the Gemini API.
func (s *Settings) geminiModel(ctx context.Context, role string) string {
	key, def := KeyGeminiChat, s.cfg.ChatModel
	if role == RoleGuest {
		key, def = KeyGeminiGuest, s.cfg.GuestModel
	}
	return s.FunctionModelKey(ctx, key, def)
}

// newSessionSeed mints a per-conversation id. An entropy failure returns an
// empty seed; the chat path then omits the header and the provider rejects the
// request locally instead of silently reusing a constant id.
func newSessionSeed() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return ""
	}
	return "flo_" + hex.EncodeToString(b[:])
}
