package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/config"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/httpapi"
	musiclib "github.com/xarop-pa-toss/flo-ai-assistant/internal/music"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/testutil"
)

// newMusicTestEnv extends the auth fixture with configured radio stations.
func newMusicTestEnv(t *testing.T) *authTestEnv {
	t.Helper()
	env := newAuthTestEnv(t)
	env.cfg.MusicDefaultGain = config.DefaultMusicGain
	env.cfg.MusicSources = []config.MusicSource{
		{ID: "tsf", Label: "TSF", URL: "https://directo.tsf.pt/tsfdirecto.mp3"},
		{ID: "comercial", Label: "Rádio Comercial", URL: "https://stream-icy.bauermedia.pt/comercial.aac"},
	}
	env.router = httpapi.NewRouterWithDeps(env.cfg, httpapi.RouterDeps{
		Store:         env.store,
		Conversations: env.conv,
		ChatClient:    &testutil.FakeChatClient{Reply: "ok"},
	})
	return env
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
	env := newMusicTestEnv(t)
	rec := musicRequest(env, "/api/music/sources", nil, "", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

func TestMusicSourcesMemberListsIDsAndLabelsOnly(t *testing.T) {
	env := newMusicTestEnv(t)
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
	if len(body.Groups) != 2 {
		t.Fatalf("groups = %+v, want radio-pt and somafm", body.Groups)
	}
	wantIDs := []string{"radio-pt", "somafm"}
	wantLabels := []string{"RÁDIO PT", "SOMA FM"}
	for i, group := range body.Groups {
		if group.ID != wantIDs[i] || group.Label != wantLabels[i] {
			t.Fatalf("group %d = %+v, want %s/%s", i, group, wantIDs[i], wantLabels[i])
		}
	}
	if len(body.Groups[0].Sources) != 2 || body.Groups[0].Sources[0].ID != "tsf" || body.Groups[0].Sources[0].Label != "TSF" {
		t.Fatalf("radio-pt sources = %+v, want tsf/TSF plus comercial", body.Groups[0].Sources)
	}
	if len(body.Groups[1].Sources) != 0 {
		t.Fatalf("somafm sources = %+v, want no startup copy", body.Groups[1].Sources)
	}
	if strings.Contains(rec.Body.String(), "http") || strings.Contains(rec.Body.String(), "url") {
		t.Fatalf("sources body leaked a stream URL: %s", rec.Body.String())
	}
}

func TestMusicSourcesGuestForbidden(t *testing.T) {
	env := newMusicTestEnv(t)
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

func TestUnknownMusicSubpathIsJSON404(t *testing.T) {
	env := newMusicTestEnv(t)
	cookie, _ := env.login("u_owner", "4821", "owner-device", "dialogue")

	rec := musicRequest(env, "/api/music/nope", cookie, "owner-device", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	if code := decodeAPIError(t, rec).Error.Code; code != "not_found" {
		t.Fatalf("error code = %q, want not_found", code)
	}
}

func trackToken(t *testing.T, env *authTestEnv, trackID, userID, deviceID string, expiry time.Time) string {
	t.Helper()
	token, err := musiclib.SignTrackToken(musiclib.TrackTokenKey(env.cfg.DataKey), trackID, userID, deviceID, expiry)
	if err != nil {
		t.Fatalf("sign track token: %v", err)
	}
	return token
}

func TestMusicGainMemberSetsAndReadsBack(t *testing.T) {
	env := newMusicTestEnv(t)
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
	env := newMusicTestEnv(t)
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
	env := newMusicTestEnv(t)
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
