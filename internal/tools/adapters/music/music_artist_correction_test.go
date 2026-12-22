package music_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/config"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/music/navidrome"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools/adapters/music"
)

// correctionFixture serves a library whose only artist is "C-Mon & Kypski" and
// whose search3 only answers the canonical spelling, so a passing play call
// proves the mistyped query was corrected before the retry.
func correctionFixture(t *testing.T, hits *int32, caller music.SoulbeetCaller) *tools.Registry {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "correct.sqlite"))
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
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/rest/getArtists":
			_, _ = w.Write([]byte(`{"subsonic-response":{"status":"ok","artists":{"index":[{"name":"C","artist":[{"name":"C-Mon & Kypski"}]}]}}}`))
		case "/rest/search3":
			if hits != nil {
				atomic.AddInt32(hits, 1)
			}
			if r.URL.Query().Get("query") != "C-Mon & Kypski" {
				_, _ = w.Write([]byte(`{"subsonic-response":{"status":"ok","searchResult3":{"song":[]}}}`))
				return
			}
			_, _ = w.Write([]byte(`{"subsonic-response":{"status":"ok","searchResult3":{"song":[{"id":"song-9","title":"Shalom","artist":"C-Mon & Kypski","album":"Static Traveller","duration":200}]}}}`))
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
		Soulbeet:    caller,
	})
	return r
}

func TestPlayRetriesWithTheHouseholdArtistSpelling(t *testing.T) {
	var hits int32
	r := correctionFixture(t, &hits, nil)
	owner := auth.AuthSession{UserID: "u_owner", Role: auth.RoleOwner, DeviceID: "dev_owner"}

	result, detail := invokePlay(t, r, context.Background(), `{"query":"C'Mon & Kipsky"}`, owner)
	if result.Error != nil {
		t.Fatalf("unexpected error: %+v", result.Error)
	}
	if detail.Label != "Shalom — C-Mon & Kypski" {
		t.Fatalf("detail = %+v; want the corrected track", detail)
	}
	if hits != 2 {
		t.Fatalf("upstream searches = %d; want the original and one corrected retry", hits)
	}
}

func TestQueueRetriesWithTheHouseholdArtistSpelling(t *testing.T) {
	var hits int32
	r := correctionFixture(t, &hits, nil)
	owner := auth.AuthSession{UserID: "u_owner", Role: auth.RoleOwner, DeviceID: "dev_owner"}

	result, detail := invokeQueue(t, r, `{"query":"C'Mon & Kipsky"}`, owner)
	if result.Error != nil {
		t.Fatalf("unexpected error: %+v", result.Error)
	}
	if detail.Count != 1 || len(detail.Items) != 1 || !strings.Contains(detail.Items[0].Label, "C-Mon & Kypski") {
		t.Fatalf("detail = %+v; want the corrected track queued", detail)
	}
	if hits != 2 {
		t.Fatalf("upstream searches = %d; want the original and one corrected retry", hits)
	}
}

// retrySoulbeetCaller answers the mistyped query with an empty library and the
// canonical query with one song, so one invoke proves the retry happened.
type retrySoulbeetCaller struct {
	fixed   string
	queries []string
}

func (c *retrySoulbeetCaller) Call(_ context.Context, _ string, tool string, args map[string]any) (json.RawMessage, error) {
	query, _ := args["query"].(string)
	c.queries = append(c.queries, query)
	if tool != "search_library" || query != "C-Mon & Kypski" {
		return json.RawMessage(`{"ok":true,"songs":[]}`), nil
	}
	return json.RawMessage(c.fixed), nil
}

func TestPlayRetriesSoulbeetWithTheCorrectedArtist(t *testing.T) {
	var hits int32
	caller := &retrySoulbeetCaller{fixed: `{"ok":true,"songs":[{"id":"song-9","title":"Shalom","artist":"C-Mon & Kypski","album":"Static Traveller","duration":200}]}`}
	r := correctionFixture(t, &hits, caller)
	owner := auth.AuthSession{UserID: "u_owner", Role: auth.RoleOwner, DeviceID: "dev_owner"}

	result, detail := invokePlay(t, r, context.Background(), `{"query":"C'Mon & Kipsky"}`, owner)
	if result.Error != nil {
		t.Fatalf("unexpected error: %+v", result.Error)
	}
	if detail.Label != "Shalom — C-Mon & Kypski" {
		t.Fatalf("detail = %+v; want the corrected track", detail)
	}
	if len(caller.queries) != 2 || caller.queries[0] != "C'Mon & Kipsky" || caller.queries[1] != "C-Mon & Kypski" {
		t.Fatalf("soulbeet queries = %v; want the spoken query then the corrected one", caller.queries)
	}
	if hits != 0 {
		t.Fatalf("navidrome searches = %d; want none when soulbeet answered", hits)
	}
}
