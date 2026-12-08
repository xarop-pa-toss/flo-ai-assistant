package provider

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/config"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/opencode"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
)

type fakeClient struct {
	models    []opencode.Model
	modelsErr error
	usage     []opencode.UsageRow
	usageErr  error
	calls     int
}

func (f *fakeClient) Models(ctx context.Context) ([]opencode.Model, error) {
	f.calls++
	if f.modelsErr != nil {
		return nil, f.modelsErr
	}
	return f.models, nil
}

func (f *fakeClient) UsageExport(ctx context.Context, days int) ([]opencode.UsageRow, error) {
	if f.usageErr != nil {
		return nil, f.usageErr
	}
	return f.usage, nil
}

type testEnv struct {
	st  *store.Store
	ctx context.Context
	cfg config.Config
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "provider.sqlite"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	cfg := config.Config{
		ChatModel:       "gemini-2.5-flash",
		GuestModel:      "gemini-2.5-flash-lite",
		AIProvider:      "opencode",
		OpenCodePlan:    "go",
		DataKey:         []byte(strings.Repeat("k", 32)),
		OpenCodeBaseURL: "https://opencode.ai/inference/go",
	}
	return &testEnv{st: store.New(db), ctx: ctx, cfg: cfg}
}

func (e *testEnv) settings(fake *fakeClient) *Settings {
	s := NewSettings(e.st, e.cfg.DataKey, e.cfg)
	s.NewClient = func(apiKey string) ProviderClient { return fake }
	s.Now = func() time.Time { return time.Date(2026, 5, 14, 12, 0, 0, 0, time.UTC) }
	return s
}

func catalogModel(id string, tools bool) opencode.Model {
	return opencode.Model{
		ID:             id,
		Name:           strings.ToUpper(id),
		Family:         "test",
		ContextLimit:   200000,
		OutputLimit:    8192,
		MonthlyUsage:   map[string]float64{"go": 15},
		ToolsSupported: tools,
		// Paid by default: free models are fixtures written explicitly, so a
		// generic catalog model never silently becomes the automatic choice.
		PricingInput:  0.15,
		PricingOutput: 0.60,
	}
}

func TestKeyRoundTripAndEnvFallback(t *testing.T) {
	env := newTestEnv(t)
	settings := env.settings(&fakeClient{})

	configured, err := settings.Configured(env.ctx)
	if err != nil {
		t.Fatalf("Configured: %v", err)
	}
	if configured {
		t.Fatal("Configured = true before any key was set")
	}

	if err := settings.SetKey(env.ctx, "sk-opencode-secret", "u_owner"); err != nil {
		t.Fatalf("SetKey: %v", err)
	}

	key, err := settings.Key(env.ctx)
	if err != nil {
		t.Fatalf("Key: %v", err)
	}
	if key != "sk-opencode-secret" {
		t.Fatalf("Key = %q, want the stored plaintext key", key)
	}

	// The stored row is encrypted base64, never the plaintext.
	raw, ok, err := env.st.GetAppSetting(env.ctx, KeyAPIKey)
	if err != nil || !ok {
		t.Fatalf("stored key row: ok=%v err=%v", ok, err)
	}
	if raw == "sk-opencode-secret" || strings.Contains(raw, "sk-opencode-secret") {
		t.Fatalf("stored key is not encrypted: %q", raw)
	}
	blob, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		t.Fatalf("stored key is not base64: %v", err)
	}
	if len(blob) == 0 {
		t.Fatal("stored ciphertext is empty")
	}

	// Environment key is the fallback on a store without a stored key.
	env.cfg.OpenCodeFallbackModel = ""
	env.cfg.OpenCodeAPIKey = "env-key"
	fallback := env.settings(&fakeClient{})
	key, err = fallback.Key(env.ctx)
	if err != nil {
		t.Fatalf("Key with env fallback: %v", err)
	}
	if key != "sk-opencode-secret" {
		t.Fatalf("Key = %q, want the stored key to win over the environment", key)
	}

	fresh := newTestEnv(t)
	fresh.cfg.OpenCodeAPIKey = "env-key"
	key, err = fresh.settings(&fakeClient{}).Key(fresh.ctx)
	if err != nil {
		t.Fatalf("Key on a store with only the environment key: %v", err)
	}
	if key != "env-key" {
		t.Fatalf("Key = %q, want env-key", key)
	}
}

func TestSetKeyRejectsEmpty(t *testing.T) {
	env := newTestEnv(t)
	settings := env.settings(&fakeClient{})
	if err := settings.SetKey(env.ctx, "   ", "u_owner"); !errors.Is(err, ErrInvalidSetting) {
		t.Fatalf("SetKey(empty) error = %v, want ErrInvalidSetting", err)
	}
	if err := settings.SetKey(env.ctx, "sk-test", "u_owner"); err != nil {
		t.Fatalf("SetKey: %v", err)
	}
}

func TestUpdateValidatesAgainstCatalog(t *testing.T) {
	env := newTestEnv(t)
	fake := &fakeClient{models: []opencode.Model{
		catalogModel("alpha", true),
		catalogModel("no-tools", false),
		catalogModel("beta", true),
	}}
	settings := env.settings(fake)

	// Prime the catalog cache.
	if _, err := settings.Snapshot(env.ctx); err != nil {
		t.Fatalf("Snapshot: %v", err)
	}

	unknown := "ghost-model"
	if _, err := settings.Update(env.ctx, Patch{ModelChat: &unknown}, "u_owner"); !errors.Is(err, ErrUnknownModel) {
		t.Fatalf("unknown chat model error = %v, want ErrUnknownModel", err)
	}

	noTools := "no-tools"
	if _, err := settings.Update(env.ctx, Patch{ModelChat: &noTools}, "u_owner"); !errors.Is(err, ErrUnknownModel) {
		t.Fatalf("chat model without tools error = %v, want ErrUnknownModel", err)
	}
	if _, err := settings.Update(env.ctx, Patch{ModelGuest: &noTools}, "u_owner"); err != nil {
		t.Fatalf("guest model without tools should be accepted: %v", err)
	}

	badPlan := "go-ultra"
	if _, err := settings.Update(env.ctx, Patch{Plan: &badPlan}, "u_owner"); !errors.Is(err, ErrInvalidSetting) {
		t.Fatalf("bad plan error = %v, want ErrInvalidSetting", err)
	}
	badProvider := "openai"
	if _, err := settings.Update(env.ctx, Patch{Provider: &badProvider}, "u_owner"); !errors.Is(err, ErrInvalidSetting) {
		t.Fatalf("bad provider error = %v, want ErrInvalidSetting", err)
	}

	chat := "beta"
	guest := "alpha"
	plan := "go-plus"
	providerName := "opencode"
	fallback := []string{"alpha", "beta"}
	snap, err := settings.Update(env.ctx, Patch{
		ModelChat:  &chat,
		ModelGuest: &guest,
		Plan:       &plan,
		Provider:   &providerName,
		Fallback:   &fallback,
	}, "u_owner")
	if err != nil {
		t.Fatalf("valid Update: %v", err)
	}
	if snap.Selected.Chat != "beta" || snap.Selected.Guest != "alpha" {
		t.Errorf("selected = %+v, want chat=beta guest=alpha", snap.Selected)
	}
	if snap.Plan != "go-plus" || snap.Provider != "opencode" {
		t.Errorf("plan/provider = %q/%q", snap.Plan, snap.Provider)
	}
	if strings.Join(snap.Fallback, ",") != "alpha,beta" {
		t.Errorf("fallback = %v", snap.Fallback)
	}
	if snap.KeyConfigured {
		t.Error("KeyConfigured = true with no key stored")
	}
	if len(snap.Models) != 3 {
		t.Errorf("models = %d, want 3", len(snap.Models))
	}

	// Empty string clears the override, back to the environment default.
	empty := ""
	snap, err = settings.Update(env.ctx, Patch{ModelChat: &empty}, "u_owner")
	if err != nil {
		t.Fatalf("clear model: %v", err)
	}
	if snap.Selected.Chat != env.cfg.ChatModel {
		t.Errorf("chat after clear = %q, want %q", snap.Selected.Chat, env.cfg.ChatModel)
	}
}

func TestCatalogCacheServedOnFetchFailure(t *testing.T) {
	env := newTestEnv(t)
	fake := &fakeClient{models: []opencode.Model{catalogModel("alpha", true)}}
	settings := env.settings(fake)
	now := time.Date(2026, 5, 14, 12, 0, 0, 0, time.UTC)
	settings.Now = func() time.Time { return now }

	if _, err := settings.Snapshot(env.ctx); err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if fake.calls != 1 {
		t.Fatalf("catalog fetches = %d, want 1", fake.calls)
	}

	// Within the TTL the cached catalog is served without a fetch.
	now = now.Add(30 * time.Minute)
	if _, err := settings.Snapshot(env.ctx); err != nil {
		t.Fatalf("Snapshot within TTL: %v", err)
	}
	if fake.calls != 1 {
		t.Fatalf("catalog fetches within TTL = %d, want 1", fake.calls)
	}

	// After the TTL a failing fetch serves the cached copy as stale.
	fake.modelsErr = errors.New("upstream down")
	now = now.Add(2 * time.Hour)
	snap, err := settings.Snapshot(env.ctx)
	if err != nil {
		t.Fatalf("Snapshot with failing fetch: %v", err)
	}
	if !snap.CatalogStale {
		t.Error("CatalogStale = false, want true")
	}
	if len(snap.Models) != 1 || snap.Models[0].ID != "alpha" {
		t.Errorf("models = %+v, want the cached alpha", snap.Models)
	}

	// No cache at all: an empty, stale catalog, not an error.
	empty := newTestEnv(t)
	settings = empty.settings(&fakeClient{modelsErr: errors.New("upstream down")})
	snap, err = settings.Snapshot(empty.ctx)
	if err != nil {
		t.Fatalf("Snapshot with no cache: %v", err)
	}
	if !snap.CatalogStale || len(snap.Models) != 0 {
		t.Errorf("no-cache snapshot = stale:%v models:%d, want stale empty", snap.CatalogStale, len(snap.Models))
	}
}

func TestResolveFallbackOrdering(t *testing.T) {
	env := newTestEnv(t)
	env.cfg.OpenCodeAPIKey = "sk-test"
	env.cfg.ChatModel = "gone-model"
	fake := &fakeClient{models: []opencode.Model{
		{ID: "expensive", ToolsSupported: true, Featured: true, PricingInput: 9, PricingOutput: 9},
		{ID: "cheap", ToolsSupported: true, Featured: true, PricingInput: 0.1, PricingOutput: 0.1},
		catalogModel("fb-1", true),
		catalogModel("fb-2", true),
		{ID: "fb-3", ToolsSupported: false},
	}}
	settings := env.settings(fake)

	fallback := []string{"missing", "fb-3", "fb-2", "fb-1"}
	if _, err := settings.Update(env.ctx, Patch{Fallback: &fallback}, "u_owner"); err != nil {
		t.Fatalf("Update fallback: %v", err)
	}
	selection, err := settings.Resolve(env.ctx, RoleChat)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if selection.Provider != "opencode" || selection.Model != "fb-2" {
		t.Fatalf("selection = %+v, want opencode/fb-2 (skipping missing and no-tools)", selection)
	}
	if selection.SessionSeed == "" || !strings.HasPrefix(selection.SessionSeed, "flo_") {
		t.Errorf("SessionSeed = %q, want a flo_ seed", selection.SessionSeed)
	}
	state, err := settings.readFallbackState(env.ctx)
	if err != nil || state == nil {
		t.Fatalf("fallback state: %+v, %v", state, err)
	}
	if !state.Active || state.From != "gone-model" || state.To != "fb-2" || state.Reason != ReasonModelUnavailable {
		t.Errorf("fallback state = %+v", state)
	}

	// The configured env fallback is consulted after the setting list.
	empty := []string{}
	if _, err := settings.Update(env.ctx, Patch{Fallback: &empty}, "u_owner"); err != nil {
		t.Fatalf("clear fallback: %v", err)
	}
	env.cfg.OpenCodeFallbackModel = "fb-1"
	env.cfg.OpenCodeAPIKey = "sk-test"
	settings = env.settings(fake)
	selection, err = settings.Resolve(env.ctx, RoleChat)
	if err != nil {
		t.Fatalf("Resolve with env fallback: %v", err)
	}
	if selection.Model != "fb-1" {
		t.Fatalf("selection model = %q, want fb-1", selection.Model)
	}

	// No usable fallback: cheapest featured paid tools model. The free model
	// is featured and cheapest, but an automatic downgrade to it would make
	// Flo quietly weaker than the operator asked for.
	fake.models = append(fake.models, opencode.Model{ID: "free", ToolsSupported: true, Featured: true})
	fullCatalog := append([]opencode.Model(nil), fake.models...)
	env.cfg.OpenCodeFallbackModel = ""
	settings = env.settings(fake)
	selection, err = settings.Resolve(env.ctx, RoleChat)
	if err != nil {
		t.Fatalf("Resolve with cheapest fallback: %v", err)
	}
	if selection.Model != "cheap" {
		t.Fatalf("selection model = %q, want cheap (free skipped)", selection.Model)
	}

	// Only free models left: use one instead of failing the turn.
	fake.models = []opencode.Model{{ID: "free", ToolsSupported: true, Featured: true}}
	if err := settings.RefreshCatalog(env.ctx); err != nil {
		t.Fatalf("refresh catalog: %v", err)
	}
	selection, err = settings.Resolve(env.ctx, RoleChat)
	if err != nil {
		t.Fatalf("Resolve free-only: %v", err)
	}
	if selection.Model != "free" {
		t.Fatalf("selection model = %q, want free when nothing paid exists", selection.Model)
	}
	fake.models = fullCatalog
	if err := settings.RefreshCatalog(env.ctx); err != nil {
		t.Fatalf("restore catalog: %v", err)
	}

	// A configured fallback that is free is skipped too: the exclusion is a
	// property of automatic choice, not of one helper.
	freeFallback := []string{"free"}
	if _, err := settings.Update(env.ctx, Patch{Fallback: &freeFallback}, "u_owner"); err != nil {
		t.Fatalf("set free fallback: %v", err)
	}
	env.cfg.OpenCodeFallbackModel = ""
	selection, err = settings.Resolve(env.ctx, RoleChat)
	if err != nil {
		t.Fatalf("Resolve with a free configured fallback: %v", err)
	}
	if selection.Model != "cheap" {
		t.Fatalf("selection model = %q, want cheap (free configured fallback skipped)", selection.Model)
	}

	// A resolvable primary clears the fallback state.
	primary := "fb-2"
	if _, err := settings.Update(env.ctx, Patch{ModelChat: &primary}, "u_owner"); err != nil {
		t.Fatalf("set primary: %v", err)
	}
	selection, err = settings.Resolve(env.ctx, RoleChat)
	if err != nil || selection.Model != "fb-2" {
		t.Fatalf("resolve primary = %+v, %v", selection, err)
	}
	state, err = settings.readFallbackState(env.ctx)
	if err != nil || state != nil {
		t.Errorf("fallback state after a resolvable primary = %+v, %v; want cleared", state, err)
	}
}

func TestResolveNeverSilentlyFallsBackToGemini(t *testing.T) {
	// The provider setting says gemini: gemini is used, fallback state cleared.
	env := newTestEnv(t)
	env.cfg.AIProvider = "gemini"
	settings := env.settings(&fakeClient{})
	selection, err := settings.Resolve(env.ctx, RoleChat)
	if err != nil {
		t.Fatalf("Resolve gemini: %v", err)
	}
	if selection.Provider != "gemini" || selection.Model != env.cfg.ChatModel {
		t.Fatalf("selection = %+v, want gemini/%s", selection, env.cfg.ChatModel)
	}

	// OpenCode selected but no key: gemini with reason no_key, and the guest
	// role uses the guest model.
	env2 := newTestEnv(t)
	env2.cfg.OpenCodeAPIKey = ""
	settings = env2.settings(&fakeClient{})
	selection, err = settings.Resolve(env2.ctx, RoleGuest)
	if err != nil {
		t.Fatalf("Resolve no-key guest: %v", err)
	}
	if selection.Provider != "gemini" || selection.Model != env2.cfg.GuestModel {
		t.Fatalf("selection = %+v, want gemini/%s", selection, env2.cfg.GuestModel)
	}
	state, err := settings.readFallbackState(env2.ctx)
	if err != nil || state == nil {
		t.Fatalf("fallback state: %+v, %v", state, err)
	}
	if state.Reason != ReasonNoKey || state.From != "opencode" || state.To != "gemini" {
		t.Errorf("fallback state = %+v, want no_key opencode→gemini", state)
	}
}

func TestUsagePercentMath(t *testing.T) {
	env := newTestEnv(t)
	env.cfg.OpenCodeAPIKey = "sk-test"
	now := time.Date(2026, 5, 14, 12, 0, 0, 0, time.UTC) // Thursday; week starts Mon 11th.
	fake := &fakeClient{
		models: []opencode.Model{
			{ID: "m1", ToolsSupported: true, MonthlyUsage: map[string]float64{"go": 15}},
			{ID: "free", ToolsSupported: true, MonthlyUsage: map[string]float64{"go": 0}},
		},
		usage: []opencode.UsageRow{
			{Day: "2026-05-13", Provider: "anthropic", Model: "m1", Requests: 3, InputTokens: 100, OutputTokens: 50, CacheRead: 10, CostUSD: 1.50},
			{Day: "2026-05-10", Provider: "anthropic", Model: "m1", Requests: 1, InputTokens: 10, OutputTokens: 10, CostUSD: 0.30}, // Sunday before this week
			{Day: "2026-04-30", Model: "m1", Requests: 1, CostUSD: 0.30},                                                           // previous month
			{Day: "2026-05-12", Model: "free", Requests: 2, CostUSD: 0.50},                                                         // zero allowance contributes 0%
		},
	}
	settings := env.settings(fake)
	settings.Now = func() time.Time { return now }

	// Local per-turn record inside the 5-hour window: 0.75 / 15 = 5%.
	settings.Now = func() time.Time { return now.Add(-1 * time.Hour) }
	if err := settings.RecordTurn(env.ctx, "m1", 0, 0.75); err != nil {
		t.Fatalf("RecordTurn: %v", err)
	}
	// Outside the window: must not count.
	settings.Now = func() time.Time { return now.Add(-6 * time.Hour) }
	if err := settings.RecordTurn(env.ctx, "m1", 0, 0.90); err != nil {
		t.Fatalf("RecordTurn outside window: %v", err)
	}
	settings.Now = func() time.Time { return now }

	report, err := settings.Usage(env.ctx, 30)
	if err != nil {
		t.Fatalf("Usage: %v", err)
	}

	// Month: 1.50 + 0.30 + 0.50 = 2.30 list spend; m1 percent 1.50/15 + 0.30/15 = 12%.
	if got, want := report.Windows.Month.Used, 12.0; got != want {
		t.Errorf("month used = %v, want %v", got, want)
	}
	// Week: only the 13th row (the 10th is last week).
	if got, want := report.Windows.Week.Used, 10.0; got != want {
		t.Errorf("week used = %v, want %v", got, want)
	}
	// 5-hour window comes from Flo's records only.
	if got, want := report.Windows.FiveHour.Used, 5.0; got != want {
		t.Errorf("fiveHour used = %v, want %v", got, want)
	}
	if report.Windows.Month.Limit != 100 || report.Windows.Week.Limit != 50 || report.Windows.FiveHour.Limit != 20 {
		t.Errorf("limits = %+v, want 100/50/20", report.Windows)
	}
	if !report.MonthApprox {
		t.Error("MonthApprox = false, want true")
	}
	if report.Plan != "go" || report.MonthlyUSD != 10 {
		t.Errorf("plan/monthlyUSD = %q/%v, want go/10", report.Plan, report.MonthlyUSD)
	}
	if !report.AsOf.Equal(now) {
		t.Errorf("asOf = %s, want %s", report.AsOf, now)
	}
	if got, want := report.Spent.FiveHour, 0.75; got != want {
		t.Errorf("fiveHour spend = %v, want %v", got, want)
	}
	if report.Spent.Month != 2.30 {
		t.Errorf("month spend = %v, want 2.30", report.Spent.Month)
	}
	// Rows span the last 30 days (today-29 = April 15), so all four CSV rows
	// qualify even though April 30 is outside the month/week windows.
	if len(report.Rows) != 4 {
		t.Fatalf("rows = %d, want 4: %+v", len(report.Rows), report.Rows)
	}
	if report.Totals.Requests != 7 {
		t.Errorf("total requests = %d, want 7", report.Totals.Requests)
	}
}

func TestUsageWithoutKeyReportsLocalWindowOnly(t *testing.T) {
	env := newTestEnv(t)
	env.cfg.OpenCodeAPIKey = ""
	now := time.Date(2026, 5, 14, 12, 0, 0, 0, time.UTC)
	settings := env.settings(&fakeClient{})
	settings.Now = func() time.Time { return now.Add(-1 * time.Hour) }
	if err := settings.RecordTurn(env.ctx, "m1", 0, 0.75); err != nil {
		t.Fatalf("RecordTurn: %v", err)
	}
	settings.Now = func() time.Time { return now }

	report, err := settings.Usage(env.ctx, 30)
	if err != nil {
		t.Fatalf("Usage without key: %v", err)
	}
	if len(report.Rows) != 0 || report.Windows.Month.Used != 0 {
		t.Errorf("report = %+v, want empty CSV windows", report)
	}
	if report.Windows.FiveHour.Used != 0 {
		// No catalog means the model's monthly_usage is unknown, so the local
		// record resolves to 0 percent rather than a guess.
		t.Errorf("fiveHour used = %v, want 0 without a catalog", report.Windows.FiveHour.Used)
	}
}

func TestExportDaysMapping(t *testing.T) {
	cases := []struct {
		in, want int
	}{
		{0, 30}, {-5, 30}, {1, 7}, {7, 7}, {8, 30}, {30, 30}, {31, 90}, {90, 90}, {365, 90},
	}
	for _, tc := range cases {
		if got := exportDays(tc.in); got != tc.want {
			t.Errorf("exportDays(%d) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestCatalogPayloadIsValidJSON(t *testing.T) {
	// Guard the cache contract: the stored catalog must round-trip through the
	// same JSON the panel reads.
	env := newTestEnv(t)
	fake := &fakeClient{models: []opencode.Model{catalogModel("alpha", true)}}
	settings := env.settings(fake)
	if _, err := settings.Snapshot(env.ctx); err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	raw, ok, err := env.st.GetAppSetting(env.ctx, KeyCatalog)
	if err != nil || !ok {
		t.Fatalf("catalog row: ok=%v err=%v", ok, err)
	}
	var models []opencode.Model
	if err := json.Unmarshal([]byte(raw), &models); err != nil {
		t.Fatalf("catalog is not JSON: %v", err)
	}
	if len(models) != 1 || models[0].ID != "alpha" {
		t.Fatalf("catalog = %+v", models)
	}
}
