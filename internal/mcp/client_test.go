package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// fakeServer is a minimal Streamable HTTP MCP endpoint: initialize,
// notifications/initialized, tools/list and tools/call, with optional SSE
// framing and a bearer check that mimics Soulbeet's 401.
type fakeServer struct {
	t      *testing.T
	token  string
	stream bool

	mu          sync.Mutex
	initialized int
	calls       []string
	seenArgs    []string
}

func (f *fakeServer) handler(w http.ResponseWriter, r *http.Request) {
	f.t.Helper()
	if f.token != "" && r.Header.Get("Authorization") != "Bearer "+f.token {
		http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
		return
	}
	var req struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		f.t.Fatalf("decode request: %v", err)
	}
	var result any
	switch req.Method {
	case "initialize":
		f.mu.Lock()
		f.initialized++
		f.mu.Unlock()
		result = map[string]any{
			"protocolVersion": ProtocolVersion,
			"serverInfo":      map[string]any{"name": "soulbeet", "version": "test"},
		}
	case "notifications/initialized":
		w.WriteHeader(http.StatusAccepted)
		return
	case "tools/list":
		result = map[string]any{"tools": []map[string]any{{
			"name":        "search_library",
			"description": "Search the library",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{"query": map[string]any{"type": "string"}}},
			"annotations": map[string]any{"readOnlyHint": true},
		}}}
	case "tools/call":
		var params struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil {
			f.t.Fatalf("decode call params: %v", err)
		}
		f.mu.Lock()
		f.calls = append(f.calls, params.Name)
		f.seenArgs = append(f.seenArgs, string(params.Arguments))
		f.mu.Unlock()
		if params.Name == "explode" {
			resp := map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"error":   map[string]any{"code": -32602, "message": "bad tool"},
			}
			f.write(w, resp, false)
			return
		}
		result = map[string]any{
			"content": []map[string]any{{"type": "text", "text": `{"ok":true,"songs":[{"id":"1","title":"Once in a Lifetime"}]}`}},
			"isError": false,
		}
	default:
		f.t.Fatalf("unexpected method %q", req.Method)
	}
	resp := map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result}
	f.write(w, resp, f.stream)
}

func (f *fakeServer) write(w http.ResponseWriter, payload any, stream bool) {
	raw, err := json.Marshal(payload)
	if err != nil {
		f.t.Fatalf("marshal response: %v", err)
	}
	if !stream {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(raw)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	// One unrelated progress notification first: the client must skip events
	// without a result instead of returning them.
	fmt.Fprintf(w, "event: message\ndata: %s\n\n", `{"jsonrpc":"2.0","method":"notifications/progress","params":{"progress":50}}`)
	fmt.Fprintf(w, "event: message\ndata: %s\n\n", raw)
}

func startFake(t *testing.T, token string, stream bool) (*fakeServer, *httptest.Server) {
	t.Helper()
	fake := &fakeServer{t: t, token: token, stream: stream}
	server := httptest.NewServer(http.HandlerFunc(fake.handler))
	t.Cleanup(server.Close)
	return fake, server
}

func TestClientJSONHandshakeListAndCall(t *testing.T) {
	fake, server := startFake(t, "", false)
	client := NewClient(server.URL, server.Client())

	info, err := client.Info(context.Background(), "")
	if err != nil {
		t.Fatalf("Info: %v", err)
	}
	if info.Name != "soulbeet" || info.ProtocolVersion != ProtocolVersion {
		t.Fatalf("info = %+v", info)
	}
	tools, err := client.ListTools(context.Background(), "")
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	if len(tools) != 1 || tools[0].Name != "search_library" || !tools[0].ReadOnly {
		t.Fatalf("tools = %+v", tools)
	}
	result, err := client.Call(context.Background(), "", "search_library", json.RawMessage(`{"query":"talking heads"}`))
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	if result.IsError || !strings.Contains(string(result.Document), "Once in a Lifetime") {
		t.Fatalf("result = %+v", result)
	}
	if fake.initialized != 1 {
		t.Fatalf("initialize called %d times, want 1 (cached)", fake.initialized)
	}
	if got := fake.seenArgs[0]; got != `{"query":"talking heads"}` {
		t.Fatalf("arguments = %s", got)
	}
}

func TestClientParsesSSE(t *testing.T) {
	_, server := startFake(t, "", true)
	client := NewClient(server.URL, server.Client())
	result, err := client.Call(context.Background(), "", "search_library", json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("Call over SSE: %v", err)
	}
	if !strings.Contains(string(result.Document), "songs") {
		t.Fatalf("document = %s", result.Document)
	}
}

func TestClientPropagatesRPCError(t *testing.T) {
	_, server := startFake(t, "", false)
	client := NewClient(server.URL, server.Client())
	_, err := client.Call(context.Background(), "", "explode", json.RawMessage(`{}`))
	var rpc *RPCError
	if !errors.As(err, &rpc) || rpc.Code != -32602 {
		t.Fatalf("err = %v, want RPCError -32602", err)
	}
}

func TestClientUnauthorizedIsRecognized(t *testing.T) {
	_, server := startFake(t, "good", false)
	client := NewClient(server.URL, server.Client())
	_, err := client.Call(context.Background(), "bad", "search_library", json.RawMessage(`{}`))
	if !IsUnauthorized(err) {
		t.Fatalf("err = %v, want IsUnauthorized", err)
	}
}

func TestDiscoveryAndRegistration(t *testing.T) {
	var registered bool
	mux := http.NewServeMux()
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	mux.HandleFunc("/.well-known/oauth-protected-resource/mcp", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"resource":"` + server.URL + `/mcp","authorization_servers":["` + server.URL + `"],"scopes_supported":["soulful"]}`))
	})
	mux.HandleFunc("/.well-known/oauth-authorization-server", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"issuer":"` + server.URL + `","authorization_endpoint":"` + server.URL + `/oauth/authorize","token_endpoint":"` + server.URL + `/oauth/token","registration_endpoint":"` + server.URL + `/oauth/register","revocation_endpoint":"` + server.URL + `/oauth/revoke","code_challenge_methods_supported":["S256"]}`))
	})
	mux.HandleFunc("/oauth/register", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("register content type = %q", r.Header.Get("Content-Type"))
		}
		registered = true
		_, _ = w.Write([]byte(`{"client_id":"dcr_123"}`))
	})

	meta, err := Discover(context.Background(), server.Client(), server.URL+"/mcp")
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if meta.AuthorizationEndpoint != server.URL+"/oauth/authorize" || meta.Resource != server.URL+"/mcp" {
		t.Fatalf("metadata = %+v", meta)
	}
	clientID, err := Register(context.Background(), server.Client(), meta.RegistrationEndpoint, "https://flo.home/api/mcp/oauth/callback")
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	if clientID != "dcr_123" || !registered {
		t.Fatalf("client id = %q registered=%v", clientID, registered)
	}
	verifier, err := NewVerifier()
	if err != nil {
		t.Fatalf("NewVerifier: %v", err)
	}
	authorizeURL, err := AuthorizeURL(meta, clientID, "https://flo.home/api/mcp/oauth/callback", "state123", verifier, meta.Resource)
	if err != nil {
		t.Fatalf("AuthorizeURL: %v", err)
	}
	for _, want := range []string{"code_challenge_method=S256", "resource=", "state=state123", "client_id=dcr_123"} {
		if !strings.Contains(authorizeURL, want) {
			t.Fatalf("authorize URL %q missing %q", authorizeURL, want)
		}
	}
}

func TestExchangeSendsPKCEAndResource(t *testing.T) {
	var form map[string][]string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Fatalf("parse form: %v", err)
		}
		form = r.PostForm
		_, _ = w.Write([]byte(`{"access_token":"at","refresh_token":"rt","expires_in":3600,"scope":"soulful"}`))
	}))
	t.Cleanup(server.Close)

	token, err := Exchange(context.Background(), server.Client(), Metadata{TokenEndpoint: server.URL}, "dcr_1", "code1", "verifier1", "https://flo.home/cb", "https://music.home/mcp")
	if err != nil {
		t.Fatalf("Exchange: %v", err)
	}
	if token.AccessToken != "at" || token.RefreshToken != "rt" {
		t.Fatalf("token = %+v", token)
	}
	if form["resource"][0] != "https://music.home/mcp" || form["code_verifier"][0] != "verifier1" {
		t.Fatalf("form = %v", form)
	}
}
