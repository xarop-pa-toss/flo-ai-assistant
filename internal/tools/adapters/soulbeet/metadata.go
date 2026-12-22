package soulbeet

import (
	"context"
	"fmt"
	"strings"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/lingo"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools/adapters/adaptutil"
)

// Tool names for the MusicBrainz metadata reads. They are owner-only and
// voice-safe reads; acquisition remains behind the typed confirmation sheet.
const (
	MusicSearchTool = "soulbeet.search_music"
	ReleaseTool     = "soulbeet.release"
)

// registerMetadataReads adds the MusicBrainz reads needed to turn a missing
// album or track into the exact MBID references ensure_in_library expects.
func registerMetadataReads(r *tools.Registry, caller Caller, corrector ArtistCorrector) {
	search := &musicSearchTool{caller: caller, corrector: corrector}
	tools.Register(r, search, tools.Spec{
		Name:        MusicSearchTool,
		Description: "Search MusicBrainz for releases (albums), recordings (tracks) or artists before downloading. Use kind=release with query and artist (or kind=recording) to find the release_mbid or recording_mbid needed by soulbeet.acquire. Reads metadata only; it does not search the household library.",
		OwnerOnly:   true,
		Schema: map[string]any{
			"type":     "object",
			"required": []any{"kind"},
			"properties": map[string]any{
				"kind": map[string]any{
					"type":        "string",
					"enum":        []any{"release", "recording", "artist"},
					"description": "release for albums, recording for tracks, artist for names.",
				},
				"query":       map[string]any{"type": "string"},
				"artist":      map[string]any{"type": "string"},
				"artist_mbid": map[string]any{"type": "string"},
				"limit":       map[string]any{"type": "integer", "minimum": 1, "maximum": 25},
				"cursor":      map[string]any{"type": "string"},
			},
		},
	})
	release := &releaseTool{caller: caller}
	tools.Register(r, release, tools.Spec{
		Name:        ReleaseTool,
		Description: "Show one MusicBrainz release and its track list, from the release_mbid soulbeet.search_music returned.",
		OwnerOnly:   true,
		Schema: map[string]any{
			"type":     "object",
			"required": []any{"release_id"},
			"properties": map[string]any{
				"release_id": map[string]any{"type": "string"},
				"limit":      map[string]any{"type": "integer", "minimum": 1, "maximum": 100},
				"cursor":     map[string]any{"type": "string"},
			},
		},
	})
}

// MusicSearchInput is the typed input for soulbeet.search_music.
type MusicSearchInput struct {
	Kind       string `json:"kind"`
	Query      string `json:"query"`
	Artist     string `json:"artist"`
	ArtistMBID string `json:"artist_mbid"`
	Limit      int    `json:"limit"`
	Cursor     string `json:"cursor"`
}

type musicSearchTool struct {
	caller    Caller
	corrector ArtistCorrector
}

func (*musicSearchTool) Name() string { return MusicSearchTool }

func (t *musicSearchTool) Run(ctx context.Context, in MusicSearchInput, actor auth.AuthSession) (tools.ToolResult, error) {
	lang := lingo.FromContext(ctx)
	kind := strings.TrimSpace(in.Kind)
	switch kind {
	case "release", "recording", "artist":
	default:
		return adaptutil.BadInput(lang, MusicSearchTool, "kind must be release, recording or artist"), nil
	}
	args, ok := pageArgs(in.Limit, 1, 25, in.Cursor)
	if !ok {
		return adaptutil.BadInput(lang, MusicSearchTool, "limit must be 1 to 25 and cursor at most 500 characters"), nil
	}
	args["kind"] = kind
	if query := strings.TrimSpace(in.Query); query != "" {
		if len([]rune(query)) > adaptutil.MaxInputRunes {
			return adaptutil.BadInput(lang, MusicSearchTool, fmt.Sprintf("query must be at most %d characters", adaptutil.MaxInputRunes)), nil
		}
		args["query"] = query
	}
	if artist := strings.TrimSpace(in.Artist); artist != "" {
		if len([]rune(artist)) > adaptutil.MaxInputRunes {
			return adaptutil.BadInput(lang, MusicSearchTool, fmt.Sprintf("artist must be at most %d characters", adaptutil.MaxInputRunes)), nil
		}
		args["artist"] = artist
	}
	if mbid := strings.TrimSpace(in.ArtistMBID); mbid != "" {
		args["artist_mbid"] = mbid
	}
	queryKey := "query"
	if _, ok := args["artist"]; ok {
		queryKey = "artist"
	}
	return runCorrected(ctx, t.caller, t.corrector, MusicSearchTool, "search_music", args, actor, func(lang lingo.Lang, doc map[string]any) string {
		query, _ := args["query"].(string)
		return speakMusicSearch(lang, kind, query, doc)
	}, queryKey, func(doc map[string]any) bool {
		for _, key := range []string{"releases", "recordings", "artists"} {
			if items, ok := doc[key].([]any); ok && len(items) > 0 {
				return false
			}
		}
		return true
	})
}

// ReleaseInput is the typed input for soulbeet.release.
type ReleaseInput struct {
	ReleaseID string `json:"release_id"`
	Limit     int    `json:"limit"`
	Cursor    string `json:"cursor"`
}

type releaseTool struct{ caller Caller }

func (*releaseTool) Name() string { return ReleaseTool }

func (t *releaseTool) Run(ctx context.Context, in ReleaseInput, actor auth.AuthSession) (tools.ToolResult, error) {
	lang := lingo.FromContext(ctx)
	releaseID, problem := adaptutil.ClampString(in.ReleaseID, adaptutil.MaxInputRunes)
	if problem != "" {
		return adaptutil.BadInput(lang, ReleaseTool, "release_id "+problem), nil
	}
	args, ok := pageArgs(in.Limit, 1, 100, in.Cursor)
	if !ok {
		return adaptutil.BadInput(lang, ReleaseTool, "limit must be 1 to 100 and cursor at most 500 characters"), nil
	}
	args["release_id"] = releaseID
	return run(ctx, t.caller, ReleaseTool, "get_release", args, actor, speakRelease)
}

func speakMusicSearch(lang lingo.Lang, kind, query string, doc map[string]any) string {
	count := len(array(doc, map[string]string{
		"release":   "releases",
		"recording": "recordings",
		"artist":    "artists",
	}[kind]))
	if count == 0 {
		return lingo.T(lang, "A pesquisa na MusicBrainz não devolveu resultados.", "The MusicBrainz search returned no results.")
	}
	if strings.TrimSpace(query) == "" {
		if count == 1 {
			return lingo.T(lang, "Encontrei 1 resultado na MusicBrainz.", "I found 1 MusicBrainz result.")
		}
		return fmt.Sprintf(lingo.T(lang, "Encontrei %d resultados na MusicBrainz.", "I found %d MusicBrainz results."), count)
	}
	if count == 1 {
		return fmt.Sprintf(lingo.T(lang, "Encontrei 1 resultado na MusicBrainz para «%s».", "I found 1 MusicBrainz result for \"%s\"."), query)
	}
	return fmt.Sprintf(lingo.T(lang, "Encontrei %d resultados na MusicBrainz para «%s».", "I found %d MusicBrainz results for \"%s\"."), count, query)
}

func speakRelease(lang lingo.Lang, doc map[string]any) string {
	name := "?"
	if release, ok := doc["release"].(map[string]any); ok {
		if title, _ := release["title"].(string); strings.TrimSpace(title) != "" {
			name = title
		}
	}
	count := lenOf(doc, "tracks")
	if count == 1 {
		return fmt.Sprintf(lingo.T(lang, "O álbum «%s» tem 1 faixa.", "The album \"%s\" has 1 track."), name)
	}
	return fmt.Sprintf(lingo.T(lang, "O álbum «%s» tem %d faixas.", "The album \"%s\" has %d tracks."), name, count)
}
