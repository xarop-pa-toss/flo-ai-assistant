package music_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/config"
	musiclib "github.com/xarop-pa-toss/flo-ai-assistant/internal/music"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/music/navidrome"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools/adapters/music"
)

const remoteSearchBody = `{"subsonic-response":{"status":"ok","version":"1.16.1","searchResult3":{
	"song":[{"id":"song-1","title":"Once in a Lifetime","artist":"Talking Heads","album":"Remain in Light","duration":265}]
}}}`

// remotePlayFixture registers the music tools with a fake household server
// whose search3 answers one song. hits counts upstream search calls so a guest
// can be proven never to reach the server.
func remotePlayFixture(t *testing.T, body string, hits *int32) *tools.Registry {
	t.Helper()
	return remotePlayFixtureWithSoulbeet(t, body, hits, nil)
}

func remotePlayFixtureWithSoulbeet(t *testing.T, body string, hits *int32, caller music.SoulbeetCaller) *tools.Registry {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "remote.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	repo := store.New(db)
	if err := repo.CreateUser(context.Background(), store.User{
		ID: "u_owner", DisplayName: "Owner", Role: auth.RoleOwner, PINHash: "unused",
	}); err != nil {
		t.Fatalf("create user: %v", err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/rest/search3" {
			http.NotFound(w, r)
			return
		}
		if hits != nil {
			atomic.AddInt32(hits, 1)
		}
		if got := r.URL.Query().Get("query"); got != "once in a lifetime" {
			t.Errorf("upstream query = %q; want the spoken query", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	client, err := navidrome.New(navidrome.Config{URL: server.URL + "/rest", User: "owner", Password: "hunter2"})
	if err != nil {
		t.Fatalf("navidrome client: %v", err)
	}
	r := tools.NewRegistry()
	music.Register(r, music.Config{
		Sources:     testSources,
		DefaultGain: config.DefaultMusicGain,
		Store:       repo,
		DataKey:     playDataKey,
		Remote:      client,
		Soulbeet:    caller,
	})
	return r
}

func TestPlayFallsBackToTheHouseholdServer(t *testing.T) {
	var hits int32
	r := remotePlayFixture(t, remoteSearchBody, &hits)
	owner := auth.AuthSession{UserID: "u_owner", Role: auth.RoleOwner, DeviceID: "dev_owner"}

	result, detail := invokePlay(t, r, context.Background(), `{"query":"once in a lifetime"}`, owner)
	if result.Error != nil {
		t.Fatalf("unexpected error: %+v", result.Error)
	}
	if want := "A tocar Once in a Lifetime — Talking Heads."; result.Spoken != want {
		t.Fatalf("spoken = %q, want %q", result.Spoken, want)
	}
	if detail.Kind != "track" || !strings.HasPrefix(detail.URL, "/api/music/remote/navidrome:song-1?t=") {
		t.Fatalf("detail = %+v, want a remote track under /api/music/remote/navidrome:song-1?t=", detail)
	}
	parsed, err := url.Parse(detail.URL)
	if err != nil {
		t.Fatalf("parse remote url %q: %v", detail.URL, err)
	}
	if err := musiclib.VerifyTrackToken(musiclib.TrackTokenKey(playDataKey), parsed.Query().Get("t"), "navidrome:song-1", "u_owner", "dev_owner", time.Now()); err != nil {
		t.Fatalf("remote track token does not verify: %v", err)
	}
	if detail.Label != "Once in a Lifetime — Talking Heads" || detail.Artist != "Talking Heads" {
		t.Fatalf("detail = %+v, want the server's title and artist", detail)
	}
	if hits != 1 {
		t.Fatalf("upstream searches = %d; want exactly one", hits)
	}
}

func TestPlayGuestNeverReachesTheHouseholdServer(t *testing.T) {
	var hits int32
	r := remotePlayFixture(t, remoteSearchBody, &hits)
	guest := auth.AuthSession{Role: auth.RoleGuest, DeviceID: "dev_guest"}

	result, _ := invokePlay(t, r, context.Background(), `{"query":"once in a lifetime"}`, guest)
	if result.Error == nil || result.Error.Code != "not_found" {
		t.Fatalf("error = %+v; want not_found", result.Error)
	}
	if hits != 0 {
		t.Fatalf("upstream searches = %d; want none for a guest", hits)
	}
}

func TestPlayHouseholdServerFailureIsTyped(t *testing.T) {
	body := `{"subsonic-response":{"status":"failed","version":"1.16.1","error":{"code":10,"message":"boom"}}}`
	r := remotePlayFixture(t, body, nil)
	owner := auth.AuthSession{UserID: "u_owner", Role: auth.RoleOwner, DeviceID: "dev_owner"}

	result, _ := invokePlay(t, r, context.Background(), `{"query":"once in a lifetime"}`, owner)
	if result.Error == nil || result.Error.Code != "remote_error" {
		t.Fatalf("error = %+v; want remote_error", result.Error)
	}
}

const remoteAmbiguousBody = `{"subsonic-response":{"status":"ok","version":"1.16.1","searchResult3":{
	"song":[
		{"id":"song-1","title":"Once in a Lifetime","artist":"Talking Heads","duration":265},
		{"id":"song-2","title":"Once in a Lifetime","artist":"Kylie Minogue","duration":240}
	]
}}}`

func TestPlayExplicitHouseholdSource(t *testing.T) {
	var hits int32
	r := remotePlayFixture(t, remoteSearchBody, &hits)
	owner := auth.AuthSession{UserID: "u_owner", Role: auth.RoleOwner, DeviceID: "dev_owner"}

	_, detail := invokePlay(t, r, context.Background(), `{"source":"navidrome","query":"once in a lifetime"}`, owner)
	if !strings.HasPrefix(detail.URL, "/api/music/remote/navidrome:song-1?t=") {
		t.Fatalf("detail = %+v, want the household track", detail)
	}
	if hits != 1 {
		t.Fatalf("upstream searches = %d; want exactly one", hits)
	}
}

func TestPlayHouseholdAmbiguityAsksForATitle(t *testing.T) {
	var hits int32
	r := remotePlayFixture(t, remoteAmbiguousBody, &hits)
	owner := auth.AuthSession{UserID: "u_owner", Role: auth.RoleOwner, DeviceID: "dev_owner"}

	result, err := r.Invoke(context.Background(), music.ToolPlay, json.RawMessage(`{"source":"navidrome","query":"once in a lifetime"}`), owner)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if result.Error != nil {
		t.Fatalf("error = %+v; want a choice, not a failure", result.Error)
	}
	var choice struct {
		Status  string   `json:"status"`
		Options []string `json:"options"`
	}
	if err := json.Unmarshal(result.Detail, &choice); err != nil {
		t.Fatalf("decode detail %s: %v", result.Detail, err)
	}
	if choice.Status != "needs_choice" || len(choice.Options) != 2 {
		t.Fatalf("detail = %+v; want two title options", choice)
	}
	if choice.Options[0] != "Once in a Lifetime — Talking Heads" || choice.Options[1] != "Once in a Lifetime — Kylie Minogue" {
		t.Fatalf("options = %v; want both titled songs", choice.Options)
	}
	if hits != 1 {
		t.Fatalf("upstream searches = %d; want one search per call", hits)
	}
}

func TestPlayGuestExplicitHouseholdSourceIsDenied(t *testing.T) {
	var hits int32
	r := remotePlayFixture(t, remoteSearchBody, &hits)
	guest := auth.AuthSession{Role: auth.RoleGuest, DeviceID: "dev_guest"}

	result, _ := invokePlay(t, r, context.Background(), `{"source":"navidrome","query":"once in a lifetime"}`, guest)
	if result.Error == nil || result.Error.Code != "guest_tool_denied" {
		t.Fatalf("error = %+v; want guest_tool_denied", result.Error)
	}
	if hits != 0 {
		t.Fatalf("upstream searches = %d; want none for a guest", hits)
	}
}
