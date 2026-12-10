package mcp_test

import (
	"bytes"
	"context"
	"errors"
	"net/url"
	"path/filepath"
	"testing"
	"time"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/mcp"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
)

var testDataKey = bytes.Repeat([]byte{0x42}, 32)

func openMCPStore(t *testing.T) *store.Store {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "mcp.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	repo := store.New(db)
	for _, id := range []string{"u_owner", "u_wife"} {
		if err := repo.CreateUser(context.Background(), store.User{
			ID: id, DisplayName: id, Role: "owner", PINHash: "unused",
		}); err != nil {
			t.Fatalf("create user %s: %v", id, err)
		}
	}
	return repo
}

const testRedirect = "http://127.0.0.1:9765/api/mcp/oauth/callback"

// startFlight begins a consent flight and teaches the fake server the PKCE
// challenge it must verify on the token exchange.
func startFlight(t *testing.T, f *fakeMusicServer, svc *mcp.Service) string {
	t.Helper()
	authorize, err := svc.StartConnect(context.Background(), "u_owner", testRedirect)
	if err != nil {
		t.Fatalf("start connect: %v", err)
	}
	parsed, err := url.Parse(authorize)
	if err != nil {
		t.Fatalf("parse authorize url: %v", err)
	}
	state := parsed.Query().Get("state")
	if state == "" || parsed.Query().Get("code_challenge") == "" {
		t.Fatalf("authorize url carries no state or challenge: %s", authorize)
	}
	f.mu.Lock()
	f.expectedChal = parsed.Query().Get("code_challenge")
	f.expectedCode = "the-code"
	f.mu.Unlock()
	return state
}

// linkOwner drives the whole consent flight and leaves the owner connected.
func linkOwner(t *testing.T, f *fakeMusicServer, svc *mcp.Service) {
	t.Helper()
	state := startFlight(t, f, svc)
	userID, err := svc.FinishConnect(context.Background(), state, "the-code")
	if err != nil {
		t.Fatalf("finish connect: %v", err)
	}
	if userID != "u_owner" {
		t.Fatalf("callback user = %q; want u_owner", userID)
	}
}

func TestServiceLinksOwnerAndCallsTools(t *testing.T) {
	f := newFakeMusicServer(t)
	repo := openMCPStore(t)
	svc, err := mcp.NewService(f.endpoint(), repo, testDataKey)
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	if !svc.Enabled() {
		t.Fatal("configured service reports disabled")
	}
	ctx := context.Background()

	status, err := svc.Status(ctx, "u_owner")
	if err != nil {
		t.Fatalf("status before link: %v", err)
	}
	if status.Connected || !status.Configured {
		t.Fatalf("status before link = %+v; want configured and not connected", status)
	}
	if _, err := svc.Call(ctx, "u_owner", "get_status", nil); !errors.Is(err, mcp.ErrNotConnected) {
		t.Fatalf("call before link error = %v; want ErrNotConnected", err)
	}

	linkOwner(t, f, svc)

	grant, err := repo.MCPGrant(ctx, "u_owner")
	if err != nil {
		t.Fatalf("read stored grant: %v", err)
	}
	if grant.ClientID != "dcr_test" || grant.ServerURL != f.endpoint() {
		t.Fatalf("grant = %q/%q; want dcr_test and the endpoint", grant.ClientID, grant.ServerURL)
	}
	if bytes.Contains(grant.AccessToken, []byte("access-1")) || bytes.Contains(grant.RefreshToken, []byte("refresh-1")) {
		t.Fatal("grant tokens are stored in plaintext")
	}
	if plain, err := svc.Vault.Open(grant.AccessToken); err != nil || plain != "access-1" {
		t.Fatalf("sealed access token = %q, %v; want access-1", plain, err)
	}
	if plain, err := svc.Vault.Open(grant.RefreshToken); err != nil || plain != "refresh-1" {
		t.Fatalf("sealed refresh token = %q, %v; want refresh-1", plain, err)
	}

	status, err = svc.Status(ctx, "u_owner")
	if err != nil {
		t.Fatalf("status after link: %v", err)
	}
	if !status.Connected || status.Scope != "soulful offline_access" {
		t.Fatalf("status after link = %+v; want connected with the scopes", status)
	}

	doc, err := svc.Call(ctx, "u_owner", "get_status", nil)
	if err != nil {
		t.Fatalf("call get_status: %v", err)
	}
	if string(doc) != `{"ok":true,"tool":"get_status"}` {
		t.Fatalf("tool document = %s; want the server document", doc)
	}
	f.mu.Lock()
	lastToken := f.lastToken
	f.mu.Unlock()
	if lastToken != "access-1" {
		t.Fatalf("mcp bearer = %q; want access-1", lastToken)
	}
	if _, err := svc.Call(ctx, "u_wife", "get_status", nil); !errors.Is(err, mcp.ErrNotConnected) {
		t.Fatalf("wife call error = %v; want ErrNotConnected", err)
	}
}

func TestServiceCallbackIsSingleUse(t *testing.T) {
	f := newFakeMusicServer(t)
	repo := openMCPStore(t)
	svc, err := mcp.NewService(f.endpoint(), repo, testDataKey)
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	state := startFlight(t, f, svc)

	if _, err := svc.FinishConnect(context.Background(), state, "wrong"); err == nil {
		t.Fatal("finish connect accepted an unknown code")
	}
	// The failed exchange consumed the flight: a second callback, even with
	// the right code, must not mint a grant.
	if _, err := svc.FinishConnect(context.Background(), state, "the-code"); err == nil {
		t.Fatal("replayed callback minted a grant")
	}
	if _, err := repo.MCPGrant(context.Background(), "u_owner"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("grant after replayed callback = %v; want ErrNotFound", err)
	}
}

func TestServiceRefreshesAnExpiringToken(t *testing.T) {
	f := newFakeMusicServer(t)
	repo := openMCPStore(t)
	svc, err := mcp.NewService(f.endpoint(), repo, testDataKey)
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	linkOwner(t, f, svc)
	ctx := context.Background()

	// Move the service clock past the one-hour access token.
	svc.Now = func() time.Time { return time.Now().UTC().Add(2 * time.Hour) }
	if _, err := svc.Call(ctx, "u_owner", "get_status", nil); err != nil {
		t.Fatalf("call with expiring token: %v", err)
	}
	forms := f.formSnapshot()
	if len(forms) != 2 {
		t.Fatalf("token requests = %d; want the exchange plus one refresh", len(forms))
	}
	if forms[1].Get("grant_type") != "refresh_token" || forms[1].Get("refresh_token") != "refresh-1" {
		t.Fatalf("refresh form = %v; want the stored refresh token", forms[1])
	}
	grant, err := repo.MCPGrant(ctx, "u_owner")
	if err != nil {
		t.Fatalf("read refreshed grant: %v", err)
	}
	if plain, _ := svc.Vault.Open(grant.AccessToken); plain != "access-2" {
		t.Fatalf("stored access token = %q; want access-2", plain)
	}
	if plain, _ := svc.Vault.Open(grant.RefreshToken); plain != "refresh-2" {
		t.Fatalf("stored refresh token = %q; want the rotated refresh-2", plain)
	}
}

func TestServiceRetriesOnceWhenTheServerRejectsTheToken(t *testing.T) {
	f := newFakeMusicServer(t)
	repo := openMCPStore(t)
	svc, err := mcp.NewService(f.endpoint(), repo, testDataKey)
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	linkOwner(t, f, svc)
	ctx := context.Background()

	f.mu.Lock()
	f.rejectNext = 1
	f.mu.Unlock()
	if _, err := svc.Call(ctx, "u_owner", "get_status", nil); err != nil {
		t.Fatalf("call with a token the server rejects: %v", err)
	}
	forms := f.formSnapshot()
	if len(forms) != 2 || forms[1].Get("grant_type") != "refresh_token" {
		t.Fatalf("token forms = %v; want one refresh after the 401", forms)
	}
	f.mu.Lock()
	calls := f.toolCalls
	f.mu.Unlock()
	if calls != 1 {
		t.Fatalf("tool calls = %d; want one successful retry", calls)
	}
	// The refreshed token and the negotiated version are now reused, so a
	// second call must not hit the token endpoint again.
	if _, err := svc.Call(ctx, "u_owner", "get_status", nil); err != nil {
		t.Fatalf("second call: %v", err)
	}
	if forms := f.formSnapshot(); len(forms) != 2 {
		t.Fatalf("token requests after second call = %d; want 2", len(forms))
	}
}

func TestServiceMarksGrantForReconnectWhenRefreshIsRefused(t *testing.T) {
	f := newFakeMusicServer(t)
	repo := openMCPStore(t)
	svc, err := mcp.NewService(f.endpoint(), repo, testDataKey)
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	linkOwner(t, f, svc)
	ctx := context.Background()

	f.mu.Lock()
	f.refreshFails = true
	f.mu.Unlock()
	svc.Now = func() time.Time { return time.Now().UTC().Add(2 * time.Hour) }
	if _, err := svc.Call(ctx, "u_owner", "get_status", nil); !errors.Is(err, mcp.ErrUnusable) {
		t.Fatalf("call with a refused refresh = %v; want ErrUnusable", err)
	}
	status, err := svc.Status(ctx, "u_owner")
	if err != nil {
		t.Fatalf("status after refused refresh: %v", err)
	}
	if !status.NeedsAuth || status.LastError != mcp.ReconnectRequired {
		t.Fatalf("status after refused refresh = %+v; want needsAuth", status)
	}
}

func TestServiceDisconnectRevokesAndDeletes(t *testing.T) {
	f := newFakeMusicServer(t)
	repo := openMCPStore(t)
	svc, err := mcp.NewService(f.endpoint(), repo, testDataKey)
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	linkOwner(t, f, svc)
	ctx := context.Background()

	if err := svc.Disconnect(ctx, "u_owner"); err != nil {
		t.Fatalf("disconnect: %v", err)
	}
	f.mu.Lock()
	revocations := append([]url.Values(nil), f.revocations...)
	f.mu.Unlock()
	if len(revocations) != 1 || revocations[0].Get("token") != "refresh-1" {
		t.Fatalf("revocations = %v; want the refresh token", revocations)
	}
	if _, err := repo.MCPGrant(ctx, "u_owner"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("grant after disconnect = %v; want ErrNotFound", err)
	}
	if err := svc.Disconnect(ctx, "u_owner"); err != nil {
		t.Fatalf("repeated disconnect = %v; want nil", err)
	}
}

func TestServiceDisabledWithoutAnEndpoint(t *testing.T) {
	svc, err := mcp.NewService("", nil, nil)
	if err != nil {
		t.Fatalf("new disabled service: %v", err)
	}
	if svc.Enabled() {
		t.Fatal("service without an endpoint reports enabled")
	}
	ctx := context.Background()
	if _, err := svc.StartConnect(ctx, "u_owner", testRedirect); !errors.Is(err, mcp.ErrDisabled) {
		t.Fatalf("start connect error = %v; want ErrDisabled", err)
	}
	if _, err := svc.Call(ctx, "u_owner", "get_status", nil); !errors.Is(err, mcp.ErrDisabled) {
		t.Fatalf("call error = %v; want ErrDisabled", err)
	}
	status, err := svc.Status(ctx, "u_owner")
	if err != nil {
		t.Fatalf("disabled status: %v", err)
	}
	if status.Configured || status.Connected {
		t.Fatalf("disabled status = %+v; want neither configured nor connected", status)
	}
	if _, err := mcp.NewService("https://music.home/mcp", nil, testDataKey); err == nil {
		t.Fatal("configured service accepted a nil store")
	}
	if _, err := mcp.NewService("https://music.home/mcp", openMCPStore(t), []byte("short")); err == nil {
		t.Fatal("configured service accepted a short data key")
	}
}
