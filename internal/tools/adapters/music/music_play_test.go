package music_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/config"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/lingo"
	musiclib "github.com/xarop-pa-toss/flo-ai-assistant/internal/music"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools/adapters/music"
)

// playDataKey stands in for the deployment FLO_DATA_KEY; track URLs are signed
// with a key derived from it, so playback tests need a non-empty one.
var playDataKey = bytes.Repeat([]byte{0x42}, 32)

var testSources = []config.MusicSource{
	{ID: "tsf", Label: "TSF", URL: "https://directo.tsf.pt/tsfdirecto.mp3"},
	{ID: "comercial", Label: "Rádio Comercial", URL: "https://stream-icy.bauermedia.pt/comercial.aac"},
}

// playFixture builds a registry whose library contains one "Artist - Song" track.
func playFixture(t *testing.T, sources []config.MusicSource, defaultGain float64) (*store.Store, *tools.Registry, musiclib.Track) {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "play.sqlite"))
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

	dir := t.TempDir()
	path := filepath.Join(dir, "Amália - Fado.mp3")
	if err := os.WriteFile(path, []byte("bytes"), 0o644); err != nil {
		t.Fatalf("write track: %v", err)
	}
	library := musiclib.Scan(dir)
	track := library.Tracks()[0]

	r := tools.NewRegistry()
	music.Register(r, music.Config{
		Library: library, Sources: sources, DefaultGain: defaultGain,
		Store: repo, DataKey: playDataKey,
	})
	return repo, r, track
}

type playDetail struct {
	Kind        string  `json:"kind"`
	URL         string  `json:"url"`
	Label       string  `json:"label"`
	Title       string  `json:"title"`
	Artist      string  `json:"artist"`
	CurrentGain float64 `json:"currentGain"`
	DefaultGain float64 `json:"defaultGain"`
	GainNotice  bool    `json:"gainNotice"`
}

func invokePlay(t *testing.T, r *tools.Registry, ctx context.Context, input string, actor auth.AuthSession) (tools.ToolResult, playDetail) {
	t.Helper()
	result, err := r.Invoke(ctx, music.ToolPlay, json.RawMessage(input), actor)
	if err != nil {
		t.Fatalf("Invoke %s: %v", input, err)
	}
	var detail playDetail
	if result.Error == nil {
		if err := json.Unmarshal(result.Detail, &detail); err != nil {
			t.Fatalf("decode detail %s: %v", result.Detail, err)
		}
	}
	return result, detail
}

func TestPlayStreamBySourceID(t *testing.T) {
	_, r, _ := playFixture(t, testSources, config.DefaultMusicGain)
	owner := auth.AuthSession{UserID: "u_owner", Role: auth.RoleOwner, DeviceID: "dev_owner"}

	// Case-insensitive source matching.
	result, detail := invokePlay(t, r, context.Background(), `{"source":"TSF"}`, owner)
	if result.Error != nil {
		t.Fatalf("unexpected error: %+v", result.Error)
	}
	if want := "A tocar TSF."; result.Spoken != want {
		t.Fatalf("spoken = %q, want %q", result.Spoken, want)
	}
	want := playDetail{Kind: "stream", URL: testSources[0].URL, Label: "TSF", CurrentGain: 0.25, DefaultGain: 0.25}
	if detail != want {
		t.Fatalf("detail = %+v, want %+v", detail, want)
	}
}

func TestPlayTrackByQuery(t *testing.T) {
	_, r, track := playFixture(t, testSources, config.DefaultMusicGain)
	owner := auth.AuthSession{UserID: "u_owner", Role: auth.RoleOwner, DeviceID: "dev_owner"}

	result, detail := invokePlay(t, r, context.Background(), `{"query":"fado"}`, owner)
	if result.Error != nil {
		t.Fatalf("unexpected error: %+v", result.Error)
	}
	if want := "A tocar Fado — Amália."; result.Spoken != want {
		t.Fatalf("spoken = %q, want %q", result.Spoken, want)
	}
	if detail.Kind != "track" || !strings.HasPrefix(detail.URL, "/api/music/track/"+track.ID+"?t=") {
		t.Fatalf("detail = %+v, want a track under /api/music/track/%s?t=", detail, track.ID)
	}
	// The URL is played by the browser through audio.src, so it must carry a
	// signed token that proves the actor's device binding.
	parsed, err := url.Parse(detail.URL)
	if err != nil {
		t.Fatalf("parse track url %q: %v", detail.URL, err)
	}
	if err := musiclib.VerifyTrackToken(musiclib.TrackTokenKey(playDataKey), parsed.Query().Get("t"), track.ID, "u_owner", "dev_owner", time.Now()); err != nil {
		t.Fatalf("track token does not verify: %v", err)
	}
	if detail.Title != "Fado" || detail.Artist != "Amália" || detail.Label != "Fado — Amália" {
		t.Fatalf("detail = %+v, want Fado — Amália", detail)
	}
}

func TestPlayTrackWithoutArtistIsQuoted(t *testing.T) {
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "play.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	repo := store.New(db)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "Silêncio.mp3"), []byte("bytes"), 0o644); err != nil {
		t.Fatalf("write track: %v", err)
	}
	r := tools.NewRegistry()
	music.Register(r, music.Config{
		Library: musiclib.Scan(dir), Sources: testSources, DefaultGain: 0.25,
		Store: repo, DataKey: playDataKey,
	})
	owner := auth.AuthSession{UserID: "u_owner", Role: auth.RoleOwner, DeviceID: "dev_owner"}

	result, detail := invokePlay(t, r, context.Background(), `{"query":"silencio"}`, owner)
	if result.Error != nil {
		t.Fatalf("unexpected error: %+v", result.Error)
	}
	if want := "A tocar \"Silêncio\"."; result.Spoken != want {
		t.Fatalf("spoken = %q, want %q", result.Spoken, want)
	}
	if detail.Artist != "" || detail.Label != "Silêncio" {
		t.Fatalf("detail = %+v, want a bare title label", detail)
	}
}

func TestPlaySingleSourceIsTheDefault(t *testing.T) {
	_, r, _ := playFixture(t, testSources[:1], config.DefaultMusicGain)
	owner := auth.AuthSession{UserID: "u_owner", Role: auth.RoleOwner, DeviceID: "dev_owner"}

	result, detail := invokePlay(t, r, context.Background(), `{}`, owner)
	if result.Error != nil {
		t.Fatalf("unexpected error: %+v", result.Error)
	}
	if detail.Kind != "stream" || detail.URL != testSources[0].URL {
		t.Fatalf("detail = %+v, want the lone stream", detail)
	}
}

func TestPlayAmbiguousSourcesAskForOne(t *testing.T) {
	_, r, _ := playFixture(t, testSources, config.DefaultMusicGain)
	owner := auth.AuthSession{UserID: "u_owner", Role: auth.RoleOwner, DeviceID: "dev_owner"}

	result, _ := invokePlay(t, r, context.Background(), `{}`, owner)
	if result.Error == nil || result.Error.Code != "bad_input" {
		t.Fatalf("error = %+v, want bad_input", result.Error)
	}
	for _, want := range []string{"tsf", "comercial", "TSF", "Rádio Comercial"} {
		if !strings.Contains(result.Error.Message, want) && !strings.Contains(result.Spoken, want) {
			t.Fatalf("result = %+v, want %q named", result, want)
		}
	}
}

func TestPlayUnknownSourceNamesValidIDs(t *testing.T) {
	_, r, _ := playFixture(t, testSources, config.DefaultMusicGain)
	owner := auth.AuthSession{UserID: "u_owner", Role: auth.RoleOwner, DeviceID: "dev_owner"}

	result, _ := invokePlay(t, r, context.Background(), `{"source":"antena3"}`, owner)
	if result.Error == nil || result.Error.Code != "bad_input" {
		t.Fatalf("error = %+v, want bad_input", result.Error)
	}
	if !strings.Contains(result.Error.Message, "tsf") || !strings.Contains(result.Error.Message, "comercial") {
		t.Fatalf("message = %q, want the valid source ids", result.Error.Message)
	}
}

func TestPlayUnknownQueryIsNotFound(t *testing.T) {
	_, r, _ := playFixture(t, testSources, config.DefaultMusicGain)
	owner := auth.AuthSession{UserID: "u_owner", Role: auth.RoleOwner, DeviceID: "dev_owner"}

	result, _ := invokePlay(t, r, context.Background(), `{"query":"zzz"}`, owner)
	if result.Error == nil || result.Error.Code != "not_found" {
		t.Fatalf("error = %+v, want not_found", result.Error)
	}
}

func TestPlayShortQueryIsBadInput(t *testing.T) {
	_, r, _ := playFixture(t, testSources, config.DefaultMusicGain)
	owner := auth.AuthSession{UserID: "u_owner", Role: auth.RoleOwner, DeviceID: "dev_owner"}

	result, _ := invokePlay(t, r, context.Background(), `{"query":"a"}`, owner)
	if result.Error == nil || result.Error.Code != "bad_input" {
		t.Fatalf("error = %+v, want bad_input", result.Error)
	}
}

func TestPlayGainNoticeForStoredHighGain(t *testing.T) {
	repo, r, _ := playFixture(t, testSources, config.DefaultMusicGain)
	owner := auth.AuthSession{UserID: "u_owner", Role: auth.RoleOwner, DeviceID: "dev_owner"}
	if err := repo.SetSetting(context.Background(), "u_owner", "music.gain", "0.8"); err != nil {
		t.Fatalf("set gain: %v", err)
	}

	_, detail := invokePlay(t, r, context.Background(), `{"source":"tsf"}`, owner)
	if detail.CurrentGain != 0.8 || detail.DefaultGain != 0.25 || !detail.GainNotice {
		t.Fatalf("detail = %+v, want current 0.8 with a notice", detail)
	}
}

func TestPlayNoNoticeAtStoredDefault(t *testing.T) {
	repo, r, _ := playFixture(t, testSources, config.DefaultMusicGain)
	owner := auth.AuthSession{UserID: "u_owner", Role: auth.RoleOwner, DeviceID: "dev_owner"}
	if err := repo.SetSetting(context.Background(), "u_owner", "music.gain", "0.25"); err != nil {
		t.Fatalf("set gain: %v", err)
	}

	_, detail := invokePlay(t, r, context.Background(), `{"source":"tsf"}`, owner)
	if detail.GainNotice {
		t.Fatalf("detail = %+v, want no notice at the default gain", detail)
	}
}

func TestPlayGuestAlwaysUsesDefaultGain(t *testing.T) {
	_, r, _ := playFixture(t, testSources, config.DefaultMusicGain)
	guest := auth.AuthSession{Role: auth.RoleGuest, DeviceID: "dev_guest"}

	_, detail := invokePlay(t, r, context.Background(), `{"source":"comercial"}`, guest)
	if detail.CurrentGain != 0.25 || detail.DefaultGain != 0.25 || detail.GainNotice {
		t.Fatalf("guest detail = %+v, want the default gain and no notice", detail)
	}
}

func TestPlaySpokenLinesAreBilingual(t *testing.T) {
	_, r, _ := playFixture(t, testSources, config.DefaultMusicGain)
	owner := auth.AuthSession{UserID: "u_owner", Role: auth.RoleOwner, DeviceID: "dev_owner"}
	enCtx := lingo.WithLang(context.Background(), lingo.EN)

	en, _ := invokePlay(t, r, enCtx, `{"source":"tsf"}`, owner)
	if want := "Playing TSF."; en.Spoken != want {
		t.Fatalf("en spoken = %q, want %q", en.Spoken, want)
	}
	pt, _ := invokePlay(t, r, context.Background(), `{"query":"fado"}`, owner)
	if want := "A tocar Fado — Amália."; pt.Spoken != want {
		t.Fatalf("pt spoken = %q, want %q", pt.Spoken, want)
	}
}

func TestStopIsBilingualAndHarmless(t *testing.T) {
	_, r, _ := playFixture(t, testSources, config.DefaultMusicGain)
	owner := auth.AuthSession{UserID: "u_owner", Role: auth.RoleOwner, DeviceID: "dev_owner"}

	result, err := r.Invoke(context.Background(), music.ToolStop, json.RawMessage(`{}`), owner)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if result.Error != nil || result.Confirmation != nil {
		t.Fatalf("result = %+v, want a direct harmless stop", result)
	}
	if want := "Parei a música."; result.Spoken != want {
		t.Fatalf("pt spoken = %q, want %q", result.Spoken, want)
	}
	if got := string(result.Detail); got != `{"action":"stop"}` {
		t.Fatalf("detail = %s, want {\"action\":\"stop\"}", got)
	}

	en, err := r.Invoke(lingo.WithLang(context.Background(), lingo.EN), music.ToolStop, json.RawMessage(`{}`), owner)
	if err != nil {
		t.Fatalf("Invoke EN: %v", err)
	}
	if want := "Stopped the music."; en.Spoken != want {
		t.Fatalf("en spoken = %q, want %q", en.Spoken, want)
	}
}

func TestPlayIsNotConfirmationGated(t *testing.T) {
	_, r, _ := playFixture(t, testSources, config.DefaultMusicGain)
	owner := auth.AuthSession{UserID: "u_owner", Role: auth.RoleOwner, DeviceID: "dev_owner"}
	result, _ := invokePlay(t, r, context.Background(), `{"source":"tsf"}`, owner)
	if result.Confirmation != nil {
		t.Fatalf("confirmation = %+v, want none for a harmless read", result.Confirmation)
	}
}

// TestPlayReportsTheGainJustSet proves a confirmed volume change is what the
// next play reports as currentGain, and that it announces itself.
func TestPlayReportsTheGainJustSet(t *testing.T) {
	_, r, _ := playFixture(t, testSources, config.DefaultMusicGain)
	owner := auth.AuthSession{UserID: "u_owner", Role: auth.RoleOwner, DeviceID: "dev_owner"}
	ctx := context.Background()

	set, err := r.Invoke(ctx, music.ToolSetGain, json.RawMessage(`{"gain":0.8}`), owner)
	if err != nil {
		t.Fatalf("set_gain: %v", err)
	}
	if set.Confirmation == nil {
		t.Fatalf("set_gain result = %+v, want a prompt for the jump", set)
	}
	if _, err := r.Manager().Approve(set.Confirmation.RequestID, owner); err != nil {
		t.Fatalf("Approve: %v", err)
	}

	_, detail := invokePlay(t, r, ctx, `{"source":"tsf"}`, owner)
	if detail.CurrentGain != 0.8 || detail.DefaultGain != 0.25 || !detail.GainNotice {
		t.Fatalf("detail = %+v, want the stored 0.8 with a notice", detail)
	}
}
