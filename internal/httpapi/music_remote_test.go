package httpapi_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/conversation"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/httpapi"
	musiclib "github.com/xarop-pa-toss/flo-ai-assistant/internal/music"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/music/navidrome"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/testutil"
)

func TestMusicRemoteStreamsAfterTokenCheck(t *testing.T) {
	var sawAuth bool
	sub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/stream.view" || r.URL.Query().Get("id") != "s1" {
			t.Errorf("unexpected stream request: %s", r.URL)
		}
		if r.URL.Query().Get("u") == "" || r.URL.Query().Get("t") == "" || r.URL.Query().Get("s") == "" {
			t.Errorf("missing subsonic auth params: %s", r.URL.RawQuery)
		}
		sawAuth = true
		w.Header().Set("Content-Type", "audio/mpeg")
		w.Header().Set("Accept-Ranges", "bytes")
		_, _ = w.Write([]byte("ID3audio"))
	}))
	defer sub.Close()

	cfg := testutil.TestConfig(t.TempDir())
	cfg.DBPath = filepath.Join(t.TempDir(), "flo-remote.sqlite")
	cfg.AuthTTL = time.Hour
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
	client := &navidrome.Client{BaseURL: sub.URL, User: "flo", Password: "pw"}
	router := httpapi.NewRouterWithDeps(cfg, httpapi.RouterDeps{
		Store:         repo,
		Conversations: conversation.New(repo),
		ChatClient:    &testutil.FakeChatClient{Reply: "ok"},
		Navidrome:     client,
	})

	login := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/auth/pin", strings.NewReader(`{"userId":"u_owner","pin":"4821","deviceId":"desk","mode":"dialogue"}`))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(login, req)
	if login.Code != http.StatusOK {
		t.Fatalf("login = %d: %s", login.Code, login.Body.String())
	}
	cookie := findCookie(t, login, httpapi.SessionCookieName)

	key := musiclib.TrackTokenKey(cfg.DataKey)
	token, err := musiclib.SignTrackToken(key, "s1", "u_owner", "desk", time.Now().Add(time.Minute))
	if err != nil {
		t.Fatalf("sign token: %v", err)
	}
	play := func(token, device string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/music/remote/s1?t="+token, nil)
		req.AddCookie(cookie)
		req.Header.Set(httpapi.DeviceHeader, device)
		router.ServeHTTP(rec, req)
		return rec
	}

	rec := play(token, "desk")
	if rec.Code != http.StatusOK || rec.Body.String() != "ID3audio" {
		t.Fatalf("stream = %d body=%q", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Content-Type") != "audio/mpeg" {
		t.Fatalf("content type = %q", rec.Header().Get("Content-Type"))
	}
	if !sawAuth {
		t.Fatal("upstream never saw subsonic credentials")
	}

	foreign, err := musiclib.SignTrackToken(key, "s1", "u_wife", "desk", time.Now().Add(time.Minute))
	if err != nil {
		t.Fatalf("sign foreign token: %v", err)
	}
	if rec := play(foreign, "desk"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("foreign user = %d", rec.Code)
	}
	other, err := musiclib.SignTrackToken(key, "s2", "u_owner", "desk", time.Now().Add(time.Minute))
	if err != nil {
		t.Fatalf("sign other token: %v", err)
	}
	if rec := play(other, "desk"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong track = %d", rec.Code)
	}
	expired, err := musiclib.SignTrackToken(key, "s1", "u_owner", "desk", time.Now().Add(-time.Minute))
	if err != nil {
		t.Fatalf("sign expired token: %v", err)
	}
	if rec := play(expired, "desk"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expired token = %d", rec.Code)
	}
}
