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

type queueDetail struct {
	Kind  string           `json:"kind"`
	Count int              `json:"count"`
	Items []albumQueueItem `json:"items"`
}

func queueFixture(t *testing.T, hits *int32) *tools.Registry {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "queue.sqlite"))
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
		if hits != nil {
			atomic.AddInt32(hits, 1)
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/rest/getSong":
			if got := r.URL.Query().Get("id"); got != "t1" {
				t.Errorf("upstream song id = %q; want t1", got)
			}
			_, _ = w.Write([]byte(`{"subsonic-response":{"status":"ok","song":{"id":"t1","title":"Intro","artist":"C-Mon & Kypski","album":"Static Traveller","duration":90}}}`))
		case "/rest/search3":
			_, _ = w.Write([]byte(`{"subsonic-response":{"status":"ok","searchResult3":{"song":[{"id":"t2","title":"Shalom","artist":"C-Mon & Kypski","album":"Static Traveller","duration":200}]}}}`))
		default:
			http.NotFound(w, r)
		}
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

func invokeQueue(t *testing.T, r *tools.Registry, input string, actor auth.AuthSession) (tools.ToolResult, queueDetail) {
	t.Helper()
	result, err := r.Invoke(context.Background(), music.ToolQueue, json.RawMessage(input), actor)
	if err != nil {
		t.Fatalf("execute music.queue: %v", err)
	}
	var detail queueDetail
	if result.Error == nil && len(result.Detail) > 0 {
		if err := json.Unmarshal(result.Detail, &detail); err != nil {
			t.Fatalf("detail %s: %v", result.Detail, err)
		}
	}
	return result, detail
}

func TestQueueSongByIDAppendsOneSignedTrack(t *testing.T) {
	var hits int32
	r := queueFixture(t, &hits)
	owner := auth.AuthSession{UserID: "u_owner", DeviceID: "dev-1", Role: auth.RoleOwner}

	result, detail := invokeQueue(t, r, `{"song_id":"t1"}`, owner)
	if result.Error != nil {
		t.Fatalf("result = %+v; want success", result)
	}
	if result.Spoken != "Na fila: Intro — C-Mon & Kypski." {
		t.Fatalf("spoken = %q; want the queue confirmation", result.Spoken)
	}
	if detail.Kind != "queue" || detail.Count != 1 || len(detail.Items) != 1 {
		t.Fatalf("detail = %+v; want one queued item", detail)
	}
	item := detail.Items[0]
	if item.Title != "Intro" || item.Label != "Intro — C-Mon & Kypski" || item.Artist != "C-Mon & Kypski" {
		t.Fatalf("item = %+v; want the song's fields", item)
	}
	parsed, err := url.Parse(item.URL)
	if err != nil {
		t.Fatalf("parse url %q: %v", item.URL, err)
	}
	trackID := strings.TrimPrefix(parsed.Path, "/api/music/remote/")
	if trackID != "navidrome:t1" {
		t.Fatalf("track id = %q; want navidrome:t1", trackID)
	}
	token := parsed.Query().Get("t")
	if err := musiclib.VerifyTrackToken(albumTokenKey, token, trackID, "u_owner", "dev-1", time.Now()); err != nil {
		t.Fatalf("token: %v; want a valid signature", err)
	}
	// Queued tracks outlive the five-minute single-track TTL.
	if err := musiclib.VerifyTrackToken(albumTokenKey, token, trackID, "u_owner", "dev-1", time.Now().Add(30*time.Minute)); err != nil {
		t.Fatalf("token after 30m: %v; want the album TTL", err)
	}
	if atomic.LoadInt32(&hits) != 1 {
		t.Fatalf("upstream calls = %d; want one song lookup", hits)
	}
}

func TestQueueSongByQueryUsesHouseholdSearch(t *testing.T) {
	var hits int32
	r := queueFixture(t, &hits)
	owner := auth.AuthSession{UserID: "u_owner", DeviceID: "dev-1", Role: auth.RoleOwner}

	result, detail := invokeQueue(t, r, `{"query":"shalom"}`, owner)
	if result.Error != nil {
		t.Fatalf("result = %+v; want success", result)
	}
	if len(detail.Items) != 1 || detail.Items[0].Title != "Shalom" {
		t.Fatalf("detail = %+v; want the first search hit queued", detail)
	}
	if atomic.LoadInt32(&hits) != 1 {
		t.Fatalf("upstream calls = %d; want one search", hits)
	}
}

func TestQueueGuestIsDeniedBeforeAnyLookup(t *testing.T) {
	var hits int32
	r := queueFixture(t, &hits)
	guest := auth.AuthSession{UserID: "guest-1", DeviceID: "dev-2", Role: auth.RoleGuest}

	result, _ := invokeQueue(t, r, `{"song_id":"t1"}`, guest)
	if result.Error == nil || result.Error.Code != "guest_tool_denied" {
		t.Fatalf("result = %+v; want guest_tool_denied", result)
	}
	if atomic.LoadInt32(&hits) != 0 {
		t.Fatalf("upstream calls = %d; a guest must not reach the household library", hits)
	}
}

func TestQueueRejectsMissingInput(t *testing.T) {
	r := queueFixture(t, nil)
	owner := auth.AuthSession{UserID: "u_owner", DeviceID: "dev-1", Role: auth.RoleOwner}

	for _, input := range []string{`{}`, `{"query":"   "}`} {
		result, _ := invokeQueue(t, r, input, owner)
		if result.Error == nil || result.Error.Code != "bad_input" {
			t.Fatalf("input %s: result = %+v; want bad_input", input, result)
		}
	}
}
