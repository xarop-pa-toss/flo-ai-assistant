package music_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/config"
	musiclib "github.com/xarop-pa-toss/flo-ai-assistant/internal/music"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools/adapters/music"
)

// artistFixture builds a library with an artist that has two albums, a
// single-album artist, and an accented artist/album/track.
func artistFixture(t *testing.T) (*store.Store, *tools.Registry) {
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
	for _, rel := range []string{
		"artists/Limp Bizkit/Chocolate Starfish/Hot Dog.mp3",
		"artists/Limp Bizkit/Chocolate Starfish/My Generation.mp3",
		"artists/Limp Bizkit/Significant Other/Nookie.mp3",
		"artists/Single Artist/Only Album/One.mp3",
		"artists/Amália/Com Que Voz/Fado.mp3",
	} {
		path := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", rel, err)
		}
		if err := os.WriteFile(path, []byte("bytes"), 0o644); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}

	r := tools.NewRegistry()
	music.Register(r, music.Config{
		Library: musiclib.NewIndex(dir), Sources: testSources, DefaultGain: config.DefaultMusicGain,
		Store: repo, DataKey: playDataKey,
	})
	return repo, r
}

type choiceDetail struct {
	Status  string   `json:"status"`
	Kind    string   `json:"kind"`
	Artist  string   `json:"artist"`
	Options []string `json:"options"`
}

func invokeRaw(t *testing.T, r *tools.Registry, input string) (tools.ToolResult, map[string]json.RawMessage) {
	t.Helper()
	result, err := r.Invoke(context.Background(), music.ToolPlay, json.RawMessage(input),
		auth.AuthSession{UserID: "u_owner", Role: auth.RoleOwner, DeviceID: "dev_owner"})
	if err != nil {
		t.Fatalf("Invoke %s: %v", input, err)
	}
	detail := map[string]json.RawMessage{}
	if result.Error == nil && len(result.Detail) > 0 {
		if err := json.Unmarshal(result.Detail, &detail); err != nil {
			t.Fatalf("decode detail %s: %v", result.Detail, err)
		}
	}
	return result, detail
}

func decodeChoice(t *testing.T, detail map[string]json.RawMessage) choiceDetail {
	t.Helper()
	raw, err := json.Marshal(detail)
	if err != nil {
		t.Fatalf("marshal detail: %v", err)
	}
	var choice choiceDetail
	if err := json.Unmarshal(raw, &choice); err != nil {
		t.Fatalf("decode choice %s: %v", raw, err)
	}
	return choice
}

func TestPlayArtistWithTwoAlbumsNeedsChoice(t *testing.T) {
	_, r := artistFixture(t)

	result, detail := invokeRaw(t, r, `{"artist":"limp bizkit"}`)
	if result.Error != nil {
		t.Fatalf("unexpected error: %+v", result.Error)
	}
	choice := decodeChoice(t, detail)
	if choice.Status != "needs_choice" || choice.Kind != "album" || choice.Artist != "Limp Bizkit" {
		t.Fatalf("detail = %+v, want needs_choice album for Limp Bizkit", choice)
	}
	if len(choice.Options) != 2 || choice.Options[0] != "Chocolate Starfish" || choice.Options[1] != "Significant Other" {
		t.Fatalf("options = %+v, want both albums", choice.Options)
	}
	if _, playing := detail["url"]; playing {
		t.Fatalf("detail has a url; the ambiguous call must not play: %s", result.Detail)
	}
	for _, want := range []string{"Chocolate Starfish", "Significant Other", "Qual queres ouvir", "dois álbuns"} {
		if !strings.Contains(result.Spoken, want) {
			t.Fatalf("spoken = %q, want %q", result.Spoken, want)
		}
	}
}

func TestPlayArtistWithAlbumPlays(t *testing.T) {
	_, r := artistFixture(t)

	result, detail := invokeRaw(t, r, `{"artist":"Limp Bizkit","album":"significant other"}`)
	if result.Error != nil {
		t.Fatalf("unexpected error: %+v", result.Error)
	}
	choice := decodeChoice(t, detail)
	if choice.Status != "" || choice.Kind != "track" {
		t.Fatalf("detail = %+v, want a playing track", choice)
	}
	if got := string(detail["title"]); got != `"Nookie"` {
		t.Fatalf("title = %s, want Nookie (first track of the album)", got)
	}
	if got := string(detail["artist"]); got != `"Limp Bizkit"` {
		t.Fatalf("artist = %s, want Limp Bizkit", got)
	}
	if !strings.HasPrefix(string(detail["url"]), `"/api/music/track/`) {
		t.Fatalf("url = %s, want a signed track URL", detail["url"])
	}
}

func TestPlayUnknownAlbumListsRealAlbums(t *testing.T) {
	_, r := artistFixture(t)

	result, _ := invokeRaw(t, r, `{"artist":"Limp Bizkit","album":"Nope"}`)
	if result.Error == nil || result.Error.Code != "not_found" {
		t.Fatalf("error = %+v, want not_found", result.Error)
	}
	for _, want := range []string{"Chocolate Starfish", "Significant Other"} {
		if !strings.Contains(result.Spoken, want) {
			t.Fatalf("spoken = %q, want %q", result.Spoken, want)
		}
	}
}

func TestPlaySingleAlbumArtistPlaysDirectly(t *testing.T) {
	_, r := artistFixture(t)

	result, detail := invokeRaw(t, r, `{"artist":"Single Artist"}`)
	if result.Error != nil {
		t.Fatalf("unexpected error: %+v", result.Error)
	}
	if got := string(detail["title"]); got != `"One"` {
		t.Fatalf("title = %s, want One", got)
	}
}

func TestPlayQueryArtistNeedsChoice(t *testing.T) {
	_, r := artistFixture(t)

	result, detail := invokeRaw(t, r, `{"query":"Limp Bizkit"}`)
	if result.Error != nil {
		t.Fatalf("unexpected error: %+v", result.Error)
	}
	choice := decodeChoice(t, detail)
	if choice.Status != "needs_choice" || choice.Kind != "album" {
		t.Fatalf("detail = %+v, want needs_choice album", choice)
	}
}

func TestPlayArtistAlbumTrackIsAccentAndCaseInsensitive(t *testing.T) {
	_, r := artistFixture(t)

	result, detail := invokeRaw(t, r, `{"artist":"AMALIA","album":"com que voz","track":"FADO"}`)
	if result.Error != nil {
		t.Fatalf("unexpected error: %+v", result.Error)
	}
	if got := string(detail["title"]); got != `"Fado"` {
		t.Fatalf("title = %s, want Fado", got)
	}
}

func TestPlayNamedTrackUsesRequestedTrack(t *testing.T) {
	_, r := artistFixture(t)

	result, detail := invokeRaw(t, r, `{"artist":"Limp Bizkit","album":"Chocolate Starfish","track":"my generation"}`)
	if result.Error != nil {
		t.Fatalf("unexpected error: %+v", result.Error)
	}
	if got := string(detail["title"]); got != `"My Generation"` {
		t.Fatalf("title = %s, want My Generation", got)
	}
}
