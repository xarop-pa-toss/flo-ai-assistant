package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools"
)

func ownerSession(userID string) auth.AuthSession {
	now := time.Now().UTC()
	return auth.AuthSession{
		ID:           "sess1",
		UserID:       userID,
		DeviceID:     "dev1",
		Role:         auth.RoleOwner,
		ExpiresAt:    now.Add(time.Hour),
		AuthorizedAt: now.Add(-time.Minute),
	}
}

func seedCachedTools(t *testing.T, st *store.Store) {
	t.Helper()
	schema := json.RawMessage(`{
		"type": "object",
		"properties": {
			"query": {"type": "string", "description": "what to search"},
			"limit": {"type": ["integer", "null"], "minimum": 1, "maximum": 50}
		},
		"required": ["query"],
		"additionalProperties": false,
		"$defs": {"unused": {"type": "string"}}
	}`)
	destructiveSchema := json.RawMessage(`{
		"type": "object",
		"properties": {"playlistId": {"type": "string"}}
	}`)
	if err := st.SaveMCPTools(context.Background(), "soulbeet", []store.MCPTool{
		{Server: "soulbeet", Name: "search_library", Title: "Search library", Description: "Find songs", InputSchema: schema, ReadOnly: true},
		{Server: "soulbeet", Name: "get_status", Title: "Status", Description: "Server health", InputSchema: json.RawMessage(`{}`), ReadOnly: true},
		{Server: "soulbeet", Name: "ensure_in_library", Title: "Download", Description: "Queue a download", InputSchema: destructiveSchema, ReadOnly: false},
		{Server: "soulbeet", Name: "delete_playlist", Title: "Delete playlist", Description: "Remove a playlist", InputSchema: destructiveSchema, Destructive: true},
	}); err != nil {
		t.Fatalf("seed cached tools: %v", err)
	}
}

func TestRegisterCachedNeedsNoToken(t *testing.T) {
	st, userID := testStore(t)
	seedCachedTools(t, st)
	manager := NewManager(st, make([]byte, 32), map[string]string{"soulbeet": "https://music.home/mcp"})
	reg := tools.NewRegistry()

	count, err := RegisterCached(context.Background(), reg, manager, ServerConfig{Name: "soulbeet"})
	if err != nil {
		t.Fatalf("RegisterCached: %v", err)
	}
	if count != 3 {
		t.Fatalf("registered %d tools, want 3 (the allowlist hides delete_playlist)", count)
	}
	specs := reg.ToolSpecs(ownerSession(userID))
	names := make([]string, 0, len(specs))
	for _, spec := range specs {
		names = append(names, spec.Name)
	}
	want := []string{"soulbeet.acquire", "soulbeet.search", "soulbeet.status"}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Fatalf("specs = %v, want %v", names, want)
	}
	for _, spec := range specs {
		if !json.Valid(spec.Parameters) || len(spec.Parameters) < 2 {
			t.Fatalf("%s parameters = %s", spec.Name, spec.Parameters)
		}
	}
}

func TestMCPToolsStayOutOfVoiceSessions(t *testing.T) {
	st, userID := testStore(t)
	seedCachedTools(t, st)
	manager := NewManager(st, make([]byte, 32), nil)
	reg := tools.NewRegistry()
	if _, err := RegisterCached(context.Background(), reg, manager, ServerConfig{Name: "soulbeet"}); err != nil {
		t.Fatalf("register: %v", err)
	}
	names := make([]string, 0, 3)
	for _, decl := range reg.LiveDeclarations(ownerSession(userID)) {
		names = append(names, decl.Name)
	}
	if strings.Join(names, ",") != "soulbeet.search,soulbeet.status" {
		t.Fatalf("voice declarations = %v, want the read-only allowlist only", names)
	}
}

func TestMCPReadRunsThroughTheRegistry(t *testing.T) {
	st, userID := testStore(t)
	seedCachedTools(t, st)
	fake, server := startFake(t, "token1", false)
	manager := NewManager(st, make([]byte, 32), map[string]string{})
	manager.Register("soulbeet", server.URL)
	if err := manager.StoreGrant(context.Background(), "soulbeet", userID, "dcr_1",
		"https://flo.home/api/mcp/oauth/callback", "soulful", "https://music.home/mcp", "",
		Token{AccessToken: "token1", RefreshToken: "refresh1", ExpiresIn: 3600}); err != nil {
		t.Fatalf("grant: %v", err)
	}
	reg := tools.NewRegistry()
	if _, err := RegisterCached(context.Background(), reg, manager, ServerConfig{Name: "soulbeet"}); err != nil {
		t.Fatalf("register: %v", err)
	}

	result, err := reg.Invoke(context.Background(), "soulbeet.search",
		json.RawMessage(`{"query":"talking heads","limit":5}`), ownerSession(userID))
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if result.Error != nil || result.Confirmation != nil {
		t.Fatalf("result = %+v", result)
	}
	if result.Spoken == "" {
		t.Fatal("no spoken summary")
	}
	if !strings.Contains(string(result.Detail), "Once in a Lifetime") || !strings.Contains(string(result.Detail), `"server":"soulbeet"`) {
		t.Fatalf("detail = %s", result.Detail)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.calls) != 1 || fake.calls[0] != "search_library" {
		t.Fatalf("calls = %v", fake.calls)
	}
}

func TestMCPDestructiveNeedsConfirmationBeforeCalling(t *testing.T) {
	st, userID := testStore(t)
	seedCachedTools(t, st)
	fake, server := startFake(t, "token1", false)
	manager := NewManager(st, make([]byte, 32), map[string]string{})
	manager.Register("soulbeet", server.URL)
	if err := manager.StoreGrant(context.Background(), "soulbeet", userID, "dcr_1",
		"https://flo.home/api/mcp/oauth/callback", "soulful", "https://music.home/mcp", "",
		Token{AccessToken: "token1", RefreshToken: "refresh1", ExpiresIn: 3600}); err != nil {
		t.Fatalf("grant: %v", err)
	}
	reg := tools.NewRegistry()
	if _, err := RegisterCached(context.Background(), reg, manager, ServerConfig{Name: "soulbeet"}); err != nil {
		t.Fatalf("register: %v", err)
	}

	result, err := reg.Invoke(context.Background(), "soulbeet.acquire",
		json.RawMessage(`{"playlistId":"p1"}`), ownerSession(userID))
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if result.Confirmation == nil || !strings.Contains(result.Confirmation.Prompt, "Download") {
		t.Fatalf("result = %+v", result)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.calls) != 0 {
		t.Fatalf("server was called before approval: %v", fake.calls)
	}
}

func TestMCPGuestIsDenied(t *testing.T) {
	st, _ := testStore(t)
	seedCachedTools(t, st)
	manager := NewManager(st, make([]byte, 32), nil)
	reg := tools.NewRegistry()
	if _, err := RegisterCached(context.Background(), reg, manager, ServerConfig{Name: "soulbeet"}); err != nil {
		t.Fatalf("register: %v", err)
	}
	guest := auth.AuthSession{UserID: "g1", Role: auth.RoleGuest, ExpiresAt: time.Now().Add(time.Hour)}
	result, err := reg.Invoke(context.Background(), "soulbeet.search", json.RawMessage(`{"query":"x"}`), guest)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if result.Error == nil || result.Error.Code != "guest_tool_denied" {
		t.Fatalf("result = %+v", result)
	}
}

func TestMCPNotConnectedReportsSettings(t *testing.T) {
	st, userID := testStore(t)
	seedCachedTools(t, st)
	_, server := startFake(t, "", false)
	manager := NewManager(st, make([]byte, 32), map[string]string{"soulbeet": server.URL})
	reg := tools.NewRegistry()
	if _, err := RegisterCached(context.Background(), reg, manager, ServerConfig{Name: "soulbeet"}); err != nil {
		t.Fatalf("register: %v", err)
	}
	result, err := reg.Invoke(context.Background(), "soulbeet.search", json.RawMessage(`{"query":"x"}`), ownerSession(userID))
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if result.Error == nil || result.Error.Code != "mcp_not_connected" {
		t.Fatalf("result = %+v", result)
	}
}

func TestSanitizeSchemaDropsUnsupportedKeywords(t *testing.T) {
	schema := map[string]any{
		"$ref":  "#/$defs/x",
		"anyOf": []any{map[string]any{"type": "string"}},
	}
	if got := sanitizeSchema(schema); got != nil {
		t.Fatalf("$ref-only schema = %v, want nil", got)
	}
	object := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"nested": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"keep": map[string]any{"type": "string", "enum": []any{"a", "b"}},
					"drop": map[string]any{"$ref": "#/$defs/y"},
				},
				"required": []any{"keep", 3},
			},
		},
	}
	got := sanitizeSchema(object)
	props, _ := got["properties"].(map[string]any)
	nested, _ := props["nested"].(map[string]any)
	if _, ok := nested["properties"].(map[string]any)["drop"]; ok {
		t.Fatal("unsupported property survived")
	}
	keep := nested["properties"].(map[string]any)["keep"].(map[string]any)
	if got := keep["enum"].([]any)[0]; got != "a" {
		t.Fatalf("enum = %v", got)
	}
}
