package music_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools/adapters/music"
)

type findMatches struct {
	Matches struct {
		Stations []json.RawMessage `json:"stations"`
		Artists  []struct {
			Name   string `json:"name"`
			Albums []struct {
				Name   string   `json:"name"`
				Tracks []string `json:"tracks"`
			} `json:"albums"`
		} `json:"artists"`
		Tracks []struct {
			Artist string `json:"artist"`
			Album  string `json:"album"`
			Title  string `json:"title"`
		} `json:"tracks"`
	} `json:"matches"`
	Total int `json:"total"`
}

func invokeFind(t *testing.T, r *tools.Registry, input string) (tools.ToolResult, findMatches) {
	t.Helper()
	result, err := r.Invoke(context.Background(), music.ToolFind, json.RawMessage(input),
		auth.AuthSession{UserID: "u_owner", Role: auth.RoleOwner, DeviceID: "dev_owner"})
	if err != nil {
		t.Fatalf("Invoke find %s: %v", input, err)
	}
	var detail findMatches
	if result.Error == nil {
		if err := json.Unmarshal(result.Detail, &detail); err != nil {
			t.Fatalf("decode find detail %s: %v", result.Detail, err)
		}
	}
	return result, detail
}

func TestFindFiltersLibraryTreeByArtist(t *testing.T) {
	_, r := artistFixture(t)

	result, detail := invokeFind(t, r, `{"artist":"limp bizkit"}`)
	if result.Error != nil {
		t.Fatalf("unexpected error: %+v", result.Error)
	}
	if len(detail.Matches.Artists) != 1 || detail.Matches.Artists[0].Name != "Limp Bizkit" {
		t.Fatalf("artists = %+v, want Limp Bizkit", detail.Matches.Artists)
	}
	albums := detail.Matches.Artists[0].Albums
	if len(albums) != 2 || albums[0].Name != "Chocolate Starfish" || albums[1].Name != "Significant Other" {
		t.Fatalf("albums = %+v, want both albums", albums)
	}
	if len(albums[0].Tracks) != 2 || albums[0].Tracks[0] != "Hot Dog" || albums[0].Tracks[1] != "My Generation" {
		t.Fatalf("tracks = %+v, want Hot Dog and My Generation", albums[0].Tracks)
	}
	if detail.Total != 3 || len(detail.Matches.Tracks) != 3 {
		t.Fatalf("total/tracks = %d/%+v, want three flattened tracks", detail.Total, detail.Matches.Tracks)
	}
	if len(detail.Matches.Stations) != 0 {
		t.Fatalf("stations = %+v, want none", detail.Matches.Stations)
	}
}

func TestFindFiltersLibraryByTrack(t *testing.T) {
	_, r := artistFixture(t)

	result, detail := invokeFind(t, r, `{"track":"hot dog"}`)
	if result.Error != nil {
		t.Fatalf("unexpected error: %+v", result.Error)
	}
	if detail.Total != 1 || len(detail.Matches.Tracks) != 1 || detail.Matches.Tracks[0].Title != "Hot Dog" {
		t.Fatalf("detail = %+v, want only Hot Dog", detail)
	}
	if detail.Matches.Tracks[0].Artist != "Limp Bizkit" || detail.Matches.Tracks[0].Album != "Chocolate Starfish" {
		t.Fatalf("track = %+v, want artist and album", detail.Matches.Tracks[0])
	}
}
