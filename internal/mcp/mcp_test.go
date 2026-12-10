package mcp_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/mcp"
)

// fakeMusicServer is a Soulbeet-shaped authorization server plus MCP endpoint.
// It enforces the details the real server enforces: JSON-only registration,
// form-encoded tokens, S256 PKCE, the resource parameter, and bearer checks.
type fakeMusicServer struct {
	t   *testing.T
	srv *httptest.Server

	mu             sync.Mutex
	registrations  []map[string]any
	tokenForms     []url.Values
	revocations    []url.Values
	expectedCode   string
	expectedChal   string
	rejectNext     int
	rejectTokens   map[string]bool
	refreshFails   bool
	sse            bool
	toolCalls      int
	tokenSeq       int
	currentAccess  string
	currentRefresh string
	validRefresh   map[string]bool
	lastToken      string
}

func newFakeMusicServer(t *testing.T) *fakeMusicServer {
	t.Helper()
	f := &fakeMusicServer{
		t:            t,
		rejectTokens: map[string]bool{},
		validRefresh: map[string]bool{},
	}
	f.srv = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeMusicServer) base() string { return f.srv.URL }

func (f *fakeMusicServer) endpoint() string { return f.srv.URL + "/mcp" }

func (f *fakeMusicServer) handle(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/.well-known/oauth-protected-resource/mcp":
		writeJSON(w, http.StatusOK, map[string]any{
			"resource":              f.base() + "/mcp",
			"authorization_servers": []string{f.base()},
			"scopes_supported":      []string{"soulful"},
		})
	case "/.well-known/oauth-authorization-server":
		writeJSON(w, http.StatusOK, map[string]any{
			"issuer":                                f.base(),
			"authorization_endpoint":                f.base() + "/oauth/authorize",
			"token_endpoint":                        f.base() + "/oauth/token",
			"registration_endpoint":                 f.base() + "/oauth/register",
			"revocation_endpoint":                   f.base() + "/oauth/revoke",
			"response_types_supported":              []string{"code"},
			"grant_types_supported":                 []string{"authorization_code", "refresh_token"},
			"token_endpoint_auth_methods_supported": []string{"none"},
			"code_challenge_methods_supported":      []string{"S256"},
			"scopes_supported":                      []string{"soulful", "offline_access"},
		})
	case "/oauth/register":
		if got := r.Header.Get("Content-Type"); !strings.HasPrefix(got, "application/json") {
			f.t.Errorf("registration content type = %q; want application/json", got)
			writeOAuthError(w, http.StatusBadRequest, "invalid_client_metadata", "json required")
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			f.t.Errorf("decode registration: %v", err)
			writeOAuthError(w, http.StatusBadRequest, "invalid_request", "bad json")
			return
		}
		f.mu.Lock()
		f.registrations = append(f.registrations, body)
		f.mu.Unlock()
		writeJSON(w, http.StatusCreated, map[string]any{
			"client_id":                  "dcr_test",
			"token_endpoint_auth_method": "none",
			"grant_types":                []string{"authorization_code", "refresh_token"},
			"response_types":             []string{"code"},
		})
	case "/oauth/token":
		f.handleToken(w, r)
	case "/oauth/revoke":
		_ = r.ParseForm()
		f.mu.Lock()
		f.revocations = append(f.revocations, r.PostForm)
		f.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{})
	case "/mcp":
		f.handleMCP(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (f *fakeMusicServer) handleToken(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeOAuthError(w, http.StatusMethodNotAllowed, "invalid_request", "POST only")
		return
	}
	if got := r.Header.Get("Content-Type"); !strings.HasPrefix(got, "application/x-www-form-urlencoded") {
		f.t.Errorf("token content type = %q; want the form encoding", got)
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "form encoding required")
		return
	}
	if err := r.ParseForm(); err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "bad form")
		return
	}
	form := r.PostForm
	f.mu.Lock()
	f.tokenForms = append(f.tokenForms, form)
	expectedCode := f.expectedCode
	expectedChal := f.expectedChal
	refreshFails := f.refreshFails
	f.mu.Unlock()

	if form.Get("client_id") != "dcr_test" {
		f.t.Errorf("token client_id = %q; want dcr_test", form.Get("client_id"))
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "unknown client")
		return
	}
	if form.Get("resource") != f.base()+"/mcp" {
		f.t.Errorf("token resource = %q; want %q", form.Get("resource"), f.base()+"/mcp")
		writeOAuthError(w, http.StatusBadRequest, "invalid_target", "resource mismatch")
		return
	}
	switch form.Get("grant_type") {
	case "authorization_code":
		if expectedChal == "" || mcp.Challenge(form.Get("code_verifier")) != expectedChal {
			f.t.Errorf("code_verifier does not match the challenge sent on authorize")
			writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "pkce mismatch")
			return
		}
		if form.Get("code") != expectedCode {
			writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "unknown code")
			return
		}
		if form.Get("redirect_uri") != "http://127.0.0.1:9765/api/mcp/oauth/callback" {
			f.t.Errorf("redirect_uri = %q; want the registered callback", form.Get("redirect_uri"))
			writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "redirect mismatch")
			return
		}
		f.issueTokens(w)
	case "refresh_token":
		if refreshFails {
			writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "REFRESH_REUSED")
			return
		}
		f.mu.Lock()
		valid := f.validRefresh[form.Get("refresh_token")]
		f.mu.Unlock()
		if !valid {
			writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "REFRESH_REUSED")
			return
		}
		f.issueTokens(w)
	default:
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "unsupported grant")
	}
}

func (f *fakeMusicServer) issueTokens(w http.ResponseWriter) {
	f.mu.Lock()
	f.tokenSeq++
	access := fmt.Sprintf("access-%d", f.tokenSeq)
	refresh := fmt.Sprintf("refresh-%d", f.tokenSeq)
	f.currentAccess = access
	f.currentRefresh = refresh
	f.validRefresh[refresh] = true
	f.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token":  access,
		"token_type":    "Bearer",
		"expires_in":    3600,
		"refresh_token": refresh,
		"scope":         "soulful offline_access",
	})
}

func (f *fakeMusicServer) handleMCP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	f.mu.Lock()
	f.lastToken = token
	rejected := f.rejectNext > 0 || f.rejectTokens[token] || token == "" || token != f.currentAccess
	if f.rejectNext > 0 {
		f.rejectNext--
	}
	sse := f.sse
	f.mu.Unlock()
	if rejected {
		w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+f.base()+`/.well-known/oauth-protected-resource/mcp"`)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"invalid_token"}`))
		return
	}

	var request struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		} `json:"params"`
	}
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		f.t.Errorf("decode mcp request: %v", err)
		return
	}
	if request.ID == nil {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	var result map[string]any
	var rpcErr map[string]any
	switch request.Method {
	case "initialize":
		result = map[string]any{
			"protocolVersion": "2025-11-25",
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "soulful", "version": "test"},
		}
	case "tools/call":
		f.mu.Lock()
		f.toolCalls++
		f.mu.Unlock()
		if request.Params.Name == "unknown_tool" {
			rpcErr = map[string]any{"code": -32602, "message": "Unknown tool: unknown_tool"}
			break
		}
		text := `{"ok":true,"tool":"` + request.Params.Name + `"}`
		result = map[string]any{
			"content": []map[string]any{{"type": "text", "text": text}},
			"isError": false,
		}
	default:
		rpcErr = map[string]any{"code": -32601, "message": "method not found"}
	}

	envelope := map[string]any{"jsonrpc": "2.0", "id": request.ID}
	if rpcErr != nil {
		envelope["error"] = rpcErr
	} else {
		envelope["result"] = result
	}
	raw, _ := json.Marshal(envelope)
	if !sse {
		writeRawJSON(w, http.StatusOK, raw)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, ": keep-alive\n\n")
	_, _ = io.WriteString(w, `data: {"jsonrpc":"2.0","method":"notifications/progress","params":{"progress":1}}`+"\n\n")
	_, _ = io.WriteString(w, "data: "+string(raw)+"\n\n")
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
	}
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	raw, _ := json.Marshal(body)
	writeRawJSON(w, status, raw)
}

func writeRawJSON(w http.ResponseWriter, status int, body []byte) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func writeOAuthError(w http.ResponseWriter, status int, code, description string) {
	writeJSON(w, status, map[string]any{"error": code, "error_description": description})
}

func (f *fakeMusicServer) setSSE(enabled bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sse = enabled
}

func (f *fakeMusicServer) formSnapshot() []url.Values {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]url.Values, len(f.tokenForms))
	copy(out, f.tokenForms)
	return out
}

func TestDiscoverReadsBothMetadataDocuments(t *testing.T) {
	f := newFakeMusicServer(t)
	meta, err := mcp.Discover(context.Background(), f.srv.Client(), f.endpoint())
	if err != nil {
		t.Fatalf("discover: %v", err)
	}
	if meta.Resource != f.base()+"/mcp" {
		t.Fatalf("resource = %q; want %q", meta.Resource, f.base()+"/mcp")
	}
	if meta.AuthorizationEndpoint != f.base()+"/oauth/authorize" || meta.TokenEndpoint != f.base()+"/oauth/token" {
		t.Fatalf("endpoints = %q/%q; want the fake server's", meta.AuthorizationEndpoint, meta.TokenEndpoint)
	}
	if meta.RegistrationEndpoint == "" || meta.RevocationEndpoint == "" {
		t.Fatalf("registration/revocation endpoints missing: %+v", meta)
	}
	if _, err := mcp.Discover(context.Background(), f.srv.Client(), "not a url"); err == nil {
		t.Fatal("discover accepted a relative endpoint")
	}
}

func TestRegisterSendsAJSONPublicClient(t *testing.T) {
	f := newFakeMusicServer(t)
	meta, err := mcp.Discover(context.Background(), f.srv.Client(), f.endpoint())
	if err != nil {
		t.Fatalf("discover: %v", err)
	}
	registration, err := mcp.Register(context.Background(), f.srv.Client(), meta, "http://127.0.0.1:9765/api/mcp/oauth/callback")
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	if registration.ClientID != "dcr_test" {
		t.Fatalf("client id = %q; want dcr_test", registration.ClientID)
	}
	if len(f.registrations) != 1 {
		t.Fatalf("registrations = %d; want 1", len(f.registrations))
	}
	body := f.registrations[0]
	if body["token_endpoint_auth_method"] != "none" {
		t.Fatalf("auth method = %v; want none", body["token_endpoint_auth_method"])
	}
	uris, _ := body["redirect_uris"].([]any)
	if len(uris) != 1 || uris[0] != "http://127.0.0.1:9765/api/mcp/oauth/callback" {
		t.Fatalf("redirect uris = %v; want the callback", body["redirect_uris"])
	}
	if grants, _ := body["grant_types"].([]any); len(grants) != 2 {
		t.Fatalf("grant types = %v; want authorization_code and refresh_token", body["grant_types"])
	}
	if _, err := mcp.Register(context.Background(), f.srv.Client(), meta, "http://flo.home/api/mcp/oauth/callback"); err == nil {
		t.Fatal("registration accepted a non-loopback http redirect")
	}
	if _, err := mcp.Register(context.Background(), f.srv.Client(), meta, "https://flo.home/api/mcp/oauth/callback"); err != nil {
		t.Fatalf("registration rejected an https redirect: %v", err)
	}
}

func TestAuthorizeURLUsesPKCEAndResource(t *testing.T) {
	meta := mcp.Metadata{AuthorizationEndpoint: "https://music.home/oauth/authorize", Resource: "https://music.home/mcp"}
	verifier, err := mcp.NewVerifier()
	if err != nil {
		t.Fatalf("verifier: %v", err)
	}
	if len(verifier) != 86 {
		t.Fatalf("verifier length = %d; want 86", len(verifier))
	}
	state, err := mcp.NewState()
	if err != nil {
		t.Fatalf("state: %v", err)
	}
	authorize, err := mcp.AuthorizeURL(meta, "dcr_x", "https://flo.home/api/mcp/oauth/callback", verifier, state)
	if err != nil {
		t.Fatalf("authorize url: %v", err)
	}
	parsed, err := url.Parse(authorize)
	if err != nil {
		t.Fatalf("parse authorize url: %v", err)
	}
	query := parsed.Query()
	checks := map[string]string{
		"response_type":         "code",
		"client_id":             "dcr_x",
		"redirect_uri":          "https://flo.home/api/mcp/oauth/callback",
		"state":                 state,
		"code_challenge_method": "S256",
		"code_challenge":        mcp.Challenge(verifier),
		"resource":              "https://music.home/mcp",
		"scope":                 "soulful offline_access",
	}
	for key, want := range checks {
		if got := query.Get(key); got != want {
			t.Fatalf("authorize %s = %q; want %q", key, got, want)
		}
	}
}

func TestExchangeRejectsInvalidGrantAsUnusable(t *testing.T) {
	f := newFakeMusicServer(t)
	ctx := context.Background()
	meta, err := mcp.Discover(ctx, f.srv.Client(), f.endpoint())
	if err != nil {
		t.Fatalf("discover: %v", err)
	}
	f.mu.Lock()
	f.expectedCode = "the-code"
	f.expectedChal = mcp.Challenge("verifier")
	f.mu.Unlock()

	if _, err := mcp.Exchange(ctx, f.srv.Client(), meta, "dcr_test", "wrong-code", "verifier", "http://127.0.0.1:9765/api/mcp/oauth/callback"); !errors.Is(err, mcp.ErrUnusable) {
		t.Fatalf("wrong code error = %v; want ErrUnusable", err)
	}
	tokens, err := mcp.Exchange(ctx, f.srv.Client(), meta, "dcr_test", "the-code", "verifier", "http://127.0.0.1:9765/api/mcp/oauth/callback")
	if err != nil {
		t.Fatalf("exchange: %v", err)
	}
	if tokens.AccessToken != "access-1" || tokens.RefreshToken != "refresh-1" {
		t.Fatalf("tokens = %q/%q; want access-1/refresh-1", tokens.AccessToken, tokens.RefreshToken)
	}
	if tokens.ExpiresAt.IsZero() {
		t.Fatal("exchange did not derive an expiry from expires_in")
	}
	f.mu.Lock()
	f.refreshFails = true
	f.mu.Unlock()
	if _, err := mcp.Refresh(ctx, f.srv.Client(), meta, "dcr_test", "refresh-1"); !errors.Is(err, mcp.ErrUnusable) {
		t.Fatalf("rejected refresh error = %v; want ErrUnusable", err)
	}
	if err := mcp.Revoke(ctx, f.srv.Client(), meta, "dcr_test", "refresh-1"); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if len(f.revocations) != 1 || f.revocations[0].Get("client_id") != "dcr_test" {
		t.Fatalf("revocations = %v; want one for dcr_test", f.revocations)
	}
}

func TestClientReadsJSONAndSERToolResults(t *testing.T) {
	f := newFakeMusicServer(t)
	f.mu.Lock()
	f.currentAccess = "token"
	f.mu.Unlock()
	client := &mcp.Client{Endpoint: f.endpoint(), HTTP: f.srv.Client()}
	version, err := client.Initialize(context.Background(), "token")
	if err != nil {
		t.Fatalf("initialize: %v", err)
	}
	if version != "2025-11-25" {
		t.Fatalf("protocol version = %q; want 2025-11-25", version)
	}
	result, err := client.CallTool(context.Background(), "token", version, "get_status", nil)
	if err != nil {
		t.Fatalf("call tool: %v", err)
	}
	if result.Text != `{"ok":true,"tool":"get_status"}` {
		t.Fatalf("tool text = %q; want the server document", result.Text)
	}

	f.setSSE(true)
	sseResult, err := client.CallTool(context.Background(), "token", version, "search_library", map[string]any{"query": "x"})
	if err != nil {
		t.Fatalf("sse call tool: %v", err)
	}
	if sseResult.Text != `{"ok":true,"tool":"search_library"}` {
		t.Fatalf("sse tool text = %q; want the result event", sseResult.Text)
	}

	if _, err := client.CallTool(context.Background(), "bad-token", version, "get_status", nil); !errors.Is(err, mcp.ErrUnauthorized) {
		t.Fatalf("rejected token error = %v; want ErrUnauthorized", err)
	}
	if _, err := client.CallTool(context.Background(), "token", version, "unknown_tool", nil); err == nil {
		t.Fatal("unknown tool call succeeded")
	} else {
		var rpc *mcp.RPCError
		if !errors.As(err, &rpc) || rpc.Code != -32602 {
			t.Fatalf("unknown tool error = %v; want RPC -32602", err)
		}
	}
}
