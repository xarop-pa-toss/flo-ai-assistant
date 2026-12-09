package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/config"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/httpapi"
	musiclib "github.com/xarop-pa-toss/flo-ai-assistant/internal/music"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/testutil"
)

// newMusicTestEnv extends the auth fixture with a scanned two-track library.
func newMusicTestEnv(t *testing.T) (*authTestEnv, *musiclib.Index) {
	return newMusicTestEnvWithUploads(t, 1<<20)
}

func newMusicTestEnvWithUploads(t *testing.T, uploadMaxBytes int64) (*authTestEnv, *musiclib.Index) {
	t.Helper()
	env := newAuthTestEnv(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "Song.mp3"), []byte("0123456789abcdefghij"), 0o644); err != nil {
		t.Fatalf("write track: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Other.flac"), []byte("flac-bytes"), 0o644); err != nil {
		t.Fatalf("write track: %v", err)
	}
	library := musiclib.NewIndex(dir)
	env.cfg.MusicDir = dir
	env.cfg.MusicDefaultGain = config.DefaultMusicGain
	env.cfg.MusicUploadMaxBytes = uploadMaxBytes
	env.cfg.MusicSources = []config.MusicSource{
		{ID: "tsf", Label: "TSF", URL: "https://directo.tsf.pt/tsfdirecto.mp3"},
		{ID: "comercial", Label: "Rádio Comercial", URL: "https://stream-icy.bauermedia.pt/comercial.aac"},
	}
	env.router = httpapi.NewRouterWithDeps(env.cfg, httpapi.RouterDeps{
		Store:         env.store,
		Conversations: env.conv,
		ChatClient:    &testutil.FakeChatClient{Reply: "ok"},
		MusicLibrary:  library,
	})
	return env, library
}

func musicRequest(env *authTestEnv, path string, cookie *http.Cookie, device string, headers map[string]string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	if device != "" {
		req.Header.Set(httpapi.DeviceHeader, device)
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	env.router.ServeHTTP(rec, req)
	return rec
}

func TestMusicSourcesRequireSession(t *testing.T) {
	env, _ := newMusicTestEnv(t)
	rec := musicRequest(env, "/api/music/sources", nil, "", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

func TestMusicSourcesMemberListsIDsAndLabelsOnly(t *testing.T) {
	env, _ := newMusicTestEnv(t)
	cookie, _ := env.login("u_owner", "4821", "owner-device", "dialogue")

	rec := musicRequest(env, "/api/music/sources", cookie, "owner-device", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Groups []struct {
			ID      string `json:"id"`
			Label   string `json:"label"`
			Sources []struct {
				ID    string `json:"id"`
				Label string `json:"label"`
			} `json:"sources"`
		} `json:"groups"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if len(body.Groups) != 3 {
		t.Fatalf("groups = %+v, want radio-pt, somafm, library", body.Groups)
	}
	wantIDs := []string{"radio-pt", "somafm", "library"}
	wantLabels := []string{"RÁDIO PT", "SOMA FM", "BIBLIOTECA"}
	for i, group := range body.Groups {
		if group.ID != wantIDs[i] || group.Label != wantLabels[i] {
			t.Fatalf("group %d = %+v, want %s/%s", i, group, wantIDs[i], wantLabels[i])
		}
	}
	if len(body.Groups[0].Sources) != 2 || body.Groups[0].Sources[0].ID != "tsf" || body.Groups[0].Sources[0].Label != "TSF" {
		t.Fatalf("radio-pt sources = %+v, want tsf/TSF plus comercial", body.Groups[0].Sources)
	}
	if len(body.Groups[1].Sources) != 0 || len(body.Groups[2].Sources) != 0 {
		t.Fatalf("empty groups = %+v / %+v, want no sources", body.Groups[1].Sources, body.Groups[2].Sources)
	}
	if strings.Contains(rec.Body.String(), "http") || strings.Contains(rec.Body.String(), "url") {
		t.Fatalf("sources body leaked a stream URL: %s", rec.Body.String())
	}
}

func TestMusicSourcesGuestForbidden(t *testing.T) {
	env, _ := newMusicTestEnv(t)
	guest := env.request(http.MethodPost, "/api/auth/guest", map[string]string{
		"deviceId": "guest-device", "mode": "open",
	}, nil, "")
	if guest.Code != http.StatusOK {
		t.Fatalf("guest login status = %d, body = %s", guest.Code, guest.Body.String())
	}
	cookie := findCookie(t, guest, httpapi.SessionCookieName)

	rec := musicRequest(env, "/api/music/sources", cookie, "guest-device", nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403; body = %s", rec.Code, rec.Body.String())
	}
	if code := decodeAPIError(t, rec).Error.Code; code != "guest_forbidden" {
		t.Fatalf("error code = %q, want guest_forbidden", code)
	}
}

func TestMusicTrackServesRange(t *testing.T) {
	env, library := newMusicTestEnv(t)
	cookie, _ := env.login("u_owner", "4821", "owner-device", "dialogue")

	var track musiclib.Track
	for _, candidate := range library.Snapshot().Tracks() {
		if candidate.Title == "Song" {
			track = candidate
		}
	}
	if track.ID == "" {
		t.Fatalf("fixture library has no Song track: %+v", library.Snapshot().Tracks())
	}

	// The browser plays audio.src, so the device header is absent on purpose:
	// the signed ?t= token is what proves the device binding.
	url := trackPlayURL(t, env, track.ID, "u_owner", "owner-device", time.Now().Add(musiclib.TrackTokenTTL))
	rec := musicRequest(env, url, cookie, "", map[string]string{
		"Range": "bytes=0-9",
	})
	if rec.Code != http.StatusPartialContent {
		t.Fatalf("status = %d, want 206; body = %s", rec.Code, rec.Body.String())
	}
	if got, want := rec.Header().Get("Content-Range"), "bytes 0-9/20"; got != want {
		t.Fatalf("Content-Range = %q, want %q", got, want)
	}
	if got, want := rec.Header().Get("Cache-Control"), "private, max-age=60"; got != want {
		t.Fatalf("Cache-Control = %q, want %q", got, want)
	}
	if got, want := rec.Header().Get("Accept-Ranges"), "bytes"; got != want {
		t.Fatalf("Accept-Ranges = %q, want %q", got, want)
	}
	if got := rec.Body.String(); got != "0123456789" {
		t.Fatalf("body = %q, want the first 10 bytes", got)
	}
}

func TestMusicTrackGuestForbidden(t *testing.T) {
	env, library := newMusicTestEnv(t)
	guest := env.request(http.MethodPost, "/api/auth/guest", map[string]string{
		"deviceId": "guest-device", "mode": "open",
	}, nil, "")
	cookie := findCookie(t, guest, httpapi.SessionCookieName)
	track := library.Snapshot().Tracks()[0]

	rec := musicRequest(env, "/api/music/track/"+track.ID, cookie, "guest-device", nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403; body = %s", rec.Code, rec.Body.String())
	}
	if code := decodeAPIError(t, rec).Error.Code; code != "guest_forbidden" {
		t.Fatalf("error code = %q, want guest_forbidden", code)
	}
}

func TestMusicTrackUnknownIDIsJSON404(t *testing.T) {
	env, _ := newMusicTestEnv(t)
	cookie, _ := env.login("u_owner", "4821", "owner-device", "dialogue")

	url := trackPlayURL(t, env, "deadbeefdeadbeef", "u_owner", "owner-device", time.Now().Add(musiclib.TrackTokenTTL))
	rec := musicRequest(env, url, cookie, "", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	if code := decodeAPIError(t, rec).Error.Code; code != "not_found" {
		t.Fatalf("error code = %q, want not_found", code)
	}
}

func TestUnknownMusicSubpathIsJSON404(t *testing.T) {
	env, _ := newMusicTestEnv(t)
	cookie, _ := env.login("u_owner", "4821", "owner-device", "dialogue")

	rec := musicRequest(env, "/api/music/nope", cookie, "owner-device", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	if code := decodeAPIError(t, rec).Error.Code; code != "not_found" {
		t.Fatalf("error code = %q, want not_found", code)
	}
}

// trackPlayURL mints the same signed query token the music.play tool returns.
func trackPlayURL(t *testing.T, env *authTestEnv, trackID, userID, deviceID string, expiry time.Time) string {
	t.Helper()
	return "/api/music/track/" + trackID + "?t=" + trackToken(t, env, trackID, userID, deviceID, expiry)
}

func trackToken(t *testing.T, env *authTestEnv, trackID, userID, deviceID string, expiry time.Time) string {
	t.Helper()
	token, err := musiclib.SignTrackToken(musiclib.TrackTokenKey(env.cfg.DataKey), trackID, userID, deviceID, expiry)
	if err != nil {
		t.Fatalf("sign track token: %v", err)
	}
	return token
}

func TestMusicTrackTokenRejectsBadProof(t *testing.T) {
	env, library := newMusicTestEnv(t)
	cookie, _ := env.login("u_owner", "4821", "owner-device", "dialogue")
	var track musiclib.Track
	for _, candidate := range library.Snapshot().Tracks() {
		if candidate.Title == "Song" {
			track = candidate
		}
	}
	if track.ID == "" {
		t.Fatalf("fixture library has no Song track")
	}
	valid := trackPlayURL(t, env, track.ID, "u_owner", "owner-device", time.Now().Add(musiclib.TrackTokenTTL))

	cases := []struct {
		name   string
		url    string
		cookie *http.Cookie
	}{
		{"no token", "/api/music/track/" + track.ID, cookie},
		{"wrong track id", "/api/music/track/deadbeefdeadbeef?t=" + trackToken(t, env, track.ID, "u_owner", "owner-device", time.Now().Add(musiclib.TrackTokenTTL)), cookie},
		{"expired", trackPlayURL(t, env, track.ID, "u_owner", "owner-device", time.Now().Add(-time.Second)), cookie},
		{"tampered signature", tamperToken(valid), cookie},
		{"wrong user", trackPlayURL(t, env, track.ID, "u_wife", "owner-device", time.Now().Add(musiclib.TrackTokenTTL)), cookie},
		{"wrong device", trackPlayURL(t, env, track.ID, "u_owner", "wife-device", time.Now().Add(musiclib.TrackTokenTTL)), cookie},
		{"no cookie", valid, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := musicRequest(env, tc.url, tc.cookie, "", nil)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401; body = %s", rec.Code, rec.Body.String())
			}
			if code := decodeAPIError(t, rec).Error.Code; code != "unauthenticated" {
				t.Fatalf("error code = %q, want unauthenticated", code)
			}
		})
	}
}

// tamperToken flips the final signature character so the HMAC no longer
// matches while the payload stays well-formed.
func tamperToken(url string) string {
	i := strings.LastIndexByte(url, '=')
	if i < 0 || i == len(url)-1 {
		return url + "x"
	}
	replacement := byte('A')
	if url[i+1] == 'A' {
		replacement = 'B'
	}
	return url[:i+1] + string(replacement)
}

func TestMusicGainMemberSetsAndReadsBack(t *testing.T) {
	env, _ := newMusicTestEnv(t)
	cookie, _ := env.login("u_owner", "4821", "owner-device", "dialogue")

	rec := env.request(http.MethodPost, "/api/music/gain", map[string]any{"gain": 0.42}, cookie, "owner-device")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Gain    float64 `json:"gain"`
		Percent int     `json:"percent"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if body.Gain != 0.42 || body.Percent != 42 {
		t.Fatalf("body = %+v, want gain 0.42 and percent 42", body)
	}
	percent, ok, err := env.store.MusicGain(context.Background(), "u_owner")
	if err != nil || !ok || percent != 42 {
		t.Fatalf("stored gain = %d, %v, %v; want 42, true, nil", percent, ok, err)
	}
}

func TestMusicGainRejectsInvalidGain(t *testing.T) {
	env, _ := newMusicTestEnv(t)
	cookie, _ := env.login("u_owner", "4821", "owner-device", "dialogue")

	for _, value := range []any{1.5, -0.1, "loud", nil} {
		rec := env.request(http.MethodPost, "/api/music/gain", map[string]any{"gain": value}, cookie, "owner-device")
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("gain %v status = %d, want 400; body = %s", value, rec.Code, rec.Body.String())
		}
		if code := decodeAPIError(t, rec).Error.Code; code != "invalid_gain" {
			t.Fatalf("gain %v error code = %q, want invalid_gain", value, code)
		}
	}
}

func TestMusicGainGuestForbidden(t *testing.T) {
	env, _ := newMusicTestEnv(t)
	guest := env.request(http.MethodPost, "/api/auth/guest", map[string]string{
		"deviceId": "guest-device", "mode": "open",
	}, nil, "")
	if guest.Code != http.StatusOK {
		t.Fatalf("guest login status = %d, body = %s", guest.Code, guest.Body.String())
	}
	cookie := findCookie(t, guest, httpapi.SessionCookieName)

	rec := env.request(http.MethodPost, "/api/music/gain", map[string]any{"gain": 0.5}, cookie, "guest-device")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403; body = %s", rec.Code, rec.Body.String())
	}
	if code := decodeAPIError(t, rec).Error.Code; code != "guest_forbidden" {
		t.Fatalf("error code = %q, want guest_forbidden", code)
	}
}
