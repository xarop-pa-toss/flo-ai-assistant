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

var albumTokenKey = musiclib.TrackTokenKey(playDataKey)

const albumBody = `{"subsonic-response":{"status":"ok","album":{"id":"album-1","name":"Static Traveller","artist":"C-Mon & Kypski","song":[
	{"id":"t1","title":"Intro","artist":"C-Mon & Kypski","album":"Static Traveller","duration":90},
	{"id":"t2","title":"Shalom","artist":"C-Mon & Kypski","album":"Static Traveller","duration":200},
	{"id":"t3","title":"Air Play","artist":"C-Mon & Kypski","album":"Static Traveller","duration":180}
]}}}`

type albumQueueItem struct {
	URL    string `json:"url"`
	Label  string `json:"label"`
	Title  string `json:"title"`
	Artist string `json:"artist"`
}

type albumDetail struct {
	Kind        string           `json:"kind"`
	URL         string           `json:"url"`
	Label       string           `json:"label"`
	Title       string           `json:"title"`
	Artist      string           `json:"artist"`
	DefaultGain float64          `json:"defaultGain"`
	CurrentGain float64          `json:"currentGain"`
	Queue       []albumQueueItem `json:"queue"`
}

func albumFixture(t *testing.T, body string, hits *int32) *tools.Registry {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "album.sqlite"))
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
		if r.URL.Path == "/rest/getSong" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"subsonic-response":{"status":"ok","song":{"id":"t1","title":"Intro","artist":"C-Mon & Kypski","album":"Static Traveller","duration":90}}}`))
			return
		}
		if r.URL.Path != "/rest/getAlbum" {
			http.NotFound(w, r)
			return
		}
		if hits != nil {
			atomic.AddInt32(hits, 1)
		}
		if got := r.URL.Query().Get("id"); got != "album-1" {
			t.Errorf("upstream album id = %q; want album-1", got)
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
	})
	return r
}

func invokeAlbumPlay(t *testing.T, r *tools.Registry, input string, actor auth.AuthSession) (tools.ToolResult, albumDetail) {
	t.Helper()
	result, err := r.Invoke(context.Background(), music.ToolPlay, json.RawMessage(input), actor)
	if err != nil {
		t.Fatalf("execute music.play: %v", err)
	}
	var detail albumDetail
	if result.Error == nil {
		if len(result.Detail) > 0 {
			if err := json.Unmarshal(result.Detail, &detail); err != nil {
				t.Fatalf("detail %s: %v", result.Detail, err)
			}
		}
	}
	return result, detail
}

func TestPlayAlbumQueuesEveryTrackWithSignedURLs(t *testing.T) {
	var hits int32
	r := albumFixture(t, albumBody, &hits)
	actor := auth.AuthSession{UserID: "u_owner", DeviceID: "dev-1", Role: auth.RoleOwner}

	result, detail := invokeAlbumPlay(t, r, `{"album_id":"album-1"}`, actor)
	if result.Error != nil {
		t.Fatalf("result = %+v; want success", result)
	}
	if hits != 1 {
		t.Fatalf("upstream calls = %d; want one album lookup", hits)
	}
	if detail.Kind != "track" || detail.Title != "Intro" || detail.Label != "Intro — C-Mon & Kypski" {
		t.Fatalf("detail = %+v; want the first track as the current one", detail)
	}
	if detail.DefaultGain != config.DefaultMusicGain || detail.CurrentGain == 0 {
		t.Fatalf("gains = %v/%v; want the stored member gain and the default", detail.DefaultGain, detail.CurrentGain)
	}
	if !strings.Contains(result.Spoken, "Static Traveller") || !strings.Contains(result.Spoken, "três") {
		t.Fatalf("spoken = %q; want the album name and track count", result.Spoken)
	}
	if len(detail.Queue) != 2 {
		t.Fatalf("queue = %+v; want the two remaining tracks", detail.Queue)
	}
	urls := append([]string{detail.URL}, detail.Queue[0].URL, detail.Queue[1].URL)
	for i, raw := range urls {
		parsed, err := url.Parse(raw)
		if err != nil {
			t.Fatalf("track %d url %q: %v", i, raw, err)
		}
		trackID := strings.TrimPrefix(parsed.Path, "/api/music/remote/")
		if trackID == "" || trackID == parsed.Path {
			t.Fatalf("track %d url %q; want the signed remote track path", i, raw)
		}
		token := parsed.Query().Get("t")
		if err := musiclib.VerifyTrackToken(albumTokenKey, token, trackID, "u_owner", "dev-1", time.Now()); err != nil {
			t.Fatalf("track %d token: %v; want a valid signature good for the album TTL", i, err)
		}
		// Album tokens outlive the ordinary five-minute single-track TTL.
		if err := musiclib.VerifyTrackToken(albumTokenKey, token, trackID, "u_owner", "dev-1", time.Now().Add(30*time.Minute)); err != nil {
			t.Fatalf("track %d token after 30m: %v; want the longer album TTL", i, err)
		}
	}
	if detail.Queue[0].Title != "Shalom" || detail.Queue[1].Title != "Air Play" {
		t.Fatalf("queue order = %+v; want the album order", detail.Queue)
	}
}

func TestPlayAlbumGuestIsDeniedBeforeAnyLookup(t *testing.T) {
	var hits int32
	r := albumFixture(t, albumBody, &hits)
	actor := auth.AuthSession{UserID: "guest-1", DeviceID: "dev-2", Role: auth.RoleGuest}

	result, _ := invokeAlbumPlay(t, r, `{"album_id":"album-1"}`, actor)
	if result.Error == nil || result.Error.Code != "guest_tool_denied" {
		t.Fatalf("result = %+v; want guest_tool_denied", result)
	}
	if atomic.LoadInt32(&hits) != 0 {
		t.Fatalf("upstream calls = %d; a guest must not reach the household library", hits)
	}
}

func TestPlayAlbumNotFoundAndUpstreamFailureAreTyped(t *testing.T) {
	cases := []struct {
		name string
		body string
		code string
	}{
		{
			name: "missing album",
			body: `{"subsonic-response":{"status":"failed","error":{"code":70,"message":"Album not found"}}}`,
			code: "not_found",
		},
		{
			name: "upstream failure",
			body: `{"subsonic-response":{"status":"failed","error":{"code":0,"message":"boom"}}}`,
			code: "remote_error",
		},
		{
			name: "empty album",
			body: `{"subsonic-response":{"status":"ok","album":{"id":"album-1","name":"Empty","song":[]}}}`,
			code: "not_found",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := albumFixture(t, tc.body, nil)
			actor := auth.AuthSession{UserID: "u_owner", DeviceID: "dev-1", Role: auth.RoleOwner}
			result, _ := invokeAlbumPlay(t, r, `{"album_id":"album-1"}`, actor)
			if result.Error == nil || result.Error.Code != tc.code {
				t.Fatalf("result = %+v; want error code %s", result, tc.code)
			}
		})
	}
}

func TestPlayAlbumRejectsAnOverlongID(t *testing.T) {
	var hits int32
	r := albumFixture(t, albumBody, &hits)
	actor := auth.AuthSession{UserID: "u_owner", DeviceID: "dev-1", Role: auth.RoleOwner}
	input := `{"album_id":"` + strings.Repeat("a", 300) + `"}`
	result, _ := invokeAlbumPlay(t, r, input, actor)
	if result.Error == nil || result.Error.Code != "bad_input" {
		t.Fatalf("result = %+v; want bad_input", result)
	}
	if atomic.LoadInt32(&hits) != 0 {
		t.Fatalf("upstream calls = %d; an overlong id must not reach the library", hits)
	}
}

func TestPlayAlbumAndSongIDAreMutuallyExclusiveByOrder(t *testing.T) {
	var hits int32
	r := albumFixture(t, albumBody, &hits)
	actor := auth.AuthSession{UserID: "u_owner", DeviceID: "dev-1", Role: auth.RoleOwner}

	// When both ids are present the single song wins; the album queue is not built.
	result, _ := invokeAlbumPlay(t, r, `{"song_id":"t1","album_id":"album-1"}`, actor)
	if result.Error != nil {
		t.Fatalf("result = %+v; want the single-track path to answer first", result)
	}
	if atomic.LoadInt32(&hits) != 0 {
		t.Fatalf("upstream album calls = %d; song_id must not trigger an album lookup", hits)
	}
}
