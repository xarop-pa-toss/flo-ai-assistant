package music_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/mcp"
)

type fakeSoulbeetCaller struct {
	doc      string
	err      error
	calls    int
	lastUser string
	lastTool string
	lastArgs map[string]any
}

func (f *fakeSoulbeetCaller) Call(_ context.Context, userID, tool string, args map[string]any) (json.RawMessage, error) {
	f.calls++
	f.lastUser = userID
	f.lastTool = tool
	f.lastArgs = args
	if f.err != nil {
		return nil, f.err
	}
	return json.RawMessage(f.doc), nil
}

func TestPlaySearchesLinkedSoulbeetBeforeNavidrome(t *testing.T) {
	var hits int32
	caller := &fakeSoulbeetCaller{doc: `{"ok":true,"songs":[{"song_id":"song-9","title":"Road to Nowhere","artist":"Talking Heads","album":"Little Creatures","duration":260}]}`}
	r := remotePlayFixtureWithSoulbeet(t, remoteSearchBody, &hits, caller)
	owner := auth.AuthSession{UserID: "u_owner", Role: auth.RoleOwner, DeviceID: "dev_owner"}

	result, detail := invokePlay(t, r, context.Background(), `{"query":"once in a lifetime"}`, owner)
	if result.Error != nil {
		t.Fatalf("unexpected error: %+v", result.Error)
	}
	if caller.lastTool != "search_library" || caller.lastUser != "u_owner" {
		t.Fatalf("soulbeet call = user %q tool %q; want owner's search_library", caller.lastUser, caller.lastTool)
	}
	if got := fmt.Sprint(caller.lastArgs["query"]); got != "once in a lifetime" {
		t.Fatalf("soulbeet query = %q; want the spoken query", got)
	}
	if got := fmt.Sprint(caller.lastArgs["kind"]); got != "songs" {
		t.Fatalf("soulbeet kind = %q; want songs", got)
	}
	if detail.Kind != "track" || !strings.HasPrefix(detail.URL, "/api/music/remote/navidrome:song-9?t=") {
		t.Fatalf("detail = %+v, want the linked Soulbeet song", detail)
	}
	if result.Spoken != "A tocar Road to Nowhere — Talking Heads." {
		t.Fatalf("spoken = %q; want the Soulbeet song", result.Spoken)
	}
	if hits != 0 {
		t.Fatalf("navidrome searches = %d; want none when Soulbeet answered", hits)
	}
}

func TestPlayFallsBackToNavidromeWhenSoulbeetIsNotLinked(t *testing.T) {
	var hits int32
	caller := &fakeSoulbeetCaller{err: mcp.ErrNotConnected}
	r := remotePlayFixtureWithSoulbeet(t, remoteSearchBody, &hits, caller)
	owner := auth.AuthSession{UserID: "u_owner", Role: auth.RoleOwner, DeviceID: "dev_owner"}

	_, detail := invokePlay(t, r, context.Background(), `{"query":"once in a lifetime"}`, owner)
	if detail.Kind != "track" || !strings.HasPrefix(detail.URL, "/api/music/remote/navidrome:song-1?t=") {
		t.Fatalf("detail = %+v, want the household server fallback", detail)
	}
	if hits != 1 {
		t.Fatalf("navidrome searches = %d; want one fallback search", hits)
	}
	if caller.calls != 1 {
		t.Fatalf("soulbeet calls = %d; want one attempt before fallback", caller.calls)
	}
}

func TestPlayReportsSoulbeetSearchFailure(t *testing.T) {
	var hits int32
	caller := &fakeSoulbeetCaller{err: errors.New("boom")}
	r := remotePlayFixtureWithSoulbeet(t, remoteSearchBody, &hits, caller)
	owner := auth.AuthSession{UserID: "u_owner", Role: auth.RoleOwner, DeviceID: "dev_owner"}

	result, _ := invokePlay(t, r, context.Background(), `{"query":"once in a lifetime"}`, owner)
	if result.Error == nil || result.Error.Code != "remote_error" {
		t.Fatalf("error = %+v; want remote_error", result.Error)
	}
	if hits != 0 {
		t.Fatalf("navidrome searches = %d; want none when the linked Soulbeet failed", hits)
	}
}

func TestPlayRejectsSoulbeetFailureDocument(t *testing.T) {
	var hits int32
	caller := &fakeSoulbeetCaller{doc: `{"ok":false,"error":{"code":"search_failed","message":"upstream down"}}`}
	r := remotePlayFixtureWithSoulbeet(t, remoteSearchBody, &hits, caller)
	owner := auth.AuthSession{UserID: "u_owner", Role: auth.RoleOwner, DeviceID: "dev_owner"}

	result, _ := invokePlay(t, r, context.Background(), `{"query":"once in a lifetime"}`, owner)
	if result.Error == nil || result.Error.Code != "remote_error" {
		t.Fatalf("error = %+v; want remote_error", result.Error)
	}
	if hits != 0 {
		t.Fatalf("navidrome searches = %d; want none when Soulbeet reported an error", hits)
	}
}
