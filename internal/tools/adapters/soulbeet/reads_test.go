package soulbeet_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools/adapters/soulbeet"
)

func TestReadToolsAreOwnerOnlyAndVoiceSafe(t *testing.T) {
	r := newRegistry(&fakeCaller{})
	want := []string{
		soulbeet.StatusTool, soulbeet.StatsTool, soulbeet.SearchTool, soulbeet.FindTool,
		soulbeet.AlbumTool, soulbeet.BrowseTool, soulbeet.PlaylistsTool, soulbeet.PlaylistTool,
		soulbeet.StarredTool, soulbeet.HistoryTool,
	}
	specs := map[string]bool{}
	for _, spec := range r.ToolSpecs(owner) {
		specs[spec.Name] = true
	}
	declared := map[string]bool{}
	for _, decl := range r.LiveDeclarations(owner) {
		declared[decl.Name] = true
	}
	for _, name := range want {
		if !specs[name] {
			t.Fatalf("owner specs miss %s", name)
		}
		if !declared[name] {
			t.Fatalf("voice declarations miss the read %s", name)
		}
	}
	wife := auth.AuthSession{UserID: "u_wife", Role: auth.RoleWife, DeviceID: "dev_wife"}
	if got := r.ToolSpecs(wife); len(got) != 0 {
		t.Fatalf("wife specs = %d; want none", len(got))
	}
}

func TestFindBuildsTypedReferences(t *testing.T) {
	caller := &fakeCaller{doc: `{"ok":true,"results":[{"matches":[{"song_id":"s1"}]},{"matches":[]}],"summary":{"requested":2,"succeeded":1,"failed":0,"pending":0}}`}
	r := newRegistry(caller)
	raw := json.RawMessage(`{"references":[{"artist":"  Marrow Choir ","title":"O Holy Night","album":"Winter Songs","duration_s":263},{"artist":"A","title":"B"}]}`)
	result, err := r.Invoke(context.Background(), soulbeet.FindTool, raw, owner)
	if err != nil {
		t.Fatalf("invoke find: %v", err)
	}
	if result.Error != nil {
		t.Fatalf("find error = %+v; want success", result.Error)
	}
	if caller.lastTool != "find_in_library" {
		t.Fatalf("server tool = %q; want find_in_library", caller.lastTool)
	}
	references, ok := caller.lastArgs["references"].([]map[string]any)
	if !ok || len(references) != 2 {
		t.Fatalf("references = %#v; want two typed entries", caller.lastArgs["references"])
	}
	if references[0]["artist"] != "Marrow Choir" || references[0]["duration_s"] != 263 || references[0]["album"] != "Winter Songs" {
		t.Fatalf("first reference = %v; want the trimmed artist and kept details", references[0])
	}
	if _, present := references[1]["album"]; present {
		t.Fatalf("second reference = %v; want omitted empty fields", references[1])
	}
	if result.Spoken != "Encontrei 1 de 2 faixas na biblioteca." {
		t.Fatalf("spoken = %q; want the match count", result.Spoken)
	}
}

func TestFindRejectsEmptyReferences(t *testing.T) {
	r := newRegistry(&fakeCaller{})
	result, err := r.Invoke(context.Background(), soulbeet.FindTool, json.RawMessage(`{"references":[]}`), owner)
	if err != nil {
		t.Fatalf("invoke find: %v", err)
	}
	if result.Error == nil || result.Error.Code != "bad_input" {
		t.Fatalf("empty references error = %+v; want bad_input", result.Error)
	}
}

func TestAlbumForwardsTheIDAndChecksThePageSize(t *testing.T) {
	caller := &fakeCaller{doc: `{"ok":true,"album":{"album_id":"al1","name":"Winter Songs"},"songs":[{},{}]}`}
	r := newRegistry(caller)
	result, err := r.Invoke(context.Background(), soulbeet.AlbumTool, json.RawMessage(`{"album_id":" al1 "}`), owner)
	if err != nil {
		t.Fatalf("invoke album: %v", err)
	}
	if caller.lastTool != "get_library_album" || caller.lastArgs["album_id"] != "al1" {
		t.Fatalf("server call = %q %v; want the album id", caller.lastTool, caller.lastArgs)
	}
	if _, present := caller.lastArgs["limit"]; present {
		t.Fatalf("limit = %v; want it omitted when unset", caller.lastArgs["limit"])
	}
	if result.Spoken != "O álbum «Winter Songs» tem 2 faixas." {
		t.Fatalf("spoken = %q; want the album summary", result.Spoken)
	}

	bad, err := r.Invoke(context.Background(), soulbeet.AlbumTool, json.RawMessage(`{"album_id":"al1","limit":500}`), owner)
	if err != nil {
		t.Fatalf("invoke oversized page: %v", err)
	}
	if bad.Error == nil || bad.Error.Code != "bad_input" {
		t.Fatalf("oversized limit error = %+v; want bad_input", bad.Error)
	}
}

func TestBrowseMapsFiltersAndSorts(t *testing.T) {
	caller := &fakeCaller{doc: `{"ok":true,"kind":"albums","total":7,"albums":[{}]}`}
	r := newRegistry(caller)
	raw := json.RawMessage(`{"kind":"albums","genre":" Jazz ","starred":true,"max_rating":4,"year_from":1970,"sort":"title","limit":10}`)
	result, err := r.Invoke(context.Background(), soulbeet.BrowseTool, raw, owner)
	if err != nil {
		t.Fatalf("invoke browse: %v", err)
	}
	if result.Error != nil {
		t.Fatalf("browse error = %+v; want success", result.Error)
	}
	if caller.lastTool != "browse_library" {
		t.Fatalf("server tool = %q; want browse_library", caller.lastTool)
	}
	if caller.lastArgs["kind"] != "albums" || caller.lastArgs["genre"] != "Jazz" || caller.lastArgs["sort"] != "title" {
		t.Fatalf("browse args = %v; want the filters", caller.lastArgs)
	}
	if caller.lastArgs["starred"] != true || caller.lastArgs["max_rating"] != 4 || caller.lastArgs["year_from"] != 1970 {
		t.Fatalf("browse args = %v; want the flag and bounds", caller.lastArgs)
	}
	if result.Spoken != "Há 7 resultados com esses filtros." {
		t.Fatalf("spoken = %q; want the total", result.Spoken)
	}

	bad, err := r.Invoke(context.Background(), soulbeet.BrowseTool, json.RawMessage(`{"sort":"loudest"}`), owner)
	if err != nil {
		t.Fatalf("invoke bad sort: %v", err)
	}
	if bad.Error == nil || bad.Error.Code != "bad_input" {
		t.Fatalf("bad sort error = %+v; want bad_input", bad.Error)
	}
}

func TestPlaylistAndStarredReadTheirCounts(t *testing.T) {
	caller := &fakeCaller{doc: `{"ok":true,"playlist":{"playlist_id":"p1","name":"Advent"},"entries":[{"position":0}]}`}
	r := newRegistry(caller)
	if _, err := r.Invoke(context.Background(), soulbeet.PlaylistTool, json.RawMessage(`{"playlist_id":"p1"}`), owner); err != nil {
		t.Fatalf("invoke playlist: %v", err)
	}
	if caller.lastTool != "get_playlist" {
		t.Fatalf("server tool = %q; want get_playlist", caller.lastTool)
	}

	caller.doc = `{"ok":true,"songs":[{},{}]}`
	starred, err := r.Invoke(context.Background(), soulbeet.StarredTool, nil, owner)
	if err != nil {
		t.Fatalf("invoke starred: %v", err)
	}
	if caller.lastTool != "list_starred" || caller.lastArgs["kind"] != "songs" {
		t.Fatalf("server call = %q %v; want list_starred songs", caller.lastTool, caller.lastArgs)
	}
	if starred.Spoken != "Tens 2 favoritos." {
		t.Fatalf("spoken = %q; want the starred count", starred.Spoken)
	}
}

func TestStatsAndHistorySpeakTheirTotals(t *testing.T) {
	caller := &fakeCaller{doc: `{"ok":true,"total_tracks":12,"total_albums":3,"total_artists":2}`}
	r := newRegistry(caller)
	stats, err := r.Invoke(context.Background(), soulbeet.StatsTool, nil, owner)
	if err != nil {
		t.Fatalf("invoke stats: %v", err)
	}
	if caller.lastTool != "get_library_stats" {
		t.Fatalf("server tool = %q; want get_library_stats", caller.lastTool)
	}
	if stats.Spoken != "A biblioteca tem 12 faixas, 3 álbuns e 2 artistas." {
		t.Fatalf("spoken = %q; want the library totals", stats.Spoken)
	}

	caller.doc = `{"ok":true,"summary":{"total_plays":41},"recent_plays":[{},{}]}`
	history, err := r.Invoke(context.Background(), soulbeet.HistoryTool, json.RawMessage(`{"include_listenbrainz":false}`), owner)
	if err != nil {
		t.Fatalf("invoke history: %v", err)
	}
	if caller.lastTool != "get_listening_history" {
		t.Fatalf("server tool = %q; want get_listening_history", caller.lastTool)
	}
	if value, present := caller.lastArgs["include_listenbrainz"]; !present || value != false {
		t.Fatalf("include_listenbrainz = %v (present %v); want the explicit false", value, present)
	}
	if history.Spoken != "O histórico tem 41 audições recentes." {
		t.Fatalf("spoken = %q; want the total plays", history.Spoken)
	}
}
