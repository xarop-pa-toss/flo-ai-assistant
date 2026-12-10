package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/config"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/httpapi"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/mcp"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/testutil"
)

// fakeMusicOAuth is the smallest music server the consent flight needs:
// discovery, registration, and one token exchange.
type fakeMusicOAuth struct {
	server *httptest.Server
}

func newFakeMusicOAuth(t *testing.T) *fakeMusicOAuth {
	t.Helper()
	f := &fakeMusicOAuth{}
	mux := http.NewServeMux()
	base := func() string { return f.server.URL }
	mux.HandleFunc("/.well-known/oauth-protected-resource/mcp", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"resource":              base() + "/mcp",
			"authorization_servers": []string{base()},
			"scopes_supported":      []string{"soulful", "offline_access"},
		})
	})
	mux.HandleFunc("/.well-known/oauth-authorization-server", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"issuer":                                base(),
			"authorization_endpoint":                base() + "/oauth/authorize",
			"token_endpoint":                        base() + "/oauth/token",
			"registration_endpoint":                 base() + "/oauth/register",
			"revocation_endpoint":                   base() + "/oauth/revoke",
			"code_challenge_methods_supported":      []string{"S256"},
			"token_endpoint_auth_methods_supported": []string{"none"},
		})
	})
	mux.HandleFunc("/oauth/register", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusCreated, map[string]any{"client_id": "dcr_test"})
	})
	mux.HandleFunc("/oauth/token", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"access_token":  "access-1",
			"refresh_token": "refresh-1",
			"token_type":    "Bearer",
			"expires_in":    3600,
			"scope":         "soulful offline_access",
		})
	})
	mux.HandleFunc("/oauth/revoke", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	return f
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func withSoulbeet(t *testing.T, env *authTestEnv, endpoint string) *mcp.Service {
	t.Helper()
	// The tests dial the fake over http on a non-loopback host, so the public
	// callback must look like the Caddy-fronted https origin.
	env.cfg.SecureCookies = true
	// testutil.TestConfig leaves the elevation TTL zero, which would make the
	// elevation gate reject every session.
	env.cfg.AdminElevationTTL = config.DefaultAdminElevationTTL
	svc, err := mcp.NewService(endpoint, env.store, env.cfg.DataKey)
	if err != nil {
		t.Fatalf("new soulbeet service: %v", err)
	}
	rebuildRouter(env, svc)
	return svc
}

// rebuildRouter assembles the routes again after a test changed the config or
// supplied the MCP dependency. Handlers capture their settings at build time.
func rebuildRouter(env *authTestEnv, svc *mcp.Service) {
	env.router = httpapi.NewRouterWithDeps(env.cfg, httpapi.RouterDeps{
		Store:         env.store,
		Conversations: env.conv,
		ChatClient:    &testutil.FakeChatClient{Reply: "ok"},
		Soulbeet:      svc,
	})
}

// elevateOwner marks the sandbox session as freshly PIN-verified, which is what
// the MCP connect/disconnect routes require.
func elevateOwner(t *testing.T, env *authTestEnv, cookie *http.Cookie) {
	t.Helper()
	if err := env.store.SetSessionElevatedAt(context.Background(), cookie.Value, time.Now()); err != nil {
		t.Fatalf("elevate session: %v", err)
	}
}

func ownerCookie(t *testing.T, env *authTestEnv) (*http.Cookie, sessionBody) {
	t.Helper()
	cookie, body := env.login("u_owner", "4821", "dev_owner", "dialogue")
	elevateOwner(t, env, cookie)
	return cookie, body
}

type mcpStatusBody struct {
	MCP mcp.Status `json:"mcp"`
}

func decodeMCPStatus(t *testing.T, rec *httptest.ResponseRecorder) mcp.Status {
	t.Helper()
	var body mcpStatusBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode status: %v (body %s)", err, rec.Body.String())
	}
	return body.MCP
}

func TestMCPStatusRequiresAnOwnerSession(t *testing.T) {
	t.Parallel()
	env := newAuthTestEnv(t)
	f := newFakeMusicOAuth(t)
	withSoulbeet(t, env, f.server.URL+"/mcp")

	if rec := env.request(http.MethodGet, "/api/mcp/status", nil, nil, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous status = %d; want 401", rec.Code)
	}
	cookie, _ := env.login("u_wife", "7392", "dev_wife", "dialogue")
	rec := env.request(http.MethodGet, "/api/mcp/status", nil, cookie, "dev_wife")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("wife status = %d; want 403", rec.Code)
	}
	if code := decodeAPIError(t, rec).Error.Code; code != "admin_forbidden" {
		t.Fatalf("wife status code = %q; want admin_forbidden", code)
	}
}

func TestMCPStatusHidesAnUnconfiguredIntegration(t *testing.T) {
	t.Parallel()
	env := newAuthTestEnv(t)
	cookie, _ := ownerCookie(t, env)
	rec := env.request(http.MethodGet, "/api/mcp/status", nil, cookie, "dev_owner")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; want 200", rec.Code)
	}
	status := decodeMCPStatus(t, rec)
	if status.Configured || status.Connected || status.NeedsAuth {
		t.Fatalf("status = %+v; want the zero value when unconfigured", status)
	}
}

func TestMCPStatusSeesTheConfiguredEndpoint(t *testing.T) {
	t.Parallel()
	env := newAuthTestEnv(t)
	env.cfg.SoulbeetMCPURL = "https://music.home/mcp"
	env.router = httpapi.NewRouterWithDeps(env.cfg, httpapi.RouterDeps{
		Store:         env.store,
		Conversations: env.conv,
		ChatClient:    &testutil.FakeChatClient{Reply: "ok"},
	})
	cookie, _ := ownerCookie(t, env)
	rec := env.request(http.MethodGet, "/api/mcp/status", nil, cookie, "dev_owner")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; want 200", rec.Code)
	}
	status := decodeMCPStatus(t, rec)
	if !status.Configured || status.Connected {
		t.Fatalf("status = %+v; want configured and not connected", status)
	}
}

func TestMCPConnectReturnsTheConsentURLWithThePublicCallback(t *testing.T) {
	t.Parallel()
	env := newAuthTestEnv(t)
	env.cfg.SecureCookies = true
	f := newFakeMusicOAuth(t)
	withSoulbeet(t, env, f.server.URL+"/mcp")
	cookie, _ := ownerCookie(t, env)

	rec := env.request(http.MethodPost, "/api/mcp/connect", nil, cookie, "dev_owner")
	if rec.Code != http.StatusOK {
		t.Fatalf("connect = %d (body %s); want 200", rec.Code, rec.Body.String())
	}
	var body struct {
		AuthorizationURL string `json:"authorizationUrl"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode connect: %v", err)
	}
	parsed, err := url.Parse(body.AuthorizationURL)
	if err != nil {
		t.Fatalf("parse authorization url: %v", err)
	}
	query := parsed.Query()
	redirect, err := url.Parse(query.Get("redirect_uri"))
	if err != nil {
		t.Fatalf("parse redirect_uri: %v", err)
	}
	if redirect.Scheme != "https" || redirect.Path != "/api/mcp/oauth/callback" {
		t.Fatalf("redirect_uri = %q; want the https Flo callback path", query.Get("redirect_uri"))
	}
	if query.Get("state") == "" || query.Get("code_challenge") == "" || query.Get("resource") != f.server.URL+"/mcp" {
		t.Fatalf("authorization query = %v; want state, challenge and resource", query)
	}
	if query.Get("response_type") != "code" || query.Get("code_challenge_method") != "S256" {
		t.Fatalf("authorization query = %v; want a PKCE code flow", query)
	}
}

func TestMCPConnectRefusesNonOwnersAndUnconfiguredDeployments(t *testing.T) {
	t.Parallel()
	env := newAuthTestEnv(t)
	env.cfg.AdminElevationTTL = config.DefaultAdminElevationTTL
	rebuildRouter(env, nil)
	cookie, _ := ownerCookie(t, env)
	rec := env.request(http.MethodPost, "/api/mcp/connect", nil, cookie, "dev_owner")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("disabled connect = %d; want 503", rec.Code)
	}
	if code := decodeAPIError(t, rec).Error.Code; code != "mcp_unavailable" {
		t.Fatalf("disabled connect code = %q; want mcp_disabled", code)
	}

	f := newFakeMusicOAuth(t)
	withSoulbeet(t, env, f.server.URL+"/mcp")
	wifeCookie, _ := env.login("u_wife", "7392", "dev_wife", "dialogue")
	if rec := env.request(http.MethodPost, "/api/mcp/connect", nil, wifeCookie, "dev_wife"); rec.Code != http.StatusForbidden {
		t.Fatalf("wife connect = %d; want 403", rec.Code)
	}
}

func TestMCPConnectReportsAnUnreachableMusicServer(t *testing.T) {
	t.Parallel()
	env := newAuthTestEnv(t)
	dead := httptest.NewServer(http.NotFoundHandler())
	endpoint := dead.URL + "/mcp"
	dead.Close()
	withSoulbeet(t, env, endpoint)
	cookie, _ := ownerCookie(t, env)
	rec := env.request(http.MethodPost, "/api/mcp/connect", nil, cookie, "dev_owner")
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("unreachable connect = %d; want 502", rec.Code)
	}
	if code := decodeAPIError(t, rec).Error.Code; code != "mcp_unreachable" {
		t.Fatalf("unreachable connect code = %q; want mcp_unreachable", code)
	}
}

func TestMCPCallbackCompletesTheLinkWithoutAFloSession(t *testing.T) {
	t.Parallel()
	env := newAuthTestEnv(t)
	f := newFakeMusicOAuth(t)
	withSoulbeet(t, env, f.server.URL+"/mcp")
	cookie, _ := ownerCookie(t, env)

	// Start the flight through the real route so the redirect URI matches.
	rec := env.request(http.MethodPost, "/api/mcp/connect", nil, cookie, "dev_owner")
	var started struct {
		AuthorizationURL string `json:"authorizationUrl"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &started); err != nil {
		t.Fatalf("decode connect: %v", err)
	}
	parsed, _ := url.Parse(started.AuthorizationURL)
	state := parsed.Query().Get("state")

	// The browser lands on the callback with no Flo cookie.
	callback := env.request(http.MethodGet, "/api/mcp/oauth/callback?state="+url.QueryEscape(state)+"&code=the-code", nil, nil, "")
	if callback.Code != http.StatusFound {
		t.Fatalf("callback = %d (body %s); want a redirect", callback.Code, callback.Body.String())
	}
	if location := callback.Header().Get("Location"); location != "/?mcp=connected" {
		t.Fatalf("callback location = %q; want /?mcp=connected", location)
	}

	grant, err := env.store.MCPGrant(context.Background(), "u_owner")
	if err != nil {
		t.Fatalf("grant: %v", err)
	}
	if grant.ServerURL != f.server.URL+"/mcp" || grant.ClientID != "dcr_test" {
		t.Fatalf("grant = %+v; want the registered client bound to the endpoint", grant)
	}
	if string(grant.AccessToken) == "access-1" {
		t.Fatal("the access token was stored in clear text")
	}
	status := decodeMCPStatus(t, env.request(http.MethodGet, "/api/mcp/status", nil, cookie, "dev_owner"))
	if !status.Connected || status.NeedsAuth {
		t.Fatalf("status = %+v; want a healthy connection", status)
	}
}

func TestMCPCallbackRejectsMissingAndUnknownState(t *testing.T) {
	t.Parallel()
	env := newAuthTestEnv(t)
	f := newFakeMusicOAuth(t)
	withSoulbeet(t, env, f.server.URL+"/mcp")

	incomplete := env.request(http.MethodGet, "/api/mcp/oauth/callback?state=abc", nil, nil, "")
	if incomplete.Code != http.StatusFound || incomplete.Header().Get("Location") != "/?mcp=error" {
		t.Fatalf("missing code = %d %q; want the error redirect", incomplete.Code, incomplete.Header().Get("Location"))
	}
	unknown := env.request(http.MethodGet, "/api/mcp/oauth/callback?state=not-a-flight&code=the-code", nil, nil, "")
	if unknown.Code != http.StatusFound || unknown.Header().Get("Location") != "/?mcp=error" {
		t.Fatalf("unknown state = %d %q; want the error redirect", unknown.Code, unknown.Header().Get("Location"))
	}
	if grant, err := env.store.MCPGrant(context.Background(), "u_owner"); err == nil {
		t.Fatalf("unexpected grant after a rejected callback: %+v", grant)
	}
}

func TestMCPCallbackRendersTheConsentCancellation(t *testing.T) {
	t.Parallel()
	env := newAuthTestEnv(t)
	f := newFakeMusicOAuth(t)
	withSoulbeet(t, env, f.server.URL+"/mcp")
	rec := env.request(http.MethodGet, "/api/mcp/oauth/callback?error=access_denied", nil, nil, "")
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/?mcp=error" {
		t.Fatalf("cancelled callback = %d %q; want the error redirect", rec.Code, rec.Header().Get("Location"))
	}
}

func TestMCPCallbackWithoutAnIntegrationExplainsItself(t *testing.T) {
	t.Parallel()
	env := newAuthTestEnv(t)
	rec := env.request(http.MethodGet, "/api/mcp/oauth/callback?state=x&code=y", nil, nil, "")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("disabled callback = %d; want 503", rec.Code)
	}
	if code := decodeAPIError(t, rec).Error.Code; code != "mcp_unavailable" {
		t.Fatalf("disabled callback code = %q; want mcp_unavailable", code)
	}
}

func TestMCPDisconnectDropsTheLink(t *testing.T) {
	t.Parallel()
	env := newAuthTestEnv(t)
	f := newFakeMusicOAuth(t)
	withSoulbeet(t, env, f.server.URL+"/mcp")
	cookie, _ := ownerCookie(t, env)

	started := env.request(http.MethodPost, "/api/mcp/connect", nil, cookie, "dev_owner")
	var body struct {
		AuthorizationURL string `json:"authorizationUrl"`
	}
	if err := json.Unmarshal(started.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode connect: %v", err)
	}
	parsed, _ := url.Parse(body.AuthorizationURL)
	state := parsed.Query().Get("state")
	if rec := env.request(http.MethodGet, "/api/mcp/oauth/callback?state="+url.QueryEscape(state)+"&code=the-code", nil, nil, ""); rec.Code != http.StatusFound {
		t.Fatalf("callback = %d; want the success redirect", rec.Code)
	}

	rec := env.request(http.MethodPost, "/api/mcp/disconnect", nil, cookie, "dev_owner")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("disconnect = %d; want 204", rec.Code)
	}
	status := decodeMCPStatus(t, env.request(http.MethodGet, "/api/mcp/status", nil, cookie, "dev_owner"))
	if status.Connected {
		t.Fatalf("status = %+v; want disconnected", status)
	}
	if rec := env.request(http.MethodPost, "/api/mcp/disconnect", nil, cookie, "dev_owner"); rec.Code != http.StatusNoContent {
		t.Fatalf("repeat disconnect = %d; want 204", rec.Code)
	}

	wifeCookie, _ := env.login("u_wife", "7392", "dev_wife", "dialogue")
	if rec := env.request(http.MethodPost, "/api/mcp/disconnect", nil, wifeCookie, "dev_wife"); rec.Code != http.StatusForbidden {
		t.Fatalf("wife disconnect = %d; want 403", rec.Code)
	}
}

func TestMCPConnectRequiresAFreshPIN(t *testing.T) {
	t.Parallel()
	env := newAuthTestEnv(t)
	f := newFakeMusicOAuth(t)
	env.cfg.AdminElevationTTL = config.DefaultAdminElevationTTL
	svc, err := mcp.NewService(f.server.URL+"/mcp", env.store, env.cfg.DataKey)
	if err != nil {
		t.Fatalf("new soulbeet service: %v", err)
	}
	rebuildRouter(env, svc)
	cookie, _ := env.login("u_owner", "4821", "dev_owner", "dialogue")

	rec := env.request(http.MethodPost, "/api/mcp/connect", nil, cookie, "dev_owner")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("unelevated connect = %d; want 403", rec.Code)
	}
	if code := decodeAPIError(t, rec).Error.Code; code != "elevation_required" {
		t.Fatalf("unelevated connect code = %q; want elevation_required", code)
	}
}
