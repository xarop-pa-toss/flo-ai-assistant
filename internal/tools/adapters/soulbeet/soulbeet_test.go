package soulbeet_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/lingo"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/mcp"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools/adapters/soulbeet"
)

var owner = auth.AuthSession{UserID: "u_owner", Role: auth.RoleOwner, DeviceID: "dev_owner"}

// fakeCaller records the last call and answers with a canned document.
type fakeCaller struct {
	doc      string
	err      error
	lastTool string
	lastArgs map[string]any
	lastUser string
}

func (f *fakeCaller) Call(_ context.Context, userID, tool string, args map[string]any) (json.RawMessage, error) {
	f.lastUser = userID
	f.lastTool = tool
	f.lastArgs = args
	if f.err != nil {
		return nil, f.err
	}
	if f.doc == "" {
		return json.RawMessage(`{"ok":true}`), nil
	}
	return json.RawMessage(f.doc), nil
}

func newRegistry(caller soulbeet.Caller) *tools.Registry {
	r := tools.NewRegistry()
	soulbeet.Register(r, caller, nil)
	return r
}

func newRegistryWithCorrector(caller soulbeet.Caller, corrector soulbeet.ArtistCorrector) *tools.Registry {
	r := tools.NewRegistry()
	soulbeet.Register(r, caller, corrector)
	return r
}

// fixedCorrector answers every query with one canned artist spelling.
type fixedCorrector struct {
	corrected string
	ok        bool
}

func (f fixedCorrector) CorrectArtist(context.Context, string) (string, bool) {
	return f.corrected, f.ok
}

func TestRegisterSkipsWithoutACaller(t *testing.T) {
	r := newRegistry(nil)
	if specs := r.ToolSpecs(owner); len(specs) != 0 {
		t.Fatalf("tool specs = %d; want none for a nil caller", len(specs))
	}
}

func TestToolsAreRegisteredForTheOwnerOnly(t *testing.T) {
	r := newRegistry(&fakeCaller{})
	specs := r.ToolSpecs(owner)
	names := map[string]bool{}
	for _, spec := range specs {
		names[spec.Name] = true
	}
	for _, want := range []string{soulbeet.StatusTool, soulbeet.SearchTool, soulbeet.PlaylistsTool, soulbeet.MusicSearchTool, soulbeet.ReleaseTool} {
		if !names[want] {
			t.Fatalf("owner specs = %v; want %s", names, want)
		}
	}
	wife := auth.AuthSession{UserID: "u_wife", Role: auth.RoleWife, DeviceID: "dev_wife"}
	if specs := r.ToolSpecs(wife); len(specs) != 0 {
		t.Fatalf("wife specs = %d; want none", len(specs))
	}
	if specs := r.ToolSpecs(auth.AuthSession{UserID: "u_guest", Role: auth.RoleGuest}); len(specs) != 0 {
		t.Fatalf("guest specs = %d; want none", len(specs))
	}
	result, err := r.Invoke(context.Background(), soulbeet.StatusTool, nil, wife)
	if err != nil {
		t.Fatalf("invoke as wife: %v", err)
	}
	if result.Error == nil || result.Error.Code != "unauthorized" {
		t.Fatalf("wife invoke result = %+v; want unauthorized", result.Error)
	}
}

func TestStatusCallsGetStatusWithoutArguments(t *testing.T) {
	caller := &fakeCaller{doc: `{"ok":true,"download_backend":{"online":true},"navidrome":{"connected":true}}`}
	r := newRegistry(caller)
	result, err := r.Invoke(context.Background(), soulbeet.StatusTool, nil, owner)
	if err != nil {
		t.Fatalf("invoke status: %v", err)
	}
	if result.Error != nil {
		t.Fatalf("status error = %+v; want success", result.Error)
	}
	if caller.lastTool != "get_status" || len(caller.lastArgs) != 0 {
		t.Fatalf("server call = %q %v; want get_status with no args", caller.lastTool, caller.lastArgs)
	}
	if caller.lastUser != "u_owner" {
		t.Fatalf("server call user = %q; want the acting owner", caller.lastUser)
	}
	if result.Spoken != "O Soulbeet está ligado: os downloads estão online, o Navidrome está ligado." {
		t.Fatalf("spoken = %q; want the Portuguese status summary", result.Spoken)
	}
	if string(result.Detail) != caller.doc {
		t.Fatalf("detail = %s; want the server document unchanged", result.Detail)
	}
}

func TestStatusSpeaksTheFailures(t *testing.T) {
	caller := &fakeCaller{doc: `{"ok":true,"download_backend":{"online":false},"navidrome":{"connected":false}}`}
	r := newRegistry(caller)
	ctx := lingo.WithLang(context.Background(), lingo.EN)
	result, err := r.Invoke(ctx, soulbeet.StatusTool, nil, owner)
	if err != nil {
		t.Fatalf("invoke status: %v", err)
	}
	if result.Spoken != "Soulbeet is linked: downloads are offline, Navidrome is not answering." {
		t.Fatalf("spoken = %q; want the English offline summary", result.Spoken)
	}
}

func TestSearchForwardsValidatedArguments(t *testing.T) {
	caller := &fakeCaller{doc: `{"ok":true,"query":"amalia","kind":"albums","albums":[{},{}],"cursor":null}`}
	r := newRegistry(caller)
	raw, _ := json.Marshal(map[string]any{"query": "  amalia  ", "kind": "albums", "limit": 5})
	result, err := r.Invoke(context.Background(), soulbeet.SearchTool, raw, owner)
	if err != nil {
		t.Fatalf("invoke search: %v", err)
	}
	if result.Error != nil {
		t.Fatalf("search error = %+v; want success", result.Error)
	}
	if caller.lastTool != "search_library" {
		t.Fatalf("server tool = %q; want search_library", caller.lastTool)
	}
	if caller.lastArgs["query"] != "amalia" || caller.lastArgs["kind"] != "albums" || caller.lastArgs["limit"] != 5 {
		t.Fatalf("server args = %v; want the trimmed query, kind and limit", caller.lastArgs)
	}
	if result.Spoken != "Encontrei 2 resultados para «amalia»." {
		t.Fatalf("spoken = %q; want the count summary", result.Spoken)
	}
}

func TestSearchDefaultsToSongsAndRejectsBadInput(t *testing.T) {
	caller := &fakeCaller{doc: `{"ok":true,"songs":[]}`}
	r := newRegistry(caller)
	raw, _ := json.Marshal(map[string]any{"query": "zeca"})
	if _, err := r.Invoke(context.Background(), soulbeet.SearchTool, raw, owner); err != nil {
		t.Fatalf("invoke search: %v", err)
	}
	if caller.lastArgs["kind"] != "songs" {
		t.Fatalf("kind = %v; want the songs default", caller.lastArgs["kind"])
	}
	if _, ok := caller.lastArgs["limit"]; ok {
		t.Fatalf("limit = %v; want it omitted when unset", caller.lastArgs["limit"])
	}

	result, err := r.Invoke(context.Background(), soulbeet.SearchTool, json.RawMessage(`{"query":"zeca","kind":"videos"}`), owner)
	if err != nil {
		t.Fatalf("invoke bad kind: %v", err)
	}
	if result.Error == nil || result.Error.Code != "bad_input" {
		t.Fatalf("bad kind error = %+v; want bad_input", result.Error)
	}

	blank, err := r.Invoke(context.Background(), soulbeet.SearchTool, json.RawMessage(`{"query":"   "}`), owner)
	if err != nil {
		t.Fatalf("invoke blank query: %v", err)
	}
	if blank.Error == nil || blank.Error.Code != "bad_input" {
		t.Fatalf("blank query error = %+v; want bad_input", blank.Error)
	}
}

func TestPlaylistsSummarisesTheCollection(t *testing.T) {
	caller := &fakeCaller{doc: `{"ok":true,"playlists":[{"playlist_id":"p1"}]}`}
	r := newRegistry(caller)
	result, err := r.Invoke(context.Background(), soulbeet.PlaylistsTool, nil, owner)
	if err != nil {
		t.Fatalf("invoke playlists: %v", err)
	}
	if caller.lastTool != "list_playlists" || len(caller.lastArgs) != 0 {
		t.Fatalf("server call = %q %v; want list_playlists", caller.lastTool, caller.lastArgs)
	}
	if result.Spoken != "Tens 1 playlist no Soulbeet." {
		t.Fatalf("spoken = %q; want the singular summary", result.Spoken)
	}
}

func TestFailedDocumentBecomesATypedErrorWithTheServerDetail(t *testing.T) {
	doc := `{"ok":false,"error":{"code":"downloader_offline","stage":"queue","message":"slskd is offline","user_action":{"code":"open_settings","what":"Open the downloads settings"}},"next":[{"tool":"get_status","args":{}}]}`
	caller := &fakeCaller{doc: doc}
	r := newRegistry(caller)
	result, err := r.Invoke(context.Background(), soulbeet.StatusTool, nil, owner)
	if err != nil {
		t.Fatalf("invoke status: %v", err)
	}
	if result.Error == nil || result.Error.Code != "downloader_offline" {
		t.Fatalf("result error = %+v; want the server's own code", result.Error)
	}
	if !strings.Contains(result.Error.Message, "downloader_offline") || !strings.Contains(result.Error.Message, "slskd is offline") {
		t.Fatalf("error message = %q; want the code and server message", result.Error.Message)
	}
	if string(result.Detail) != doc {
		t.Fatalf("detail = %s; want the failure document kept for the UI", result.Detail)
	}
}

func TestTransportFailuresMapToSpokenNextSteps(t *testing.T) {
	cases := []struct {
		name string
		err  error
		code string
	}{{
		name: "not connected", err: mcp.ErrNotConnected, code: "soulbeet_not_connected",
	}, {
		name: "disabled", err: mcp.ErrDisabled, code: "soulbeet_not_connected",
	}, {
		name: "reconnect", err: mcp.ErrUnusable, code: "mcp_reauth_required",
	}, {
		name: "unreachable", err: errors.New("mcp: dial tcp: connection refused"), code: "soulbeet_unavailable",
	}}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newRegistry(&fakeCaller{err: tc.err})
			result, err := r.Invoke(context.Background(), soulbeet.StatusTool, nil, owner)
			if err != nil {
				t.Fatalf("invoke: %v", err)
			}
			if result.Error == nil || result.Error.Code != tc.code {
				t.Fatalf("error = %+v; want code %s", result.Error, tc.code)
			}
			if result.Spoken == "" {
				t.Fatal("failure carries no spoken summary")
			}
		})
	}
}

func TestUnreadableDocumentIsAnError(t *testing.T) {
	r := newRegistry(&fakeCaller{doc: `not json`})
	result, err := r.Invoke(context.Background(), soulbeet.StatusTool, nil, owner)
	if err != nil {
		t.Fatalf("invoke: %v", err)
	}
	if result.Error == nil || result.Error.Code != "soulbeet_invalid_response" {
		t.Fatalf("error = %+v; want soulbeet_invalid_response", result.Error)
	}
}

func TestSchemaRejectsUnknownKindBeforeTheServer(t *testing.T) {
	caller := &fakeCaller{}
	r := newRegistry(caller)
	if _, err := r.Invoke(context.Background(), soulbeet.SearchTool, json.RawMessage(`{"query":"x","kind":"videos"}`), owner); err != nil {
		t.Fatalf("invoke: %v", err)
	}
	if caller.lastTool != "" {
		t.Fatalf("server was called with %q despite the schema enum", caller.lastTool)
	}
}

func TestOversizedDetailIsCompactedButStillCounted(t *testing.T) {
	songs := make([]map[string]any, 60)
	for i := range songs {
		songs[i] = map[string]any{"id": i, "title": strings.Repeat("x", 200)}
	}
	doc, err := json.Marshal(map[string]any{"ok": true, "query": "zeca", "songs": songs})
	if err != nil {
		t.Fatalf("marshal document: %v", err)
	}
	if len(doc) <= 8<<10 {
		t.Fatalf("document is only %d bytes; the cap would not be exercised", len(doc))
	}
	r := newRegistry(&fakeCaller{doc: string(doc)})
	result, err := r.Invoke(context.Background(), soulbeet.SearchTool, json.RawMessage(`{"query":"zeca"}`), owner)
	if err != nil {
		t.Fatalf("invoke search: %v", err)
	}
	if result.Error != nil {
		t.Fatalf("search error = %+v; want success", result.Error)
	}
	if result.Spoken != "Encontrei 60 resultados para «zeca»." {
		t.Fatalf("spoken = %q; want the full count despite the compaction", result.Spoken)
	}
	var compact struct {
		OK    bool `json:"ok"`
		Songs []struct {
			ID    any    `json:"id"`
			Title string `json:"title"`
		} `json:"songs"`
	}
	if err := json.Unmarshal(result.Detail, &compact); err != nil {
		t.Fatalf("detail is not valid JSON: %v (%s)", err, result.Detail)
	}
	if !compact.OK || len(compact.Songs) == 0 {
		t.Fatalf("detail = %s; want compact songs preserving ids", result.Detail)
	}
	if compact.Songs[0].ID != float64(0) || compact.Songs[0].Title == "" {
		t.Fatalf("first compact song = %+v; want id and title", compact.Songs[0])
	}
	if len(result.Detail) > 2<<10 {
		t.Fatalf("detail = %d bytes; want at most 2048", len(result.Detail))
	}
}

func TestMusicSearchForwardsMetadataArgsAndKeepsMBIDs(t *testing.T) {
	doc := `{"ok":true,"kind":"release","query":"Blue","releases":[{"id":"rel-id","release_mbid":"11111111-2222-3333-4444-555555555555","title":"Blue","artist":"Joni Mitchell","date":"1971-06-22","release_types":["Album","Digital Media"],"notes":"` + strings.Repeat("x", 2200) + `","drops":"not allowed"}],"left_out":[{"title":"x"}]}`
	caller := &fakeCaller{doc: doc}
	r := newRegistry(caller)
	raw := json.RawMessage(`{"kind":"release","query":"Blue","artist":"Joni Mitchell","limit":5,"cursor":"next"}`)
	result, err := r.Invoke(context.Background(), soulbeet.MusicSearchTool, raw, owner)
	if err != nil {
		t.Fatalf("invoke search_music: %v", err)
	}
	if result.Error != nil {
		t.Fatalf("search_music error = %+v; want success", result.Error)
	}
	if caller.lastTool != "search_music" {
		t.Fatalf("server tool = %q; want search_music", caller.lastTool)
	}
	if caller.lastArgs["kind"] != "release" || caller.lastArgs["query"] != "Blue" || caller.lastArgs["artist"] != "Joni Mitchell" || caller.lastArgs["limit"] != 5 || caller.lastArgs["cursor"] != "next" {
		t.Fatalf("server args = %v; want the metadata search fields", caller.lastArgs)
	}
	if result.Spoken != "Encontrei 1 resultado na MusicBrainz para «Blue»." {
		t.Fatalf("spoken = %q; want the result count", result.Spoken)
	}
	var compact struct {
		Releases []map[string]any `json:"releases"`
	}
	if err := json.Unmarshal(result.Detail, &compact); err != nil {
		t.Fatalf("detail is not valid JSON: %v (%s)", err, result.Detail)
	}
	if len(compact.Releases) != 1 {
		t.Fatalf("releases = %v; want one compact release", compact.Releases)
	}
	release := compact.Releases[0]
	if release["release_mbid"] != "11111111-2222-3333-4444-555555555555" || release["title"] != "Blue" {
		t.Fatalf("release = %v; want title and release_mbid", release)
	}
	if _, ok := release["drops"]; ok {
		t.Fatalf("release = %v; want unknown fields dropped", release)
	}
}

func TestReleaseForwardsTheIDAndKeepsTrackRecordingMBIDs(t *testing.T) {
	doc := `{"ok":true,"release":{"id":"rel-id","mbid":"11111111-2222-3333-4444-555555555555","title":"Blue","artist":"Joni Mitchell","notes":"` + strings.Repeat("x", 2200) + `"},"tracks":[{"position":1,"recording_mbid":"aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee","title":"All I Want","artist":"Joni Mitchell","duration_s":213,"drops":"not allowed"}]}`
	caller := &fakeCaller{doc: doc}
	r := newRegistry(caller)
	result, err := r.Invoke(context.Background(), soulbeet.ReleaseTool, json.RawMessage(`{"release_id":"11111111-2222-3333-4444-555555555555","limit":10}`), owner)
	if err != nil {
		t.Fatalf("invoke get_release: %v", err)
	}
	if result.Error != nil {
		t.Fatalf("get_release error = %+v; want success", result.Error)
	}
	if caller.lastTool != "get_release" || caller.lastArgs["release_id"] != "11111111-2222-3333-4444-555555555555" || caller.lastArgs["limit"] != 10 {
		t.Fatalf("server call = %q %v; want get_release with release_id and limit", caller.lastTool, caller.lastArgs)
	}
	if result.Spoken != "O álbum «Blue» tem 1 faixa." {
		t.Fatalf("spoken = %q; want the singular track summary", result.Spoken)
	}
	var compact struct {
		Tracks []map[string]any `json:"tracks"`
	}
	if err := json.Unmarshal(result.Detail, &compact); err != nil {
		t.Fatalf("detail is not valid JSON: %v (%s)", err, result.Detail)
	}
	if len(compact.Tracks) != 1 || compact.Tracks[0]["recording_mbid"] != "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee" {
		t.Fatalf("tracks = %v; want the recording MBID", compact.Tracks)
	}
	if _, ok := compact.Tracks[0]["drops"]; ok {
		t.Fatalf("track = %v; want unknown fields dropped", compact.Tracks[0])
	}
}

func TestFailedDocumentWithoutACodeFallsBackToTheAdapterCode(t *testing.T) {
	r := newRegistry(&fakeCaller{doc: `{"ok":false,"error":{"message":"something broke"}}`})
	result, err := r.Invoke(context.Background(), soulbeet.PlaylistsTool, nil, owner)
	if err != nil {
		t.Fatalf("invoke playlists: %v", err)
	}
	if result.Error == nil || result.Error.Code != "soulbeet_tool_error" {
		t.Fatalf("error = %+v; want the adapter fallback code", result.Error)
	}
}

// sequencedCaller records every query and answers only the canonical one.
type sequencedCaller struct {
	queries []string
}

func (s *sequencedCaller) Call(_ context.Context, _ string, tool string, args map[string]any) (json.RawMessage, error) {
	query, _ := args["query"].(string)
	if artist, ok := args["artist"].(string); ok {
		query = artist
	}
	s.queries = append(s.queries, tool+":"+query)
	if query == "C-Mon & Kypski" {
		if tool == "search_music" {
			return json.RawMessage(`{"ok":true,"artists":[{"name":"C-Mon & Kypski"}]}`), nil
		}
		return json.RawMessage(`{"ok":true,"songs":[{"id":"s1","title":"Shalom","artist":"C-Mon & Kypski"}]}`), nil
	}
	if tool == "search_music" {
		return json.RawMessage(`{"ok":true,"artists":[]}`), nil
	}
	return json.RawMessage(`{"ok":true,"songs":[]}`), nil
}

func TestSearchRetriesWithTheCorrectedArtist(t *testing.T) {
	caller := &sequencedCaller{}
	r := newRegistryWithCorrector(caller, fixedCorrector{corrected: "C-Mon & Kypski", ok: true})
	result, err := r.Invoke(context.Background(), soulbeet.SearchTool, json.RawMessage(`{"query":"C'Mon & Kipsky"}`), owner)
	if err != nil {
		t.Fatalf("invoke search: %v", err)
	}
	if result.Error != nil {
		t.Fatalf("search error = %+v; want success", result.Error)
	}
	if result.Spoken != "Encontrei 1 resultado para «C'Mon & Kipsky»." {
		t.Fatalf("spoken = %q; want the corrected result summary", result.Spoken)
	}
	if len(caller.queries) != 2 || caller.queries[0] != "search_library:C'Mon & Kipsky" || caller.queries[1] != "search_library:C-Mon & Kypski" {
		t.Fatalf("calls = %v; want the spoken query then the corrected one", caller.queries)
	}
}

func TestSearchMusicRetriesWithTheCorrectedArtist(t *testing.T) {
	caller := &sequencedCaller{}
	r := newRegistryWithCorrector(caller, fixedCorrector{corrected: "C-Mon & Kypski", ok: true})
	result, err := r.Invoke(context.Background(), soulbeet.MusicSearchTool, json.RawMessage(`{"kind":"artist","artist":"C'Mon & Kipsky"}`), owner)
	if err != nil {
		t.Fatalf("invoke search_music: %v", err)
	}
	if result.Error != nil {
		t.Fatalf("search_music error = %+v; want success", result.Error)
	}
	if len(caller.queries) != 2 || caller.queries[0] != "search_music:C'Mon & Kipsky" || caller.queries[1] != "search_music:C-Mon & Kypski" {
		t.Fatalf("calls = %v; want a corrected retry on search_music", caller.queries)
	}
}

func TestSearchWithoutCorrectionDoesNotRetry(t *testing.T) {
	caller := &sequencedCaller{}
	r := newRegistry(caller)
	if _, err := r.Invoke(context.Background(), soulbeet.SearchTool, json.RawMessage(`{"query":"C'Mon & Kipsky"}`), owner); err != nil {
		t.Fatalf("invoke search: %v", err)
	}
	if len(caller.queries) != 1 {
		t.Fatalf("calls = %v; want no retry without a corrector", caller.queries)
	}
}
