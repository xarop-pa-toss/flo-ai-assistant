package soulbeet_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools/adapters/soulbeet"
)

func TestWriteToolsAreTypedOnlyAndOwnerOnly(t *testing.T) {
	r := newRegistry(&fakeCaller{})
	want := []string{soulbeet.AcquireTool, soulbeet.PlaylistCreateTool, soulbeet.PlaylistAddTool}
	names := map[string]bool{}
	for _, spec := range r.ToolSpecs(owner) {
		names[spec.Name] = true
	}
	declared := map[string]bool{}
	for _, decl := range r.LiveDeclarations(owner) {
		declared[decl.Name] = true
	}
	for _, name := range want {
		if !names[name] {
			t.Fatalf("owner specs miss %s", name)
		}
		if declared[name] {
			t.Fatalf("%s was advertised to a voice socket", name)
		}
	}
	wife := auth.AuthSession{UserID: "u_wife", Role: auth.RoleWife, DeviceID: "dev_wife"}
	if got := r.ToolSpecs(wife); len(got) != 0 {
		t.Fatalf("wife specs = %d; want none", len(got))
	}
}

func TestAcquireWaitsForTheConfirmationSheet(t *testing.T) {
	caller := &fakeCaller{doc: `{"ok":true,"batch_id":"b1"}`}
	r := newRegistry(caller)
	raw := json.RawMessage(`{"items":[{"artist":"Marrow Choir","title":"O Holy Night"}]}`)
	result, err := r.Invoke(context.Background(), soulbeet.AcquireTool, raw, owner)
	if err != nil {
		t.Fatalf("invoke acquire: %v", err)
	}
	if result.Confirmation == nil {
		t.Fatalf("acquire result = %+v; want a confirmation request", result)
	}
	if caller.lastTool != "" {
		t.Fatalf("server tool %q was called without approval", caller.lastTool)
	}
	approved, err := r.Manager().Approve(result.Confirmation.RequestID, owner)
	if err != nil {
		t.Fatalf("approve acquire: %v", err)
	}
	if approved.Error != nil {
		t.Fatalf("approved acquire error = %+v; want success", approved.Error)
	}
	if caller.lastTool != "ensure_in_library" {
		t.Fatalf("server tool = %q; want ensure_in_library after approval", caller.lastTool)
	}
}

func TestAcquireBuildsTrackAndAlbumItems(t *testing.T) {
	caller := &fakeCaller{doc: `{"ok":true,"batch_id":"b1"}`}
	r := newRegistry(caller)
	raw := json.RawMessage(`{"items":[{"artist":" Marrow Choir ","title":"O Holy Night","album":"Winter Songs","duration_s":263},{"kind":"album","artist":"Marrow Choir","title":"Winter Songs","release_mbid":"rel1"}],"label":" Advent "}`)
	pending, err := r.Invoke(context.Background(), soulbeet.AcquireTool, raw, owner)
	if err != nil {
		t.Fatalf("invoke acquire: %v", err)
	}
	if pending.Confirmation == nil {
		t.Fatalf("acquire result = %+v; want a confirmation request", pending)
	}
	result, err := r.Manager().Approve(pending.Confirmation.RequestID, owner)
	if err != nil {
		t.Fatalf("approve acquire: %v", err)
	}
	if result.Error != nil {
		t.Fatalf("acquire error = %+v; want success", result.Error)
	}
	if caller.lastTool != "ensure_in_library" {
		t.Fatalf("server tool = %q; want ensure_in_library", caller.lastTool)
	}
	items, ok := caller.lastArgs["items"].([]map[string]any)
	if !ok || len(items) != 2 {
		t.Fatalf("items = %#v; want two", caller.lastArgs["items"])
	}
	if items[0]["artist"] != "Marrow Choir" || items[0]["duration_s"] != 263 {
		t.Fatalf("track item = %v; want the trimmed artist and duration", items[0])
	}
	if items[1]["kind"] != "album" || items[1]["release_mbid"] != "rel1" {
		t.Fatalf("album item = %v; want the release id", items[1])
	}
	if caller.lastArgs["label"] != "Advent" {
		t.Fatalf("label = %v; want the trimmed label", caller.lastArgs["label"])
	}
	if result.Spoken != "O Soulbeet começou a descarregar o que faltava." {
		t.Fatalf("spoken = %q; want the batch sentence", result.Spoken)
	}
}

func TestAcquireRejectsIncompleteItemsBeforeTheSheet(t *testing.T) {
	cases := []string{
		`{"items":[]}`,
		`{"items":[{"kind":"album","artist":"A","title":"B"}]}`,
		`{"items":[{"kind":"album","artist":"A","release_mbid":"rel1"}]}`,
		`{"items":[{"kind":"album","artist":"A","album":"B"}]}`,
		`{"items":[{"kind":"mixtape","artist":"A","title":"B"}]}`,
	}
	for _, raw := range cases {
		caller := &fakeCaller{}
		r := newRegistry(caller)
		pending, err := r.Invoke(context.Background(), soulbeet.AcquireTool, json.RawMessage(raw), owner)
		if err != nil {
			t.Fatalf("invoke acquire %s: %v", raw, err)
		}
		if pending.Confirmation != nil {
			t.Fatalf("acquire %s reached the confirmation sheet; want pre-confirmation bad_input", raw)
		}
		if pending.Error == nil || pending.Error.Code != "bad_input" {
			t.Fatalf("acquire %s error = %+v; want bad_input", raw, pending.Error)
		}
		if caller.lastTool != "" {
			t.Fatalf("acquire %s called server tool %q despite invalid input", raw, caller.lastTool)
		}
	}
}

func TestPlaylistCreateRunsWithoutConfirmation(t *testing.T) {
	caller := &fakeCaller{doc: `{"ok":true,"playlist_id":"p9","name":"Advent","song_ids":["s1","s2"]}`}
	r := newRegistry(caller)
	raw := json.RawMessage(`{"name":" Advent ","comment":" Carols ","song_ids":[" s1 ","s2"],"public":true}`)
	result, err := r.Invoke(context.Background(), soulbeet.PlaylistCreateTool, raw, owner)
	if err != nil {
		t.Fatalf("invoke playlist create: %v", err)
	}
	if result.Error != nil {
		t.Fatalf("playlist create error = %+v; want success", result.Error)
	}
	if caller.lastTool != "create_playlist" {
		t.Fatalf("server tool = %q; want create_playlist", caller.lastTool)
	}
	if caller.lastArgs["name"] != "Advent" || caller.lastArgs["comment"] != "Carols" || caller.lastArgs["public"] != true {
		t.Fatalf("create args = %v; want the trimmed fields", caller.lastArgs)
	}
	songIDs, ok := caller.lastArgs["song_ids"].([]string)
	if !ok || len(songIDs) != 2 || songIDs[0] != "s1" {
		t.Fatalf("song_ids = %#v; want the trimmed ids", caller.lastArgs["song_ids"])
	}
	if result.Spoken != "Criei a playlist «Advent» com 2 faixas." {
		t.Fatalf("spoken = %q; want the creation sentence", result.Spoken)
	}
}

func TestPlaylistAddForwardsThePosition(t *testing.T) {
	caller := &fakeCaller{doc: `{"ok":true,"song_ids":["s1","s2","s3"]}`}
	r := newRegistry(caller)
	raw := json.RawMessage(`{"playlist_id":" p1 ","song_ids":["s3"],"position":0}`)
	result, err := r.Invoke(context.Background(), soulbeet.PlaylistAddTool, raw, owner)
	if err != nil {
		t.Fatalf("invoke playlist add: %v", err)
	}
	if result.Error != nil {
		t.Fatalf("playlist add error = %+v; want success", result.Error)
	}
	if caller.lastTool != "add_playlist_tracks" || caller.lastArgs["playlist_id"] != "p1" {
		t.Fatalf("server call = %q %v; want the playlist id", caller.lastTool, caller.lastArgs)
	}
	if position, present := caller.lastArgs["position"]; !present || position != 0 {
		t.Fatalf("position = %v (present %v); want an explicit zero", position, present)
	}
	if result.Spoken != "A playlist tem agora 3 faixas." {
		t.Fatalf("spoken = %q; want the track count", result.Spoken)
	}

	empty, err := r.Invoke(context.Background(), soulbeet.PlaylistAddTool, json.RawMessage(`{"playlist_id":"p1","song_ids":[]}`), owner)
	if err != nil {
		t.Fatalf("invoke empty add: %v", err)
	}
	if empty.Error == nil || empty.Error.Code != "bad_input" {
		t.Fatalf("empty add error = %+v; want bad_input", empty.Error)
	}
}
