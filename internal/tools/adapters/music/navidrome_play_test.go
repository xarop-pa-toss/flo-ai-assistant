package music_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/lingo"
	musiclib "github.com/xarop-pa-toss/flo-ai-assistant/internal/music"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/music/navidrome"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools/adapters/music"
)

var remoteActor = auth.AuthSession{UserID: "u_owner", DeviceID: "dev_owner", Role: auth.RoleOwner}

// remotePlay builds a Play tool backed by a fake Subsonic server that answers
// search3 with the given song titles.
func remotePlay(t *testing.T, titles []string) (*tools.Registry, *int) {
	t.Helper()
	searches := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/search3.view" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		searches++
		songs := make([]string, 0, len(titles))
		for i, title := range titles {
			songs = append(songs, `{"id":"s`+string(rune('1'+i))+`","title":"`+title+`","artist":"Kavinsky","duration":200}`)
		}
		_, _ = w.Write([]byte(`{"subsonic-response":{"status":"ok","search3":{"song":[` + strings.Join(songs, ",") + `]}}}`))
	}))
	t.Cleanup(srv.Close)

	r := tools.NewRegistry()
	music.Register(r, music.Config{
		Sources:   testSources,
		DataKey:   playDataKey,
		Navidrome: &navidrome.Client{BaseURL: srv.URL, User: "flo", Password: "pw"},
	})
	return r, &searches
}

func TestPlayNavidromeSignsRemoteTrack(t *testing.T) {
	r, searches := remotePlay(t, []string{"Nightcall"})
	result, err := r.Invoke(context.Background(), music.ToolPlay, json.RawMessage(`{"source":"navidrome","query":"nightcall"}`), remoteActor)
	if err != nil {
		t.Fatalf("invoke: %v", err)
	}
	if result.Error != nil {
		t.Fatalf("error = %+v", result.Error)
	}
	if *searches != 1 {
		t.Fatalf("searches = %d", *searches)
	}
	var detail playDetail
	if err := json.Unmarshal(result.Detail, &detail); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if detail.Kind != "track" || !strings.HasPrefix(detail.URL, "/api/music/remote/") {
		t.Fatalf("detail = %+v", detail)
	}
	parsed, err := url.Parse(detail.URL)
	if err != nil {
		t.Fatalf("parse url: %v", err)
	}
	if err := musiclib.VerifyTrackToken(musiclib.TrackTokenKey(playDataKey), parsed.Query().Get("t"), "s1", "u_owner", "dev_owner", time.Now()); err != nil {
		t.Fatalf("token does not verify: %v", err)
	}
	if detail.Title != "Nightcall" || detail.Artist != "Kavinsky" {
		t.Fatalf("metadata = %+v", detail)
	}
}

func TestPlayNavidromeAsksWhenAmbiguous(t *testing.T) {
	r, _ := remotePlay(t, []string{"Nightcall", "Nightcall (Live)"})
	result, err := r.Invoke(context.Background(), music.ToolPlay, json.RawMessage(`{"source":"navidrome","query":"night"}`), remoteActor)
	if err != nil {
		t.Fatalf("invoke: %v", err)
	}
	if result.Error == nil || result.Error.Code != "needs_choice" {
		t.Fatalf("error = %+v", result.Error)
	}
	if !strings.Contains(result.Spoken, "Nightcall") {
		t.Fatalf("spoken should name the options: %q", result.Spoken)
	}
}

func TestPlayNavidromeReportsMissingTrack(t *testing.T) {
	r, _ := remotePlay(t, nil)
	result, err := r.Invoke(context.Background(), music.ToolPlay, json.RawMessage(`{"source":"navidrome","query":"nothing"}`), remoteActor)
	if err != nil {
		t.Fatalf("invoke: %v", err)
	}
	if result.Error == nil || result.Error.Code != "not_found" {
		t.Fatalf("error = %+v", result.Error)
	}
}

func TestPlayNavidromeDisabledFailsClosed(t *testing.T) {
	r := tools.NewRegistry()
	music.Register(r, music.Config{Sources: testSources, DataKey: playDataKey})
	result, err := r.Invoke(context.Background(), music.ToolPlay, json.RawMessage(`{"source":"navidrome","query":"x"}`), remoteActor)
	if err != nil {
		t.Fatalf("invoke: %v", err)
	}
	if result.Error == nil || result.Error.Code != "not_configured" {
		t.Fatalf("error = %+v", result.Error)
	}
	if !strings.Contains(result.Spoken, "não está ligada") && !strings.Contains(result.Spoken, "not connected") {
		t.Fatalf("spoken = %q", result.Spoken)
	}
}

var _ = lingo.Lang("")
