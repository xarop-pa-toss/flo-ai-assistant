package soulbeet

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/lingo"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools/adapters/adaptutil"
)

// Tool names of the write allowlist. Acquire starts downloads, so it needs the
// confirmation sheet; the two playlist writes are additive and none of them
// may be advertised on a voice socket.
const (
	AcquireTool        = "soulbeet.acquire"
	PlaylistCreateTool = "soulbeet.playlist.create"
	PlaylistAddTool    = "soulbeet.playlist.add"
)

func registerWrites(r *tools.Registry, caller Caller) {
	acquire := &acquireTool{caller: caller}
	tools.Register(r, acquire, tools.Spec{
		Name:          AcquireTool,
		Description:   "Get tracks or albums into the household library: keeps what is already there and starts a download batch for the rest.",
		OwnerOnly:     true,
		Destructive:   true,
		ConfirmPrompt: acquirePrompt,
		Schema: map[string]any{
			"type":     "object",
			"required": []any{"items"},
			"properties": map[string]any{
				"items": map[string]any{
					"type":  "array",
					"items": acquireItemSchema(),
				},
				"label": map[string]any{"type": "string"},
			},
		},
	})
	create := &playlistCreateTool{caller: caller}
	tools.Register(r, create, tools.Spec{
		Name:        PlaylistCreateTool,
		Description: "Create a playlist in the household music library, optionally filled with song ids the search tools returned.",
		OwnerOnly:   true,
		TypedOnly:   true,
		Schema: map[string]any{
			"type":     "object",
			"required": []any{"name"},
			"properties": map[string]any{
				"name":                 map[string]any{"type": "string"},
				"comment":              map[string]any{"type": "string"},
				"public":               map[string]any{"type": "boolean"},
				"song_ids":             map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"allow_duplicate_name": map[string]any{"type": "boolean"},
			},
		},
	})
	add := &playlistAddTool{caller: caller}
	tools.Register(r, add, tools.Spec{
		Name:        PlaylistAddTool,
		Description: "Add song ids to an existing playlist in the household music library, at the end or before a position.",
		OwnerOnly:   true,
		TypedOnly:   true,
		Schema: map[string]any{
			"type":     "object",
			"required": []any{"playlist_id", "song_ids"},
			"properties": map[string]any{
				"playlist_id": map[string]any{"type": "string"},
				"song_ids":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"position":    map[string]any{"type": "integer", "minimum": 0},
			},
		},
	})
}

func acquireItemSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"kind":           map[string]any{"type": "string", "enum": []any{"track", "album"}},
			"artist":         map[string]any{"type": "string"},
			"title":          map[string]any{"type": "string"},
			"album":          map[string]any{"type": "string"},
			"recording_mbid": map[string]any{"type": "string"},
			"release_mbid":   map[string]any{"type": "string"},
			"duration_s":     map[string]any{"type": "integer", "minimum": 1, "maximum": 36000},
		},
	}
}

type acquireItem struct {
	Kind          string `json:"kind"`
	Artist        string `json:"artist"`
	Title         string `json:"title"`
	Album         string `json:"album"`
	RecordingMBID string `json:"recording_mbid"`
	ReleaseMBID   string `json:"release_mbid"`
	DurationS     int    `json:"duration_s"`
}

// AcquireInput is the typed input for soulbeet.acquire.
type AcquireInput struct {
	Items []acquireItem `json:"items"`
	Label string        `json:"label"`
}

type acquireTool struct{ caller Caller }

func (*acquireTool) Name() string { return AcquireTool }

func (t *acquireTool) Run(ctx context.Context, in AcquireInput, actor auth.AuthSession) (tools.ToolResult, error) {
	lang := lingo.FromContext(ctx)
	items, problem := buildAcquireItems(in.Items, lang)
	if problem != "" {
		return adaptutil.BadInput(lang, AcquireTool, problem), nil
	}
	args := map[string]any{"items": items}
	if label := strings.TrimSpace(in.Label); label != "" {
		if utf8.RuneCountInString(label) > adaptutil.MaxInputRunes {
			return adaptutil.BadInput(lang, AcquireTool, "label is too long"), nil
		}
		args["label"] = label
	}
	return run(ctx, t.caller, AcquireTool, "ensure_in_library", args, actor, speakAcquire)
}

func buildAcquireItems(items []acquireItem, lang lingo.Lang) ([]map[string]any, string) {
	if len(items) == 0 || len(items) > 50 {
		return nil, "items must hold 1 to 50 entries"
	}
	built := make([]map[string]any, 0, len(items))
	for i, item := range items {
		kind := strings.TrimSpace(item.Kind)
		if kind == "" {
			kind = "track"
		}
		artist, problem := adaptutil.ClampString(item.Artist, adaptutil.MaxInputRunes)
		if problem != "" {
			return nil, fmt.Sprintf("items[%d].artist %s", i, problem)
		}
		title, problem := adaptutil.ClampString(item.Title, adaptutil.MaxInputRunes)
		if problem != "" {
			return nil, fmt.Sprintf("items[%d].title %s", i, problem)
		}
		entry := map[string]any{"artist": artist, "title": title}
		switch kind {
		case "track":
			if album := strings.TrimSpace(item.Album); album != "" {
				entry["album"] = album
			}
			if mbid := strings.TrimSpace(item.RecordingMBID); mbid != "" {
				entry["recording_mbid"] = mbid
			}
			if item.DurationS > 0 {
				entry["duration_s"] = item.DurationS
			}
		case "album":
			mbid := strings.TrimSpace(item.ReleaseMBID)
			if mbid == "" {
				return nil, fmt.Sprintf("items[%d].release_mbid is required for an album", i)
			}
			entry["kind"] = "album"
			entry["release_mbid"] = mbid
		default:
			return nil, fmt.Sprintf("items[%d].kind must be track or album", i)
		}
		built = append(built, entry)
	}
	_ = lang
	return built, ""
}

// acquirePrompt names the download count before the confirmation sheet runs.
func acquirePrompt(ctx context.Context, raw json.RawMessage) string {
	lang := lingo.FromContext(ctx)
	count := 0
	var in AcquireInput
	if err := json.Unmarshal(raw, &in); err == nil {
		count = len(in.Items)
	}
	switch count {
	case 0:
		return lingo.T(lang, "Queres pedir música ao Soulbeet?", "Should I ask Soulbeet for music?")
	case 1:
		return lingo.T(lang, "Queres que o Soulbeet descarregue 1 faixa?", "Should Soulbeet download 1 track?")
	default:
		return fmt.Sprintf(lingo.T(lang,
			"Queres que o Soulbeet descarregue %d faixas?",
			"Should Soulbeet download %d tracks?"), count)
	}
}

// PlaylistCreateInput is the typed input for soulbeet.playlist.create.
type PlaylistCreateInput struct {
	Name               string   `json:"name"`
	Comment            string   `json:"comment"`
	Public             bool     `json:"public"`
	SongIDs            []string `json:"song_ids"`
	AllowDuplicateName bool     `json:"allow_duplicate_name"`
}

type playlistCreateTool struct{ caller Caller }

func (*playlistCreateTool) Name() string { return PlaylistCreateTool }

func (t *playlistCreateTool) Run(ctx context.Context, in PlaylistCreateInput, actor auth.AuthSession) (tools.ToolResult, error) {
	lang := lingo.FromContext(ctx)
	name, problem := adaptutil.ClampString(in.Name, 255)
	if problem != "" {
		return adaptutil.BadInput(lang, PlaylistCreateTool, "name "+problem), nil
	}
	args := map[string]any{"name": name}
	if comment := strings.TrimSpace(in.Comment); comment != "" {
		if utf8.RuneCountInString(comment) > 2000 {
			return adaptutil.BadInput(lang, PlaylistCreateTool, "comment must be at most 2000 characters"), nil
		}
		args["comment"] = comment
	}
	if in.Public {
		args["public"] = true
	}
	if in.AllowDuplicateName {
		args["allow_duplicate_name"] = true
	}
	songIDs, problem := cleanSongIDs(in.SongIDs, 1000)
	if problem != "" {
		return adaptutil.BadInput(lang, PlaylistCreateTool, problem), nil
	}
	if len(songIDs) > 0 {
		args["song_ids"] = songIDs
	}
	return run(ctx, t.caller, PlaylistCreateTool, "create_playlist", args, actor, speakPlaylistCreated)
}

// PlaylistAddInput is the typed input for soulbeet.playlist.add.
type PlaylistAddInput struct {
	PlaylistID string   `json:"playlist_id"`
	SongIDs    []string `json:"song_ids"`
	Position   *int     `json:"position"`
}

type playlistAddTool struct{ caller Caller }

func (*playlistAddTool) Name() string { return PlaylistAddTool }

func (t *playlistAddTool) Run(ctx context.Context, in PlaylistAddInput, actor auth.AuthSession) (tools.ToolResult, error) {
	lang := lingo.FromContext(ctx)
	playlistID, problem := adaptutil.ClampString(in.PlaylistID, adaptutil.MaxInputRunes)
	if problem != "" {
		return adaptutil.BadInput(lang, PlaylistAddTool, "playlist_id "+problem), nil
	}
	songIDs, problem := cleanSongIDs(in.SongIDs, 1000)
	if problem != "" {
		return adaptutil.BadInput(lang, PlaylistAddTool, problem), nil
	}
	if len(songIDs) == 0 {
		return adaptutil.BadInput(lang, PlaylistAddTool, "song_ids must hold at least one id"), nil
	}
	args := map[string]any{"playlist_id": playlistID, "song_ids": songIDs}
	if in.Position != nil {
		if *in.Position < 0 {
			return adaptutil.BadInput(lang, PlaylistAddTool, "position must not be negative"), nil
		}
		args["position"] = *in.Position
	}
	return run(ctx, t.caller, PlaylistAddTool, "add_playlist_tracks", args, actor, speakPlaylistAdded)
}

// cleanSongIDs trims the ids and bounds their count and length. An empty list
// is allowed for create and refused by the caller of add.
func cleanSongIDs(ids []string, max int) ([]string, string) {
	if len(ids) > max {
		return nil, fmt.Sprintf("song_ids must hold at most %d ids", max)
	}
	cleaned := make([]string, 0, len(ids))
	for _, id := range ids {
		trimmed := strings.TrimSpace(id)
		if trimmed == "" || utf8.RuneCountInString(trimmed) > adaptutil.MaxInputRunes {
			return nil, "song_ids must be non-empty and at most 500 characters"
		}
		cleaned = append(cleaned, trimmed)
	}
	return cleaned, ""
}

func speakAcquire(lang lingo.Lang, doc map[string]any) string {
	batchID, _ := doc["batch_id"].(string)
	if strings.TrimSpace(batchID) == "" {
		return lingo.T(lang, "Já estava tudo na biblioteca.", "Everything was already in the library.")
	}
	return lingo.T(lang, "O Soulbeet começou a descarregar o que faltava.", "Soulbeet started downloading what was missing.")
}

func speakPlaylistCreated(lang lingo.Lang, doc map[string]any) string {
	name, _ := doc["name"].(string)
	if name == "" {
		name = "?"
	}
	return fmt.Sprintf(lingo.T(lang, "Criei a playlist «%s» com %d faixas.", "I created the playlist \"%s\" with %d tracks."),
		name, lenOf(doc, "song_ids"))
}

func speakPlaylistAdded(lang lingo.Lang, doc map[string]any) string {
	return fmt.Sprintf(lingo.T(lang, "A playlist tem agora %d faixas.", "The playlist now has %d tracks."),
		lenOf(doc, "song_ids"))
}
