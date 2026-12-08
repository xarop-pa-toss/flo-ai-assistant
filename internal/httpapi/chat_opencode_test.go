package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/config"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/httpapi"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/provider"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/testutil"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools/adapters"
)

// openCodeFake is a Go-plan stand-in: it answers the catalog endpoint and a
// two-leg chat turn (tool call, then a spoken summary) for one model.
type openCodeFake struct {
	t            *testing.T
	model        string
	server       *httptest.Server
	sessions     []string
	authHeaders  []string
	chatRequests int
	removed      bool
}

func newOpenCodeFake(t *testing.T) *openCodeFake {
	t.Helper()
	fake := &openCodeFake{t: t, model: "claude-haiku-5-5"}
	fake.server = httptest.NewServer(http.HandlerFunc(fake.handle))
	t.Cleanup(fake.server.Close)
	return fake
}

func (f *openCodeFake) handle(w http.ResponseWriter, r *http.Request) {
	f.authHeaders = append(f.authHeaders, r.Header.Get("Authorization"))

	switch {
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/v1/models"):
		models := []map[string]any{}
		if !f.removed {
			models = append(models, map[string]any{
				"id":    f.model,
				"name":  "Claude Haiku 5.5",
				"type":  "chat",
				"go":    map[string]any{"monthly_usage": map[string]any{"go": 15, "go-plus": 60, "go-teams": 20}},
				"limit": map[string]any{"context": 1000000, "output": 128000},
				"cost": map[string]any{"text": map[string]any{
					"input":  map[string]any{"price": 0.1},
					"output": map[string]any{"price": 0.5},
				}},
				"capabilities": map[string]any{"tools": true},
			})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": models})
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/chat/completions"):
		f.chatRequests++
		f.sessions = append(f.sessions, r.Header.Get("x-opencode-session"))
		message := map[string]any{"role": "assistant", "content": "Added milk to your list."}
		if f.chatRequests == 1 {
			message["content"] = nil
			message["tool_calls"] = []map[string]any{{
				"id":   "toolu_test_1",
				"type": "function",
				"function": map[string]any{
					"name":      "todo.add",
					"arguments": `{"title":"milk"}`,
				},
			}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":    "chatcmpl-test",
			"model": f.model,
			"choices": []map[string]any{{
				"message":       message,
				"finish_reason": "stop",
			}},
			"usage": map[string]any{
				"prompt_tokens":     40,
				"completion_tokens": 9,
				"opencode": map[string]any{
					"billing_source": "go",
					"list_cost":      0.000038,
					"allowance":      0.000152,
				},
			},
		})
	default:
		http.NotFound(w, r)
	}
}

type openCodeChatEnv struct {
	t      *testing.T
	cfg    config.Config
	router *ginEngine
	store  *store.Store
	fake   *openCodeFake
}

func newOpenCodeChatEnv(t *testing.T) *openCodeChatEnv {
	t.Helper()
	fake := newOpenCodeFake(t)
	cfg := testutil.TestConfig(t.TempDir())
	cfg.DBPath = filepath.Join(t.TempDir(), "flo-opencode.sqlite")
	cfg.AuthTTL = time.Hour
	cfg.AIProvider = "opencode"
	cfg.OpenCodeBaseURL = fake.server.URL
	cfg.OpenCodePlan = "go"
	cfg.OpenCodeAPIKey = "oc_sk_test_key"
	cfg.ChatModel = "gemini-4-flash"
	cfg.GuestModel = "gemini-4-flash-lite"

	db, err := store.Open(context.Background(), cfg.DBPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	repo := store.New(db)

	hash, err := auth.HashPIN("4821")
	if err != nil {
		t.Fatalf("hash pin: %v", err)
	}
	if err := repo.CreateUser(context.Background(), store.User{ID: "u_owner", DisplayName: "Owner", Role: auth.RoleOwner, PINHash: hash}); err != nil {
		t.Fatalf("create user: %v", err)
	}
	if err := repo.CreateSession(context.Background(), store.Session{
		ID: "sess_owner", UserID: "u_owner", DeviceID: "dev_owner",
		Mode: auth.ModeDialogue, ExpiresAt: time.Now().Add(time.Hour),
		AuthorizedAt: time.Now(), CreatedAt: time.Now(),
	}); err != nil {
		t.Fatalf("create session: %v", err)
	}

	if err := repo.SetAppSetting(context.Background(), "opencode.model.chat", "claude-haiku-5-5", "u_owner"); err != nil {
		t.Fatalf("store chat model: %v", err)
	}
	settings := provider.NewSettings(repo, cfg.DataKey, cfg)
	registry := adapters.NewRegistry(adapters.Config{SearchModel: "test", ImageModel: "test"}, repo)
	router := httpapi.NewRouterWithDeps(cfg, httpapi.RouterDeps{
		Store:            repo,
		Tools:            registry,
		ProviderSettings: settings,
	})
	return &openCodeChatEnv{t: t, cfg: cfg, router: &ginEngine{router: router}, store: repo, fake: fake}
}

func TestChatUsesOpenCodeProviderForToolTurn(t *testing.T) {
	env := newOpenCodeChatEnv(t)

	status, payload := env.router.post(t, "sess_owner", "dev_owner", "/api/chat", map[string]any{
		"messages":  []map[string]string{{"role": "user", "content": "add milk"}},
		"withAudio": false,
	})
	if status != http.StatusOK {
		t.Fatalf("status = %d body=%v", status, payload)
	}
	if got := payload["reply"]; got != "Added milk to your list." {
		t.Fatalf("reply = %v, want the OpenCode summary", got)
	}
	if got := payload["model"]; got != env.fake.model {
		t.Fatalf("model = %v, want %v", got, env.fake.model)
	}
	results, _ := payload["toolResults"].([]any)
	if len(results) != 1 {
		t.Fatalf("toolResults = %v, want one entry", payload["toolResults"])
	}

	// The tool really ran against the household store.
	items, err := env.store.ListTodos(context.Background(), "u_owner")
	if err != nil {
		t.Fatalf("list todos: %v", err)
	}
	if len(items) != 1 || items[0].Title != "milk" {
		t.Fatalf("todos = %+v, want one milk item", items)
	}

	// Every call carried a session id and the stored key.
	if len(env.fake.sessions) != 2 {
		t.Fatalf("sessions = %v, want one per chat leg", env.fake.sessions)
	}
	for i, session := range env.fake.sessions {
		if session == "" {
			t.Fatalf("chat leg %d missing x-opencode-session", i)
		}
		if session != env.fake.sessions[0] {
			t.Fatalf("session id changed between legs: %v", env.fake.sessions)
		}
	}
	if env.fake.chatRequests != 2 {
		t.Fatalf("chat requests = %d, want 2", env.fake.chatRequests)
	}
	if !strings.HasPrefix(env.fake.authHeaders[len(env.fake.authHeaders)-1], "Bearer oc_sk_test_key") {
		t.Fatalf("authorization = %q", env.fake.authHeaders[len(env.fake.authHeaders)-1])
	}

	// The turn's allowance was recorded for the local 5-hour window.
	rows, err := env.store.ProviderUsageSince(context.Background(), time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatalf("provider usage: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("provider usage rows = %d, want one per leg", len(rows))
	}
	if rows[0].Allowance != 0.000152 {
		t.Fatalf("allowance = %v, want the provider value", rows[0].Allowance)
	}
}
