package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/config"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/conversation"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/httpapi"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/mcp"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/provider"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/testutil"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools"
)

type mcpEnv struct {
	t       *testing.T
	cfg     config.Config
	router  *gin.Engine
	store   *store.Store
	manager *mcp.Manager
	devices map[string]string
}

// fakeMCPHub serves discovery, registration, the token endpoint and the MCP
// endpoint on one loopback origin, which is what the client's https-or-loopback
// rule expects from httptest.
type fakeMCPHub struct {
	t          *testing.T
	server     *httptest.Server
	tokenCalls int
}

func newFakeMCPHub(t *testing.T) *fakeMCPHub {
	t.Helper()
	hub := &fakeMCPHub{t: t}
	mux := http.NewServeMux()
	hub.server = httptest.NewServer(mux)
	t.Cleanup(hub.server.Close)
	base := hub.server.URL

	mux.HandleFunc("/.well-known/oauth-protected-resource/mcp", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"resource":"` + base + `/mcp","authorization_servers":["` + base + `"]}`))
	})
	mux.HandleFunc("/.well-known/oauth-authorization-server", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"issuer":"` + base + `","authorization_endpoint":"` + base + `/oauth/authorize","token_endpoint":"` + base + `/oauth/token","registration_endpoint":"` + base + `/oauth/register","revocation_endpoint":"` + base + `/oauth/revoke","code_challenge_methods_supported":["S256"]}`))
	})
	mux.HandleFunc("/oauth/register", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"client_id":"dcr_test"}`))
	})
	mux.HandleFunc("/oauth/token", func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Errorf("parse token form: %v", err)
		}
		if r.PostForm.Get("resource") == "" {
			t.Errorf("token request has no resource indicator")
		}
		hub.tokenCalls++
		_, _ = w.Write([]byte(`{"access_token":"access1","refresh_token":"refresh1","expires_in":3600,"scope":"soulful"}`))
	})
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer access1" {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		switch req.Method {
		case "initialize":
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":` + string(req.ID) + `,"result":{"protocolVersion":"2026-07-28","serverInfo":{"name":"soulbeet","version":"test"}}}`))
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":` + string(req.ID) + `,"result":{"tools":[
				{"name":"get_status","description":"health","inputSchema":{"type":"object","properties":{}},"annotations":{"readOnlyHint":true}},
				{"name":"search_library","description":"find songs","inputSchema":{"type":"object","properties":{"query":{"type":"string"}},"required":["query"]},"annotations":{"readOnlyHint":true}},
				{"name":"delete_playlist","description":"remove","inputSchema":{"type":"object","properties":{}},"annotations":{}}
			]}}`))
		default:
			t.Errorf("unexpected MCP method %q", req.Method)
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":` + string(req.ID) + `,"error":{"code":-32601,"message":"nope"}}`))
		}
	})
	return hub
}

func newMCPEnv(t *testing.T, hubURL string) *mcpEnv {
	t.Helper()
	cfg := testutil.TestConfig(t.TempDir())
	cfg.DBPath = filepath.Join(t.TempDir(), "flo-mcp.sqlite")
	cfg.AuthTTL = time.Hour
	cfg.AdminElevationTTL = 15 * time.Minute
	cfg.SoulbeetMCPURL = hubURL + "/mcp"

	ctx := context.Background()
	db, err := store.Open(ctx, cfg.DBPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	repo := store.New(db)
	hash, err := auth.HashPIN("4821")
	if err != nil {
		t.Fatalf("hash pin: %v", err)
	}
	if err := repo.CreateUser(ctx, store.User{ID: "u_owner", DisplayName: "Owner", Role: auth.RoleOwner, PINHash: hash}); err != nil {
		t.Fatalf("create user: %v", err)
	}

	registry := tools.NewRegistry()
	manager := mcp.NewManager(repo, cfg.DataKey, map[string]string{"soulbeet": cfg.SoulbeetMCPURL})
	handlers := &httpapi.MCPHandlers{
		Manager:     manager,
		Registry:    registry,
		TTL:         cfg.AdminElevationTTL,
		RedirectURI: "https://flo.home/api/mcp/oauth/callback",
	}
	router := httpapi.NewRouterWithDeps(cfg, httpapi.RouterDeps{
		Store:            repo,
		Conversations:    conversation.New(repo),
		ChatClient:       &testutil.FakeChatClient{Reply: "ok"},
		ProviderSettings: provider.NewSettings(repo, cfg.DataKey, cfg),
		MCP:              handlers,
	})
	return &mcpEnv{t: t, cfg: cfg, router: router, store: repo, manager: manager, devices: map[string]string{}}
}

func (e *mcpEnv) call(method, path string, body any, cookie *http.Cookie) *httptest.ResponseRecorder {
	e.t.Helper()
	var payload string
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			e.t.Fatalf("marshal: %v", err)
		}
		payload = string(encoded)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, strings.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	if cookie != nil {
		req.AddCookie(cookie)
		if device, ok := e.devices[cookie.Value]; ok {
			req.Header.Set(httpapi.DeviceHeader, device)
		}
	}
	e.router.ServeHTTP(rec, req)
	return rec
}

func (e *mcpEnv) loginOwner() *http.Cookie {
	e.t.Helper()
	rec := e.call(http.MethodPost, "/api/auth/pin", map[string]string{
		"userId": "u_owner", "pin": "4821", "deviceId": "desk", "mode": "dialogue",
	}, nil)
	if rec.Code != http.StatusOK {
		e.t.Fatalf("login = %d: %s", rec.Code, rec.Body.String())
	}
	cookie := findCookie(e.t, rec, httpapi.SessionCookieName)
	e.devices[cookie.Value] = "desk"
	return cookie
}

func (e *mcpEnv) elevate(cookie *http.Cookie) {
	e.t.Helper()
	rec := e.call(http.MethodPost, "/api/settings/elevate", map[string]string{"pin": "4821"}, cookie)
	if rec.Code != http.StatusOK {
		e.t.Fatalf("elevate = %d: %s", rec.Code, rec.Body.String())
	}
}

func TestMCPConnectFlowRegistersAllowlistedTools(t *testing.T) {
	hub := newFakeMCPHub(t)
	env := newMCPEnv(t, hub.server.URL)
	cookie := env.loginOwner()
	env.elevate(cookie)

	rec := env.call(http.MethodPost, "/api/mcp/connect", map[string]string{"server": "soulbeet"}, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("connect = %d: %s", rec.Code, rec.Body.String())
	}
	var connect struct {
		AuthorizeURL string `json:"authorizeUrl"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &connect); err != nil {
		t.Fatalf("decode connect: %v", err)
	}
	parsed, err := url.Parse(connect.AuthorizeURL)
	if err != nil || parsed.Query().Get("state") == "" {
		t.Fatalf("authorize url = %q (%v)", connect.AuthorizeURL, err)
	}
	if !strings.Contains(connect.AuthorizeURL, "code_challenge_method=S256") {
		t.Fatalf("authorize url lacks PKCE: %s", connect.AuthorizeURL)
	}

	callback := env.call(http.MethodGet, "/api/mcp/oauth/callback?state="+url.QueryEscape(parsed.Query().Get("state"))+"&code=good", nil, cookie)
	if callback.Code != http.StatusFound || !strings.Contains(callback.Header().Get("Location"), "mcp=connected") {
		t.Fatalf("callback = %d location=%q body=%s", callback.Code, callback.Header().Get("Location"), callback.Body.String())
	}
	if hub.tokenCalls != 1 {
		t.Fatalf("token calls = %d", hub.tokenCalls)
	}
	if _, err := env.store.MCPGrant(context.Background(), "soulbeet", "u_owner"); err != nil {
		t.Fatalf("grant not stored: %v", err)
	}

	rec = env.call(http.MethodGet, "/api/mcp/status", nil, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var status struct {
		Servers []struct {
			Connected bool `json:"connected"`
			ToolCount int  `json:"toolCount"`
		} `json:"servers"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &status); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	if len(status.Servers) != 1 || !status.Servers[0].Connected || status.Servers[0].ToolCount != 3 {
		t.Fatalf("status = %+v", status.Servers)
	}

	rec = env.call(http.MethodPost, "/api/mcp/disconnect", nil, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("disconnect = %d: %s", rec.Code, rec.Body.String())
	}
	if _, err := env.store.MCPGrant(context.Background(), "soulbeet", "u_owner"); err == nil {
		t.Fatal("grant survived disconnect")
	}
}

func TestMCPCallbackRejectsForgedState(t *testing.T) {
	hub := newFakeMCPHub(t)
	env := newMCPEnv(t, hub.server.URL)
	cookie := env.loginOwner()
	env.elevate(cookie)

	rec := env.call(http.MethodGet, "/api/mcp/oauth/callback?state=forged&code=good", nil, cookie)
	if rec.Code != http.StatusFound || !strings.Contains(rec.Header().Get("Location"), "mcp=error") {
		t.Fatalf("callback = %d location=%q", rec.Code, rec.Header().Get("Location"))
	}
	if hub.tokenCalls != 0 {
		t.Fatalf("forged state spent a token exchange")
	}
}

func TestMCPConnectRequiresElevation(t *testing.T) {
	hub := newFakeMCPHub(t)
	env := newMCPEnv(t, hub.server.URL)
	cookie := env.loginOwner()

	rec := env.call(http.MethodPost, "/api/mcp/connect", map[string]string{"server": "soulbeet"}, cookie)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("connect without elevation = %d: %s", rec.Code, rec.Body.String())
	}
}

func TestMCPRoutesAnswer503WhenNotConfigured(t *testing.T) {
	cfg := testutil.TestConfig(t.TempDir())
	cfg.DBPath = filepath.Join(t.TempDir(), "flo-nomcp.sqlite")
	ctx := context.Background()
	db, err := store.Open(ctx, cfg.DBPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	repo := store.New(db)
	router := httpapi.NewRouterWithDeps(cfg, httpapi.RouterDeps{Store: repo})

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/mcp/status", nil)
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "mcp_unavailable") {
		t.Fatalf("body = %s", rec.Body.String())
	}
}
