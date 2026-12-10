package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
)

func testStore(t *testing.T) (*store.Store, string) {
	t.Helper()
	db, err := store.Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	st := store.New(db)
	userID := "u1"
	if err := st.CreateUser(context.Background(), store.User{
		ID: userID, DisplayName: "Owner", Role: "owner", PINHash: "hash",
	}); err != nil {
		t.Fatalf("create user: %v", err)
	}
	return st, userID
}

func testManager(t *testing.T, st *store.Store, mcpURL, tokenURL string) *Manager {
	t.Helper()
	key := bytes.Repeat([]byte{7}, auth.DataKeyLength)
	m := NewManager(st, key, map[string]string{"soulbeet": mcpURL})
	m.HTTP = &http.Client{Timeout: 5 * time.Second}
	m.Now = func() time.Time { return time.Now() }
	return m
}

func tokenServer(t *testing.T, access, refresh string, invalid bool) (*httptest.Server, *int32) {
	t.Helper()
	var refreshes int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Errorf("parse form: %v", err)
		}
		if r.PostForm.Get("grant_type") != "refresh_token" {
			t.Errorf("grant_type = %q", r.PostForm.Get("grant_type"))
		}
		atomic.AddInt32(&refreshes, 1)
		if invalid {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"rotated"}`))
			return
		}
		_, _ = w.Write([]byte(`{"access_token":"` + access + `","refresh_token":"` + refresh + `","expires_in":3600,"scope":"soulful"}`))
	}))
	t.Cleanup(server.Close)
	return server, &refreshes
}

func seedGrant(t *testing.T, m *Manager, st *store.Store, userID, access, refresh, tokenURL string, expires time.Time) {
	t.Helper()
	if err := m.StoreGrant(context.Background(), "soulbeet", userID, "dcr_1", "https://flo.home/api/mcp/oauth/callback", "soulful offline_access", "https://music.home/mcp", tokenURL, Token{
		AccessToken:  access,
		RefreshToken: refresh,
		ExpiresIn:    3600,
	}); err != nil {
		t.Fatalf("store grant: %v", err)
	}
	grant, err := st.MCPGrant(context.Background(), "soulbeet", userID)
	if err != nil {
		t.Fatalf("load grant: %v", err)
	}
	grant.ExpiresAt = expires
	if err := st.SaveMCPGrant(context.Background(), grant); err != nil {
		t.Fatalf("expire grant: %v", err)
	}
}

func TestManagerPersistsTokensEncrypted(t *testing.T) {
	st, userID := testStore(t)
	m := testManager(t, st, "https://music.home/mcp", "")
	seedGrant(t, m, st, userID, "access1", "refresh1", "https://music.home/oauth/token", time.Now().Add(time.Hour))

	grant, err := st.MCPGrant(context.Background(), "soulbeet", userID)
	if err != nil {
		t.Fatalf("grant: %v", err)
	}
	if bytes.Contains(grant.AccessToken, []byte("access1")) || bytes.Contains(grant.RefreshToken, []byte("refresh1")) {
		t.Fatal("tokens are stored in plaintext")
	}
	if grant.NeedsAuth {
		t.Fatal("grant marked for reauth without a failure")
	}
}

func TestManagerRefreshRotatesAndPersists(t *testing.T) {
	st, userID := testStore(t)
	_, server := startFake(t, "access2", false)
	tokenSrv, refreshes := tokenServer(t, "access2", "refresh2", false)
	m := testManager(t, st, server.URL, tokenSrv.URL)
	seedGrant(t, m, st, userID, "access1", "refresh1", tokenSrv.URL, time.Now().Add(-time.Minute))

	result, err := m.Call(context.Background(), "soulbeet", userID, "search_library", json.RawMessage(`{"query":"x"}`))
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	if result.IsError {
		t.Fatalf("result error: %+v", result)
	}
	if atomic.LoadInt32(refreshes) != 1 {
		t.Fatalf("refreshes = %d, want 1", atomic.LoadInt32(refreshes))
	}
	grant, err := st.MCPGrant(context.Background(), "soulbeet", userID)
	if err != nil {
		t.Fatalf("grant: %v", err)
	}
	refresh, err := m.decrypt(grant.RefreshToken, "refresh token")
	if err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	if refresh != "refresh2" {
		t.Fatalf("refresh token = %q, want the rotated one", refresh)
	}
}

func TestManagerInvalidGrantRequiresReauth(t *testing.T) {
	st, userID := testStore(t)
	_, server := startFake(t, "access2", false)
	tokenSrv, _ := tokenServer(t, "access2", "refresh2", true)
	m := testManager(t, st, server.URL, tokenSrv.URL)
	seedGrant(t, m, st, userID, "access1", "refresh1", tokenSrv.URL, time.Now().Add(-time.Minute))

	if _, err := m.Token(context.Background(), "soulbeet", userID); !errors.Is(err, ErrReauthRequired) {
		t.Fatalf("Token err = %v, want ErrReauthRequired", err)
	}
	grant, err := st.MCPGrant(context.Background(), "soulbeet", userID)
	if err != nil {
		t.Fatalf("grant: %v", err)
	}
	if !grant.NeedsAuth {
		t.Fatal("grant was not marked needs_auth")
	}
}

func TestManagerRetriesOnceOnUnauthorized(t *testing.T) {
	st, userID := testStore(t)
	fake, server := startFake(t, "access2", false)
	tokenSrv, refreshes := tokenServer(t, "access2", "refresh2", false)
	m := testManager(t, st, server.URL, tokenSrv.URL)
	// The stored access token is not expired, but the server already rejects it
	// (revoked or restarted): the call must refresh once and succeed.
	seedGrant(t, m, st, userID, "access1", "refresh1", tokenSrv.URL, time.Now().Add(time.Hour))

	if _, err := m.Call(context.Background(), "soulbeet", userID, "search_library", json.RawMessage(`{}`)); err != nil {
		t.Fatalf("Call: %v", err)
	}
	if atomic.LoadInt32(refreshes) != 1 {
		t.Fatalf("refreshes = %d, want 1", atomic.LoadInt32(refreshes))
	}
	fake.mu.Lock()
	calls := len(fake.calls)
	fake.mu.Unlock()
	if calls != 1 {
		t.Fatalf("server accepted %d calls, want 1 after the retry", calls)
	}
}

func TestManagerNoGrantAndDisconnect(t *testing.T) {
	st, userID := testStore(t)
	m := testManager(t, st, "https://music.home/mcp", "")

	if _, err := m.Token(context.Background(), "soulbeet", userID); !errors.Is(err, ErrNoGrant) {
		t.Fatalf("Token err = %v, want ErrNoGrant", err)
	}
	seedGrant(t, m, st, userID, "a", "r", "https://music.home/oauth/token", time.Now().Add(time.Hour))
	if err := m.Disconnect(context.Background(), "soulbeet", userID); err != nil {
		t.Fatalf("Disconnect: %v", err)
	}
	if _, err := m.Token(context.Background(), "soulbeet", userID); !errors.Is(err, ErrNoGrant) {
		t.Fatalf("Token after disconnect = %v, want ErrNoGrant", err)
	}
}

func TestManagerRejectsUnconfiguredServer(t *testing.T) {
	st, userID := testStore(t)
	m := NewManager(st, bytes.Repeat([]byte{1}, 32), map[string]string{})
	if _, err := m.Call(context.Background(), "nope", userID, "x", json.RawMessage(`{}`)); err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Fatalf("err = %v", err)
	}
}
