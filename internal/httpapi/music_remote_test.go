package httpapi_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/httpapi"
	musiclib "github.com/xarop-pa-toss/flo-ai-assistant/internal/music"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/music/navidrome"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/testutil"
)

// newRemoteMusicTestEnv points the router at a fake Subsonic server and returns
// the router plus the signed remote track id the music.play tool would mint.
func newRemoteMusicTestEnv(t *testing.T, upstream http.Handler) *authTestEnv {
	t.Helper()
	env := newAuthTestEnv(t)
	server := httptest.NewServer(upstream)
	t.Cleanup(server.Close)
	client, err := navidrome.New(navidrome.Config{URL: server.URL, User: "owner", Password: "hunter2"})
	if err != nil {
		t.Fatalf("navidrome client: %v", err)
	}
	library := musiclib.NewIndex(t.TempDir())
	env.router = httpapi.NewRouterWithDeps(env.cfg, httpapi.RouterDeps{
		Store:         env.store,
		Conversations: env.conv,
		ChatClient:    &testutil.FakeChatClient{Reply: "ok"},
		MusicLibrary:  library,
		Navidrome:     client,
	})
	return env
}

func remoteMusicURL(t *testing.T, env *authTestEnv, songID, userID, deviceID string, expiry time.Time) string {
	t.Helper()
	trackID := musiclib.RemoteTrackID(songID)
	return "/api/music/remote/" + trackID + "?t=" + trackToken(t, env, trackID, userID, deviceID, expiry)
}

func TestRemoteTrackProxiesRanges(t *testing.T) {
	upstream := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/stream" || r.URL.Query().Get("id") != "s1" {
			t.Errorf("upstream request = %s?id=%s; want the song stream", r.URL.Path, r.URL.Query().Get("id"))
		}
		if got := r.Header.Get("Range"); got != "bytes=2-5" {
			t.Errorf("upstream Range = %q; want the forwarded range", got)
		}
		w.Header().Set("Content-Type", "audio/mpeg")
		w.Header().Set("Content-Range", "bytes 2-5/10")
		w.Header().Set("Accept-Ranges", "bytes")
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write([]byte("2345"))
	})
	env := newRemoteMusicTestEnv(t, upstream)
	cookie, _ := env.login("u_owner", "4821", "owner-device", "dialogue")

	path := remoteMusicURL(t, env, "s1", "u_owner", "owner-device", time.Now().Add(musiclib.TrackTokenTTL))
	rec := musicRequest(env, path, cookie, "", map[string]string{"Range": "bytes=2-5"})
	if rec.Code != http.StatusPartialContent {
		t.Fatalf("status = %d; want 206", rec.Code)
	}
	if body := rec.Body.String(); body != "2345" {
		t.Fatalf("body = %q; want the proxied bytes", body)
	}
	if got := rec.Header().Get("Content-Range"); got != "bytes 2-5/10" {
		t.Fatalf("Content-Range = %q; want the upstream range", got)
	}
	if got := rec.Header().Get("Accept-Ranges"); got != "bytes" {
		t.Fatalf("Accept-Ranges = %q; want bytes", got)
	}
	if got := rec.Header().Get("Cache-Control"); !strings.Contains(got, "private") || !strings.Contains(got, "no-store") {
		t.Fatalf("Cache-Control = %q; want a private, non-cacheable stream", got)
	}
}

func TestRemoteTrackRejectsBadProof(t *testing.T) {
	env := newRemoteMusicTestEnv(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("upstream was called without a valid token")
	}))
	cookie, _ := env.login("u_owner", "4821", "owner-device", "dialogue")
	token := trackToken(t, env, musiclib.RemoteTrackID("s1"), "u_owner", "owner-device", time.Now().Add(musiclib.TrackTokenTTL))

	cases := []struct {
		name   string
		url    string
		cookie *http.Cookie
	}{
		{"no token", "/api/music/remote/" + musiclib.RemoteTrackID("s1"), cookie},
		{"expired", remoteMusicURL(t, env, "s1", "u_owner", "owner-device", time.Now().Add(-time.Second)), cookie},
		{"wrong song", "/api/music/remote/" + musiclib.RemoteTrackID("s2") + "?t=" + token, cookie},
		{"no cookie", remoteMusicURL(t, env, "s1", "u_owner", "owner-device", time.Now().Add(musiclib.TrackTokenTTL)), nil},
	}
	for _, tc := range cases {
		rec := musicRequest(env, tc.url, tc.cookie, "", nil)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s: status = %d; want 401", tc.name, rec.Code)
		}
	}
}

func TestRemoteTrackRefusesLocalIDs(t *testing.T) {
	env := newRemoteMusicTestEnv(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("a local id reached the upstream")
	}))
	cookie, _ := env.login("u_owner", "4821", "owner-device", "dialogue")
	token := trackToken(t, env, "deadbeef", "u_owner", "owner-device", time.Now().Add(musiclib.TrackTokenTTL))

	rec := musicRequest(env, "/api/music/remote/deadbeef?t="+token, cookie, "", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d; want 404", rec.Code)
	}
	if code := decodeAPIError(t, rec).Error.Code; code != "not_found" {
		t.Fatalf("error code = %q; want not_found", code)
	}
}

func TestRemoteTrackMapsUpstreamFailures(t *testing.T) {
	cases := []struct {
		name   string
		status int
	}{
		{"server error", http.StatusInternalServerError},
		{"redirect is not followed", http.StatusFound},
	}
	for _, tc := range cases {
		env := newRemoteMusicTestEnv(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(tc.status)
		}))
		cookie, _ := env.login("u_owner", "4821", "owner-device", "dialogue")
		path := remoteMusicURL(t, env, "s1", "u_owner", "owner-device", time.Now().Add(musiclib.TrackTokenTTL))

		rec := musicRequest(env, path, cookie, "", nil)
		if rec.Code != http.StatusBadGateway {
			t.Fatalf("%s: status = %d; want 502", tc.name, rec.Code)
		}
		if code := decodeAPIError(t, rec).Error.Code; code != "upstream_error" {
			t.Fatalf("%s: error code = %q; want upstream_error", tc.name, code)
		}
	}
}

func TestMusicSourcesFlagTheRemoteLibrary(t *testing.T) {
	env := newRemoteMusicTestEnv(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	cookie, _ := env.login("u_owner", "4821", "owner-device", "dialogue")

	rec := musicRequest(env, "/api/music/sources", cookie, "owner-device", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; want 200", rec.Code)
	}
	var body struct {
		Remote *struct {
			ID    string `json:"id"`
			Label string `json:"label"`
		} `json:"remote"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Remote == nil || body.Remote.ID != "navidrome" || body.Remote.Label == "" {
		t.Fatalf("remote = %+v; want the linked library listed by id and label", body.Remote)
	}
}
