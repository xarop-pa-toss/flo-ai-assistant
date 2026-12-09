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
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/music/somafm"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools/adapters/music"
)

const adapterGoldenSongs = `{"id":"sonicuniverse","songs":[
 {"title":"Story Time","artist":"Marilyn Mazur","album":"All The Birds","date":"1796380995"},
 {"title":"Solar","artist":"Nils Frahm","album":"Spaces","date":"1796380730"}
]}`

func somafmFixture(t *testing.T) (*store.Store, *tools.Registry, *somafm.Catalogue) {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "somafm.sqlite"))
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
	catalogue := somafm.New(somafm.Config{
		Enabled: true,
		SongsFetch: func(context.Context, string) ([]byte, error) {
			return []byte(adapterGoldenSongs), nil
		},
	})
	sources := append(append([]config.MusicSource{}, testSources...), catalogue.Sources()...)
	r := tools.NewRegistry()
	music.Register(r, music.Config{
		Sources:     sources,
		Catalogue:   catalogue,
		DefaultGain: config.DefaultMusicGain,
		Store:       repo,
	})
	return repo, r, catalogue
}

func invokeTool(t *testing.T, r *tools.Registry, ctx context.Context, name, input string, actor auth.AuthSession) (tools.ToolResult, map[string]any) {
	t.Helper()
	result, err := r.Invoke(ctx, name, json.RawMessage(input), actor)
	if err != nil {
		t.Fatalf("Invoke %s: %v", name, err)
	}
	var detail map[string]any
	if len(result.Detail) > 0 {
		if err := json.Unmarshal(result.Detail, &detail); err != nil {
			t.Fatalf("decode detail %s: %v", result.Detail, err)
		}
	}
	return result, detail
}

func TestSomaFMPlayUnambiguousQuerySkipsAlternatives(t *testing.T) {
	// "soul ou jazz" scores 26 for Sonic Universe and 10 for the runner-up, a
	// 16-point lead: offering alternatives would only add cost and noise.
	_, r, _ := somafmFixture(t)
	owner := auth.AuthSession{UserID: "u_owner", Role: auth.RoleOwner, DeviceID: "dev_owner"}

	result, detail := invokeTool(t, r, context.Background(), music.ToolPlay, `{"query":"soul ou jazz"}`, owner)
	if result.Error != nil {
		t.Fatalf("unexpected error: %+v", result.Error)
	}
	if detail["label"] != "Sonic Universe — SomaFM" {
		t.Fatalf("label = %v, want Sonic Universe — SomaFM", detail["label"])
	}
	if detail["url"] != "https://ice5.somafm.com/sonicuniverse-128-mp3" {
		t.Fatalf("url = %v", detail["url"])
	}
	if _, ok := detail["alternatives"]; ok {
		t.Fatalf("alternatives = %v, want none for an unambiguous winner", detail["alternatives"])
	}
	if strings.Contains(result.Spoken, "Também tenho") {
		t.Errorf("spoken = %q, want no alternatives mentioned", result.Spoken)
	}
}

func TestSomaFMPlayNearTieOffersAlternatives(t *testing.T) {
	// Three channels tie at 30 for "chill", so the runner-ups are worth naming.
	_, r, _ := somafmFixture(t)
	owner := auth.AuthSession{UserID: "u_owner", Role: auth.RoleOwner, DeviceID: "dev_owner"}

	result, detail := invokeTool(t, r, context.Background(), music.ToolPlay, `{"query":"chill"}`, owner)
	if result.Error != nil {
		t.Fatalf("unexpected error: %+v", result.Error)
	}
	if label, _ := detail["label"].(string); !strings.HasPrefix(label, "Groove Salad") {
		t.Fatalf("label = %v, want a Groove Salad station", detail["label"])
	}
	alternatives, ok := detail["alternatives"].([]any)
	if !ok || len(alternatives) != 3 {
		t.Fatalf("alternatives = %v, want 3", detail["alternatives"])
	}
	first, _ := alternatives[0].(map[string]any)
	if !strings.HasPrefix(first["id"].(string), "somafm-") {
		t.Fatalf("first alternative = %v, want a station id", first)
	}
	if why, _ := first["why"].(string); !strings.Contains(why, "tags") {
		t.Errorf("why = %q, want tag evidence", why)
	}
	if !strings.Contains(result.Spoken, "Também tenho") {
		t.Errorf("spoken = %q, want the alternatives mentioned", result.Spoken)
	}
}

func TestSomaFMMatchBeatsWeakLocalMatch(t *testing.T) {
	// "drone zone" has no local track; the catalogue must answer it.
	_, r, _ := somafmFixture(t)
	owner := auth.AuthSession{UserID: "u_owner", Role: auth.RoleOwner, DeviceID: "dev_owner"}
	_, detail := invokeTool(t, r, context.Background(), music.ToolPlay, `{"query":"drone zone"}`, owner)
	if detail["url"] != "https://ice5.somafm.com/dronezone-128-mp3" {
		t.Fatalf("url = %v, want dronezone", detail["url"])
	}
}

func TestSomaFMFindListsWithoutPlaying(t *testing.T) {
	_, r, _ := somafmFixture(t)
	owner := auth.AuthSession{UserID: "u_owner", Role: auth.RoleOwner, DeviceID: "dev_owner"}

	result, detail := invokeTool(t, r, context.Background(), music.ToolFind, `{"query":"soul ou jazz"}`, owner)
	if result.Error != nil {
		t.Fatalf("unexpected error: %+v", result.Error)
	}
	results, ok := detail["results"].([]any)
	if !ok || len(results) != 6 {
		t.Fatalf("results = %v, want 6", detail["results"])
	}
	first, _ := results[0].(map[string]any)
	if first["id"] != "somafm-sonicuniverse" || first["mood"] != "jazz eclético" {
		t.Fatalf("first result = %v", first)
	}
	if first["description"] == "" || first["genre"] == "" {
		t.Errorf("description/genre missing: %v", first)
	}
	if _, playing := detail["url"]; playing {
		t.Error("music.find must not return a playback URL")
	}
	if !strings.Contains(result.Spoken, "Tenho") {
		t.Errorf("spoken = %q", result.Spoken)
	}
}

func TestSomaFMFavouritesRoundTrip(t *testing.T) {
	_, r, _ := somafmFixture(t)
	owner := auth.AuthSession{UserID: "u_owner", Role: auth.RoleOwner, DeviceID: "dev_owner"}
	ctx := context.Background()

	if result, _ := invokeTool(t, r, ctx, music.ToolFavourite, `{"source":"somafm-groovesalad"}`, owner); result.Error != nil {
		t.Fatalf("favourite: %+v", result.Error)
	}
	result, detail := invokeTool(t, r, ctx, music.ToolFavourites, `{}`, owner)
	if result.Error != nil {
		t.Fatalf("favourites: %+v", result.Error)
	}
	views, _ := detail["favourites"].([]any)
	if len(views) != 1 {
		t.Fatalf("favourites = %v, want 1", detail["favourites"])
	}
	view, _ := views[0].(map[string]any)
	if view["id"] != "somafm-groovesalad" || view["label"] != "Groove Salad — SomaFM" {
		t.Fatalf("favourite = %v", view)
	}

	_, playDetail := invokeTool(t, r, ctx, music.ToolPlay, `{"favourites":true}`, owner)
	if playDetail["label"] != "Groove Salad — SomaFM" {
		t.Fatalf("random favourite play = %v", playDetail["label"])
	}

	result, unfavDetail := invokeTool(t, r, ctx, music.ToolUnfavourite, `{"source":"somafm-groovesalad"}`, owner)
	if result.Error != nil {
		t.Fatalf("unfavourite: %+v", result.Error)
	}
	if unfavDetail["removed"] != true {
		t.Fatalf("removed = %v", unfavDetail["removed"])
	}
	if result, detail := invokeTool(t, r, ctx, music.ToolFavourites, `{}`, owner); result.Error != nil || len(detail["favourites"].([]any)) != 0 {
		t.Fatalf("favourites after removal = %v (%+v)", detail["favourites"], result.Error)
	}

	// detail.source mirrors src/music/detail.ts: an object with id and label,
	// never a bare id string.
	favResult, favDetail := invokeTool(t, r, ctx, music.ToolFavourite, `{"source":"somafm-sonicuniverse"}`, owner)
	if favResult.Error != nil {
		t.Fatalf("favourite sonicuniverse: %+v", favResult.Error)
	}
	assertSourceObject(t, favDetail, "somafm-sonicuniverse", "Sonic Universe — SomaFM")
}

func TestSomaFMFavouriteToolsDenyGuests(t *testing.T) {
	_, r, _ := somafmFixture(t)
	guest := auth.AuthSession{Role: auth.RoleGuest, DeviceID: "dev_guest"}
	for _, name := range []string{music.ToolFavourite, music.ToolUnfavourite, music.ToolFavourites} {
		result, _ := invokeTool(t, r, context.Background(), name, `{"source":"somafm-groovesalad"}`, guest)
		if result.Error == nil || result.Error.Code != "guest_tool_denied" {
			t.Errorf("%s guest error = %+v, want guest_tool_denied", name, result.Error)
		}
	}
}

func TestSomaFMNowPlaying(t *testing.T) {
	_, r, _ := somafmFixture(t)
	owner := auth.AuthSession{UserID: "u_owner", Role: auth.RoleOwner, DeviceID: "dev_owner"}
	ctx := context.Background()

	result, detail := invokeTool(t, r, ctx, music.ToolNowPlaying, `{"source":"somafm-sonicuniverse"}`, owner)
	if result.Error != nil {
		t.Fatalf("now_playing: %+v", result.Error)
	}
	if want := "A dar agora em Sonic Universe: Marilyn Mazur, Story Time."; result.Spoken != want {
		t.Fatalf("spoken = %q, want %q", result.Spoken, want)
	}
	assertSourceObject(t, detail, "somafm-sonicuniverse", "Sonic Universe — SomaFM")
	now, _ := detail["now"].(map[string]any)
	if now["title"] != "Story Time" || now["artist"] != "Marilyn Mazur" || now["album"] != "All The Birds" {
		t.Fatalf("now = %v", now)
	}
	recent, _ := detail["recent"].([]any)
	if len(recent) != 1 {
		t.Fatalf("recent = %v, want 1", detail["recent"])
	}

	result, detail = invokeTool(t, r, ctx, music.ToolNowPlaying, `{"source":"tsf"}`, owner)
	if result.Error != nil {
		t.Fatalf("tsf now_playing: %+v", result.Error)
	}
	if detail["unsupported"] != true {
		t.Fatalf("unsupported = %v, want true", detail["unsupported"])
	}
	assertSourceObject(t, detail, "tsf", "TSF")
	if !strings.Contains(result.Spoken, "Não consigo saber") {
		t.Errorf("spoken = %q", result.Spoken)
	}
}

func TestSomaFMNowPlayingUpstreamFailureIsTyped(t *testing.T) {
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "somafm.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	catalogue := somafm.New(somafm.Config{
		Enabled: true,
		SongsFetch: func(context.Context, string) ([]byte, error) {
			return nil, somafm.ErrUpstreamUnavailable
		},
	})
	r := tools.NewRegistry()
	music.Register(r, music.Config{Sources: catalogue.Sources(), Catalogue: catalogue, DefaultGain: 0.25, Store: store.New(db)})
	result, _ := invokeTool(t, r, context.Background(), music.ToolNowPlaying, `{"source":"somafm-groovesalad"}`, auth.AuthSession{Role: auth.RoleGuest})
	if result.Error == nil || result.Error.Code != "upstream_unavailable" {
		t.Fatalf("error = %+v, want upstream_unavailable", result.Error)
	}
	if !strings.Contains(result.Spoken, "Groove Salad") {
		t.Errorf("spoken = %q, want the station name", result.Spoken)
	}
}

// assertSourceObject checks the one wire shape every music detail uses for a
// station. A bare string here renders as a missing source in the app.
func assertSourceObject(t *testing.T, detail map[string]any, id, label string) {
	t.Helper()
	source, ok := detail["source"].(map[string]any)
	if !ok {
		t.Fatalf("detail.source = %v, want an object with id and label", detail["source"])
	}
	if source["id"] != id || source["label"] != label {
		t.Fatalf("detail.source = %v, want {id:%q label:%q}", source, id, label)
	}
}

// TestSomaFMGuestNeverSeesLocalTracks is the private-library guard: a guest
// may only ever be offered streams, because local filenames belong to members.
func TestSomaFMGuestNeverSeesLocalTracks(t *testing.T) {
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "guest.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	repo := store.New(db)

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "Soul - Private.mp3"), []byte("bytes"), 0o644); err != nil {
		t.Fatalf("write track: %v", err)
	}
	catalogue := somafm.New(somafm.Config{Enabled: true})
	r := tools.NewRegistry()
	music.Register(r, music.Config{
		Library:     musiclib.NewIndex(dir),
		Sources:     testSources,
		Catalogue:   catalogue,
		DefaultGain: config.DefaultMusicGain,
		Store:       repo,
		DataKey:     playDataKey,
	})
	guest := auth.AuthSession{Role: auth.RoleGuest, DeviceID: "dev_guest"}
	ctx := context.Background()

	// The member does get their own file, which proves the query would match it.
	owner := auth.AuthSession{UserID: "u_owner", Role: auth.RoleOwner, DeviceID: "dev_owner"}
	ownerResult, ownerDetail := invokeTool(t, r, ctx, music.ToolPlay, `{"query":"soul"}`, owner)
	if ownerResult.Error != nil {
		t.Fatalf("owner play: %+v", ownerResult.Error)
	}
	if ownerDetail["kind"] != "track" {
		t.Fatalf("owner play = %v, want the local track to prove the fixture matches", ownerDetail)
	}

	result, detail := invokeTool(t, r, ctx, music.ToolFind, `{"query":"soul"}`, guest)
	if result.Error != nil {
		t.Fatalf("guest find: %+v", result.Error)
	}
	results, _ := detail["results"].([]any)
	if len(results) == 0 {
		t.Fatalf("guest results = %v, want stream stations", detail["results"])
	}
	for _, item := range results {
		row, _ := item.(map[string]any)
		id, _ := row["id"].(string)
		if !strings.HasPrefix(id, "somafm-") {
			t.Fatalf("guest result = %v, want only somafm-* stations", row)
		}
		if strings.Contains(row["label"].(string), "Private") {
			t.Fatalf("guest result leaked a local filename: %v", row)
		}
	}

	// Playing the same query must resolve to a stream, never to the file.
	playResult, playDetail := invokeTool(t, r, ctx, music.ToolPlay, `{"query":"soul"}`, guest)
	if playResult.Error != nil {
		t.Fatalf("guest play: %+v", playResult.Error)
	}
	if playDetail["kind"] != "stream" {
		t.Fatalf("guest play = %v, want a stream", playDetail)
	}
	if url, _ := playDetail["url"].(string); strings.HasPrefix(url, "/api/music/track/") {
		t.Fatalf("guest play url = %q, want a stream URL", url)
	}
}

// TestSomaFMDisabledCatalogueNeverFetches proves FLO_MUSIC_SOMAFM_ENABLED=false
// turns every catalogue answer into not-found and leaves the network alone.
func TestSomaFMDisabledCatalogueNeverFetches(t *testing.T) {
	fetches := 0
	catalogue := somafm.New(somafm.Config{
		Enabled: false,
		SongsFetch: func(context.Context, string) ([]byte, error) {
			fetches++
			return []byte(adapterGoldenSongs), nil
		},
	})
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "disabled.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	r := tools.NewRegistry()
	music.Register(r, music.Config{
		Sources:     testSources,
		Catalogue:   catalogue,
		DefaultGain: config.DefaultMusicGain,
		Store:       store.New(db),
	})
	owner := auth.AuthSession{UserID: "u_owner", Role: auth.RoleOwner, DeviceID: "dev_owner"}

	find, _ := invokeTool(t, r, context.Background(), music.ToolFind, `{"query":"groovesalad"}`, owner)
	if find.Error == nil || find.Error.Code != "not_found" {
		t.Fatalf("find error = %+v, want not_found", find.Error)
	}
	now, _ := invokeTool(t, r, context.Background(), music.ToolNowPlaying, `{"source":"somafm-groovesalad"}`, owner)
	if now.Error == nil || now.Error.Code != "not_found" {
		t.Fatalf("now_playing error = %+v, want not_found", now.Error)
	}
	if fetches != 0 {
		t.Fatalf("songs fetches = %d, want 0 while disabled", fetches)
	}
}
