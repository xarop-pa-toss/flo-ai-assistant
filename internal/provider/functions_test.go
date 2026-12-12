package provider

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/gemini"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/opencode"
)

// geminiList is the catalog the fake Gemini key serves in these tests.
func geminiList(_ context.Context) ([]gemini.ModelInfo, error) {
	return []gemini.ModelInfo{
		{ID: "gemini-3.5-flash", Name: "Gemini 3.5 Flash"},
		{ID: "gemini-3.8-live", Name: "Gemini 3.8 Live"},
		{ID: "gemini-3.8-flash-lite-tts", Name: "Gemini 3.8 TTS"},
		{ID: "gemini-3.1-flash-lite-image", Name: "Gemini 3.1 Image"},
	}, nil
}

func strPtr(value string) *string { return &value }

func TestFunctionModelsDefaultToTheEnvironment(t *testing.T) {
	env := newTestEnv(t)
	settings := env.settings(&fakeClient{})
	settings.ListGeminiModels = geminiList

	want := map[string]string{
		FunctionChat:      env.cfg.ChatModel,
		FunctionGuest:     env.cfg.GuestModel,
		FunctionLive:      env.cfg.LiveModel,
		FunctionGuestLive: env.cfg.GuestLiveModel,
		FunctionSearch:    env.cfg.SearchModel,
		FunctionImage:     env.cfg.ImageModel,
		FunctionTTS:       env.cfg.TTSModel,
	}
	for function, expected := range want {
		if got := settings.FunctionModel(env.ctx, function); got != expected {
			t.Errorf("%s = %q, want environment default %q", function, got, expected)
		}
	}
}

func TestFunctionUpdateStoresGeminiSideRows(t *testing.T) {
	env := newTestEnv(t)
	settings := env.settings(&fakeClient{})
	settings.ListGeminiModels = geminiList

	// Provider stays opencode: a Gemini-only row must still accept a Gemini id.
	snap, err := settings.Update(env.ctx, Patch{Functions: map[string]*string{
		FunctionLive: strPtr("gemini-3.8-live"),
		FunctionTTS:  strPtr("gemini-3.8-flash-lite-tts"),
	}}, "u_owner")
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	rows := make(map[string]FunctionView, len(snap.Functions))
	for _, row := range snap.Functions {
		rows[row.ID] = row
	}
	if got := rows[FunctionLive].Model; got != "gemini-3.8-live" {
		t.Errorf("live model = %q, want the stored override", got)
	}
	if got := rows[FunctionTTS].Model; got != "gemini-3.8-flash-lite-tts" {
		t.Errorf("tts model = %q, want the stored override", got)
	}

	// An empty value clears the row back to the environment default.
	snap, err = settings.Update(env.ctx, Patch{Functions: map[string]*string{
		FunctionLive: strPtr(""),
	}}, "u_owner")
	if err != nil {
		t.Fatalf("clear: %v", err)
	}
	for _, row := range snap.Functions {
		if row.ID == FunctionLive && row.Model != env.cfg.LiveModel {
			t.Errorf("live after clear = %q, want %q", row.Model, env.cfg.LiveModel)
		}
	}
}

func TestFunctionUpdateRejectsUnknownIdsAndModels(t *testing.T) {
	env := newTestEnv(t)
	settings := env.settings(&fakeClient{})
	settings.ListGeminiModels = geminiList

	if _, err := settings.Update(env.ctx, Patch{Functions: map[string]*string{
		"smoke-signals": strPtr("gemini-3.5-flash"),
	}}, "u_owner"); !errors.Is(err, ErrInvalidSetting) {
		t.Errorf("unknown function err = %v, want ErrInvalidSetting", err)
	}

	if _, err := settings.Update(env.ctx, Patch{Functions: map[string]*string{
		FunctionImage: strPtr("gemini-9.9-imaginary"),
	}}, "u_owner"); !errors.Is(err, ErrUnknownModel) {
		t.Errorf("unknown gemini model err = %v, want ErrUnknownModel", err)
	}

	if _, err := settings.Update(env.ctx, Patch{Functions: map[string]*string{
		FunctionImage: strPtr("gemini flash; drop table"),
	}}, "u_owner"); !errors.Is(err, ErrUnknownModel) {
		t.Errorf("malformed model err = %v, want ErrUnknownModel", err)
	}
}

func TestChatFunctionFollowsTheActiveProvider(t *testing.T) {
	env := newTestEnv(t)
	fake := &fakeClient{models: []opencode.Model{
		catalogModel("open-code-1", true),
	}}
	settings := env.settings(fake)
	settings.ListGeminiModels = geminiList

	// OpenCode is active: the chat row writes opencode.model.chat.
	if _, err := settings.Update(env.ctx, Patch{Functions: map[string]*string{
		FunctionChat: strPtr("open-code-1"),
	}}, "u_owner"); err != nil {
		t.Fatalf("opencode chat: %v", err)
	}

	// Switch to Gemini: the row shows the Gemini default, not the OpenCode id,
	// and stores into gemini.model.chat without touching the OpenCode pair.
	patch := "gemini"
	if _, err := settings.Update(env.ctx, Patch{Provider: &patch}, "u_owner"); err != nil {
		t.Fatalf("switch to gemini: %v", err)
	}
	if got := settings.FunctionModel(env.ctx, FunctionChat); got != env.cfg.ChatModel {
		t.Fatalf("chat on gemini = %q, want %q", got, env.cfg.ChatModel)
	}
	if _, err := settings.Update(env.ctx, Patch{Functions: map[string]*string{
		FunctionChat: strPtr("gemini-3.5-flash"),
	}}, "u_owner"); err != nil {
		t.Fatalf("gemini chat: %v", err)
	}
	if got := settings.FunctionModel(env.ctx, FunctionChat); got != "gemini-3.5-flash" {
		t.Fatalf("chat on gemini = %q, want gemini-3.5-flash", got)
	}

	// Switching back restores the OpenCode choice that was never overwritten.
	back := "opencode"
	if _, err := settings.Update(env.ctx, Patch{Provider: &back}, "u_owner"); err != nil {
		t.Fatalf("switch back: %v", err)
	}
	if got := settings.FunctionModel(env.ctx, FunctionChat); got != "open-code-1" {
		t.Fatalf("chat back on opencode = %q, want open-code-1", got)
	}
}

func TestResolveOnGeminiUsesTheGeminiChatRow(t *testing.T) {
	env := newTestEnv(t)
	settings := env.settings(&fakeClient{})
	settings.ListGeminiModels = geminiList

	patch := "gemini"
	if _, err := settings.Update(env.ctx, Patch{Provider: &patch}, "u_owner"); err != nil {
		t.Fatalf("switch to gemini: %v", err)
	}
	if _, err := settings.Update(env.ctx, Patch{Functions: map[string]*string{
		FunctionChat: strPtr("gemini-3.5-flash"),
	}}, "u_owner"); err != nil {
		t.Fatalf("gemini chat: %v", err)
	}

	selection, err := settings.Resolve(env.ctx, RoleChat)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if selection.Provider != "gemini" || selection.Model != "gemini-3.5-flash" {
		t.Fatalf("selection = %+v, want gemini/gemini-3.5-flash", selection)
	}
}

func TestFunctionProviderPinsOneAudienceRow(t *testing.T) {
	env := newTestEnv(t)
	settings := env.settings(&fakeClient{models: []opencode.Model{
		catalogModel("open-code-1", true),
	}})
	settings.ListGeminiModels = geminiList
	if err := settings.SetKey(env.ctx, "opencode-test-key", "u_owner"); err != nil {
		t.Fatalf("SetKey: %v", err)
	}

	// Global default is OpenCode; pin only the household row to Gemini.
	if _, err := settings.Update(env.ctx, Patch{FunctionProviders: map[string]*string{
		FunctionChat: strPtr("gemini"),
	}}, "u_owner"); err != nil {
		t.Fatalf("pin chat: %v", err)
	}
	if got := settings.FunctionProvider(env.ctx, FunctionChat); got != "gemini" {
		t.Fatalf("chat provider = %q, want gemini", got)
	}
	for _, row := range settings.Functions(env.ctx) {
		if row.ID == FunctionChat && !row.Pinned {
			t.Error("chat row is not marked pinned")
		}
		if row.ID == FunctionGuest && row.Pinned {
			t.Error("guest row is marked pinned without a pin")
		}
	}
	if got := settings.FunctionProvider(env.ctx, FunctionGuest); got != "opencode" {
		t.Fatalf("guest provider = %q, want opencode", got)
	}

	// Each row keeps its own model: the Gemini chat id must not leak into the
	// OpenCode guest row, nor the reverse.
	if _, err := settings.Update(env.ctx, Patch{Functions: map[string]*string{
		FunctionChat:  strPtr("gemini-3.5-flash"),
		FunctionGuest: strPtr("open-code-1"),
	}}, "u_owner"); err != nil {
		t.Fatalf("row models: %v", err)
	}
	chat, err := settings.Resolve(env.ctx, RoleChat)
	if err != nil {
		t.Fatalf("Resolve chat: %v", err)
	}
	if chat.Provider != "gemini" || chat.Model != "gemini-3.5-flash" {
		t.Fatalf("chat selection = %+v, want gemini/gemini-3.5-flash", chat)
	}
	guest, err := settings.Resolve(env.ctx, RoleGuest)
	if err != nil {
		t.Fatalf("Resolve guest: %v", err)
	}
	if guest.Provider != "opencode" || guest.Model != "open-code-1" {
		t.Fatalf("guest selection = %+v, want opencode/open-code-1", guest)
	}

	// Unpinning returns the row to whatever ai.provider says, without
	// touching either stored model.
	if _, err := settings.Update(env.ctx, Patch{FunctionProviders: map[string]*string{
		FunctionChat: strPtr(""),
	}}, "u_owner"); err != nil {
		t.Fatalf("unpin chat: %v", err)
	}
	if got := settings.FunctionProvider(env.ctx, FunctionChat); got != "opencode" {
		t.Fatalf("chat provider after unpin = %q, want opencode", got)
	}
	if got := settings.FunctionModel(env.ctx, FunctionChat); got != env.cfg.ChatModel {
		t.Fatalf("chat model after unpin = %q, want %q", got, env.cfg.ChatModel)
	}
}

func TestFunctionProviderRejectsOpenCodeForGeminiOnlyRows(t *testing.T) {
	env := newTestEnv(t)
	settings := env.settings(&fakeClient{})
	settings.ListGeminiModels = geminiList

	if _, err := settings.Update(env.ctx, Patch{FunctionProviders: map[string]*string{
		FunctionLive: strPtr("opencode"),
	}}, "u_owner"); !errors.Is(err, ErrInvalidSetting) {
		t.Errorf("pin live to opencode err = %v, want ErrInvalidSetting", err)
	}
	if _, err := settings.Update(env.ctx, Patch{FunctionProviders: map[string]*string{
		FunctionTTS: strPtr("nonsense"),
	}}, "u_owner"); !errors.Is(err, ErrInvalidSetting) {
		t.Errorf("pin tts to nonsense err = %v, want ErrInvalidSetting", err)
	}
	if _, err := settings.Update(env.ctx, Patch{FunctionProviders: map[string]*string{
		"smoke-signals": strPtr("gemini"),
	}}, "u_owner"); !errors.Is(err, ErrInvalidSetting) {
		t.Errorf("unknown function err = %v, want ErrInvalidSetting", err)
	}
}

func TestGeminiCatalogErrorIsReportedNotHidden(t *testing.T) {
	env := newTestEnv(t)
	settings := env.settings(&fakeClient{})
	settings.ListGeminiModels = func(context.Context) ([]gemini.ModelInfo, error) {
		return nil, errors.New("quota exceeded")
	}

	snap, err := settings.Snapshot(env.ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if !strings.Contains(snap.GeminiCatalog, "quota exceeded") {
		t.Errorf("geminiCatalogError = %q, want the upstream failure", snap.GeminiCatalog)
	}
	if len(snap.GeminiModels) != 0 {
		t.Errorf("geminiModels = %v, want empty on failure", snap.GeminiModels)
	}
}
