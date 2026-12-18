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

// Tool names of the remaining read allowlist.
const (
	StatsTool    = "soulbeet.stats"
	FindTool     = "soulbeet.find"
	AlbumTool    = "soulbeet.album"
	BrowseTool   = "soulbeet.browse"
	PlaylistTool = "soulbeet.playlist"
	StarredTool  = "soulbeet.starred"
	HistoryTool  = "soulbeet.history"
)

// registerLibraryReads adds the owner-only, voice-safe reads beyond status,
// search and playlists.
func registerLibraryReads(r *tools.Registry, caller Caller) {
	stats := &statsTool{caller: caller}
	tools.Register(r, stats, tools.Spec{
		Name:        StatsTool,
		Description: "Count the tracks, albums and artists in the household music library, with rating counts and the most common genres.",
		OwnerOnly:   true,
		Schema:      noArguments(),
	})
	find := &findTool{caller: caller}
	tools.Register(r, find, tools.Spec{
		Name:        FindTool,
		Description: "Look up specific tracks in the household library by artist and title (or MusicBrainz id). For playlist work or explicit lookups; to play a song from a free-text request, call music.play directly instead.",
		OwnerOnly:   true,
		Schema: map[string]any{
			"type":     "object",
			"required": []any{"references"},
			"properties": map[string]any{
				"references": map[string]any{
					"type":  "array",
					"items": findReferenceSchema(),
				},
				"cursor": map[string]any{"type": "string"},
			},
		},
	})
	album := &albumTool{caller: caller}
	tools.Register(r, album, tools.Spec{
		Name:        AlbumTool,
		Description: "Show one album of the household library with its songs, from an album id the search or starred tools returned.",
		OwnerOnly:   true,
		Schema: map[string]any{
			"type":     "object",
			"required": []any{"album_id"},
			"properties": map[string]any{
				"album_id": map[string]any{"type": "string"},
				"limit":    map[string]any{"type": "integer", "minimum": 1, "maximum": 100},
				"cursor":   map[string]any{"type": "string"},
			},
		},
	})
	browse := &browseTool{caller: caller}
	tools.Register(r, browse, tools.Spec{
		Name:        BrowseTool,
		Description: "Browse the household library with filters (genre, star, rating, year, format, sort) instead of a search query.",
		OwnerOnly:   true,
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"kind":        map[string]any{"type": "string", "enum": []any{"songs", "albums"}},
				"genre":       map[string]any{"type": "string"},
				"starred":     map[string]any{"type": "boolean"},
				"unrated":     map[string]any{"type": "boolean"},
				"missing":     map[string]any{"type": "boolean"},
				"min_rating":  map[string]any{"type": "integer", "minimum": 1, "maximum": 5},
				"max_rating":  map[string]any{"type": "integer", "minimum": 0, "maximum": 5},
				"year_from":   map[string]any{"type": "integer", "minimum": 1, "maximum": 9999},
				"year_to":     map[string]any{"type": "integer", "minimum": 1, "maximum": 9999},
				"format":      map[string]any{"type": "string"},
				"max_bitrate": map[string]any{"type": "integer", "minimum": 1, "maximum": 100000},
				"sort":        map[string]any{"type": "string", "enum": browseSorts()},
				"limit":       map[string]any{"type": "integer", "minimum": 1, "maximum": 100},
				"cursor":      map[string]any{"type": "string"},
			},
		},
	})
	playlist := &playlistTool{caller: caller}
	tools.Register(r, playlist, tools.Spec{
		Name:        PlaylistTool,
		Description: "Show one playlist with its entries in order, from a playlist id soulbeet.playlists returned.",
		OwnerOnly:   true,
		Schema: map[string]any{
			"type":     "object",
			"required": []any{"playlist_id"},
			"properties": map[string]any{
				"playlist_id": map[string]any{"type": "string"},
				"limit":       map[string]any{"type": "integer", "minimum": 1, "maximum": 100},
				"cursor":      map[string]any{"type": "string"},
			},
		},
	})
	starred := &starredTool{caller: caller}
	tools.Register(r, starred, tools.Spec{
		Name:        StarredTool,
		Description: "List what the owner starred in the household library: songs, albums or artists, most recently starred first.",
		OwnerOnly:   true,
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"kind":   map[string]any{"type": "string", "enum": []any{"songs", "albums", "artists"}},
				"limit":  map[string]any{"type": "integer", "minimum": 1, "maximum": 100},
				"cursor": map[string]any{"type": "string"},
			},
		},
	})
	history := &historyTool{caller: caller}
	tools.Register(r, history, tools.Spec{
		Name:        HistoryTool,
		Description: "Summarize the owner's listening history: recent plays, most played tracks and artists, top genres and totals.",
		OwnerOnly:   true,
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"limit":                map[string]any{"type": "integer", "minimum": 1, "maximum": 50},
				"include_listenbrainz": map[string]any{"type": "boolean"},
			},
		},
	})
}

func noArguments() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{}}
}

func findReferenceSchema() map[string]any {
	return map[string]any{
		"type":     "object",
		"required": []any{"artist", "title"},
		"properties": map[string]any{
			"artist":         map[string]any{"type": "string"},
			"title":          map[string]any{"type": "string"},
			"album":          map[string]any{"type": "string"},
			"recording_mbid": map[string]any{"type": "string"},
			"duration_s":     map[string]any{"type": "integer", "minimum": 1, "maximum": 36000},
		},
	}
}

func browseSorts() []any {
	return []any{"recently_added", "recently_played", "most_played", "highest_rated", "title", "artist", "year", "random"}
}

// pageArgs assembles the paging arguments shared by the listing tools. An
// out-of-range limit is refused instead of clamped: the model must see that
// its number was wrong, not silently get a different page size.
func pageArgs(limit, min, max int, cursor string) (map[string]any, bool) {
	args := map[string]any{}
	if limit != 0 {
		if limit < min || limit > max {
			return nil, false
		}
		args["limit"] = limit
	}
	if cursor = strings.TrimSpace(cursor); cursor != "" {
		if len(cursor) > adaptutil.MaxInputRunes {
			return nil, false
		}
		args["cursor"] = cursor
	}
	return args, true
}

type statsTool struct{ caller Caller }

func (*statsTool) Name() string { return StatsTool }

func (t *statsTool) Run(ctx context.Context, _ struct{}, actor auth.AuthSession) (tools.ToolResult, error) {
	return run(ctx, t.caller, StatsTool, "get_library_stats", map[string]any{}, actor, speakStats)
}

type findReference struct {
	Artist        string `json:"artist"`
	Title         string `json:"title"`
	Album         string `json:"album"`
	RecordingMBID string `json:"recording_mbid"`
	DurationS     int    `json:"duration_s"`
}

// FindInput is the typed input for soulbeet.find.
type FindInput struct {
	References []findReference `json:"references"`
	Cursor     string          `json:"cursor"`
}

type findTool struct{ caller Caller }

func (*findTool) Name() string { return FindTool }

func (t *findTool) Run(ctx context.Context, in FindInput, actor auth.AuthSession) (tools.ToolResult, error) {
	lang := lingo.FromContext(ctx)
	if len(in.References) == 0 || len(in.References) > 100 {
		return adaptutil.BadInput(lang, FindTool, "references must hold 1 to 100 entries"), nil
	}
	references := make([]map[string]any, 0, len(in.References))
	for i, reference := range in.References {
		artist, problem := adaptutil.ClampString(reference.Artist, adaptutil.MaxInputRunes)
		if problem != "" {
			return adaptutil.BadInput(lang, FindTool, fmt.Sprintf("references[%d].artist %s", i, problem)), nil
		}
		title, problem := adaptutil.ClampString(reference.Title, adaptutil.MaxInputRunes)
		if problem != "" {
			return adaptutil.BadInput(lang, FindTool, fmt.Sprintf("references[%d].title %s", i, problem)), nil
		}
		entry := map[string]any{"artist": artist, "title": title}
		if album := strings.TrimSpace(reference.Album); album != "" {
			entry["album"] = album
		}
		if mbid := strings.TrimSpace(reference.RecordingMBID); mbid != "" {
			entry["recording_mbid"] = mbid
		}
		if reference.DurationS > 0 {
			entry["duration_s"] = reference.DurationS
		}
		references = append(references, entry)
	}
	args := map[string]any{"references": references}
	if cursor := strings.TrimSpace(in.Cursor); cursor != "" {
		args["cursor"] = cursor
	}
	return run(ctx, t.caller, FindTool, "find_in_library", args, actor, speakFind)
}

// AlbumInput is the typed input for soulbeet.album.
type AlbumInput struct {
	AlbumID string `json:"album_id"`
	Limit   int    `json:"limit"`
	Cursor  string `json:"cursor"`
}

type albumTool struct{ caller Caller }

func (*albumTool) Name() string { return AlbumTool }

func (t *albumTool) Run(ctx context.Context, in AlbumInput, actor auth.AuthSession) (tools.ToolResult, error) {
	lang := lingo.FromContext(ctx)
	albumID, problem := adaptutil.ClampString(in.AlbumID, adaptutil.MaxInputRunes)
	if problem != "" {
		return adaptutil.BadInput(lang, AlbumTool, "album_id "+problem), nil
	}
	args, ok := pageArgs(in.Limit, 1, 100, in.Cursor)
	if !ok {
		return adaptutil.BadInput(lang, AlbumTool, "limit must be 1 to 100 and cursor at most 500 characters"), nil
	}
	args["album_id"] = albumID
	return run(ctx, t.caller, AlbumTool, "get_library_album", args, actor, speakAlbum)
}

// BrowseInput is the typed input for soulbeet.browse.
type BrowseInput struct {
	Kind       string `json:"kind"`
	Genre      string `json:"genre"`
	Starred    bool   `json:"starred"`
	Unrated    bool   `json:"unrated"`
	Missing    bool   `json:"missing"`
	MinRating  int    `json:"min_rating"`
	MaxRating  int    `json:"max_rating"`
	YearFrom   int    `json:"year_from"`
	YearTo     int    `json:"year_to"`
	Format     string `json:"format"`
	MaxBitrate int    `json:"max_bitrate"`
	Sort       string `json:"sort"`
	Limit      int    `json:"limit"`
	Cursor     string `json:"cursor"`
}

type browseTool struct{ caller Caller }

func (*browseTool) Name() string { return BrowseTool }

func (t *browseTool) Run(ctx context.Context, in BrowseInput, actor auth.AuthSession) (tools.ToolResult, error) {
	lang := lingo.FromContext(ctx)
	kind := strings.TrimSpace(in.Kind)
	switch kind {
	case "":
		kind = "songs"
	case "songs", "albums":
	default:
		return adaptutil.BadInput(lang, BrowseTool, "kind must be songs or albums"), nil
	}
	args, ok := pageArgs(in.Limit, 1, 100, in.Cursor)
	if !ok {
		return adaptutil.BadInput(lang, BrowseTool, "limit must be 1 to 100 and cursor at most 500 characters"), nil
	}
	args["kind"] = kind
	for key, value := range map[string]string{"genre": in.Genre, "format": in.Format} {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			if len([]rune(trimmed)) > adaptutil.MaxInputRunes {
				return adaptutil.BadInput(lang, BrowseTool, key+" is too long"), nil
			}
			args[key] = trimmed
		}
	}
	if sort := strings.TrimSpace(in.Sort); sort != "" {
		valid := false
		for _, candidate := range browseSorts() {
			if candidate == sort {
				valid = true
				break
			}
		}
		if !valid {
			return adaptutil.BadInput(lang, BrowseTool, "sort is not one of the supported orders"), nil
		}
		args["sort"] = sort
	}
	if in.Starred {
		args["starred"] = true
	}
	if in.Unrated {
		args["unrated"] = true
	}
	if in.Missing {
		args["missing"] = true
	}
	for key, value := range map[string]int{
		"min_rating": in.MinRating, "max_rating": in.MaxRating,
		"year_from": in.YearFrom, "year_to": in.YearTo, "max_bitrate_kbps": in.MaxBitrate,
	} {
		if value < 0 {
			return adaptutil.BadInput(lang, BrowseTool, key+" must not be negative"), nil
		}
		if value > 0 {
			args[key] = value
		}
	}
	return run(ctx, t.caller, BrowseTool, "browse_library", args, actor, speakBrowse)
}

// PlaylistInput is the typed input for soulbeet.playlist.
type PlaylistInput struct {
	PlaylistID string `json:"playlist_id"`
	Limit      int    `json:"limit"`
	Cursor     string `json:"cursor"`
}

type playlistTool struct{ caller Caller }

func (*playlistTool) Name() string { return PlaylistTool }

func (t *playlistTool) Run(ctx context.Context, in PlaylistInput, actor auth.AuthSession) (tools.ToolResult, error) {
	lang := lingo.FromContext(ctx)
	playlistID, problem := adaptutil.ClampString(in.PlaylistID, adaptutil.MaxInputRunes)
	if problem != "" {
		return adaptutil.BadInput(lang, PlaylistTool, "playlist_id "+problem), nil
	}
	args, ok := pageArgs(in.Limit, 1, 100, in.Cursor)
	if !ok {
		return adaptutil.BadInput(lang, PlaylistTool, "limit must be 1 to 100 and cursor at most 500 characters"), nil
	}
	args["playlist_id"] = playlistID
	return run(ctx, t.caller, PlaylistTool, "get_playlist", args, actor, speakPlaylist)
}

// StarredInput is the typed input for soulbeet.starred.
type StarredInput struct {
	Kind   string `json:"kind"`
	Limit  int    `json:"limit"`
	Cursor string `json:"cursor"`
}

type starredTool struct{ caller Caller }

func (*starredTool) Name() string { return StarredTool }

func (t *starredTool) Run(ctx context.Context, in StarredInput, actor auth.AuthSession) (tools.ToolResult, error) {
	lang := lingo.FromContext(ctx)
	kind := strings.TrimSpace(in.Kind)
	switch kind {
	case "":
		kind = "songs"
	case "songs", "albums", "artists":
	default:
		return adaptutil.BadInput(lang, StarredTool, "kind must be songs, albums or artists"), nil
	}
	args, ok := pageArgs(in.Limit, 1, 100, in.Cursor)
	if !ok {
		return adaptutil.BadInput(lang, StarredTool, "limit must be 1 to 100 and cursor at most 500 characters"), nil
	}
	args["kind"] = kind
	return run(ctx, t.caller, StarredTool, "list_starred", args, actor, speakStarred)
}

// HistoryInput is the typed input for soulbeet.history.
type HistoryInput struct {
	Limit               int   `json:"limit"`
	IncludeListenBrainz *bool `json:"include_listenbrainz"`
}

type historyTool struct{ caller Caller }

func (*historyTool) Name() string { return HistoryTool }

func (t *historyTool) Run(ctx context.Context, in HistoryInput, actor auth.AuthSession) (tools.ToolResult, error) {
	lang := lingo.FromContext(ctx)
	args, ok := pageArgs(in.Limit, 1, 50, "")
	if !ok {
		return adaptutil.BadInput(lang, HistoryTool, "limit must be 1 to 50"), nil
	}
	if in.IncludeListenBrainz != nil {
		args["include_listenbrainz"] = *in.IncludeListenBrainz
	}
	return run(ctx, t.caller, HistoryTool, "get_listening_history", args, actor, speakHistory)
}

func speakStats(lang lingo.Lang, doc map[string]any) string {
	tracks, albums, artists := countOf(doc, "total_tracks"), countOf(doc, "total_albums"), countOf(doc, "total_artists")
	if tracks == 0 && albums == 0 && artists == 0 {
		return lingo.T(lang, "A biblioteca ainda não tem música.", "The library has no music yet.")
	}
	return fmt.Sprintf(lingo.T(lang,
		"A biblioteca tem %d faixas, %d álbuns e %d artistas.",
		"The library has %d tracks, %d albums and %d artists."),
		tracks, albums, artists)
}

func speakFind(lang lingo.Lang, doc map[string]any) string {
	results, _ := doc["results"].([]any)
	found, looked := 0, 0
	for _, entry := range results {
		object, _ := entry.(map[string]any)
		if object == nil {
			continue
		}
		looked++
		if matches, _ := object["matches"].([]any); len(matches) > 0 {
			found++
		}
	}
	if looked == 0 {
		return lingo.T(lang, "Não encontrei essas faixas na biblioteca.", "I found none of those tracks in the library.")
	}
	return fmt.Sprintf(lingo.T(lang, "Encontrei %d de %d faixas na biblioteca.", "I found %d of %d tracks in the library."), found, looked)
}

func speakAlbum(lang lingo.Lang, doc map[string]any) string {
	name := "?"
	if album, ok := doc["album"].(map[string]any); ok {
		if title, _ := album["name"].(string); title != "" {
			name = title
		}
	}
	return fmt.Sprintf(lingo.T(lang, "O álbum «%s» tem %d faixas.", "The album \"%s\" has %d tracks."),
		name, lenOf(doc, "songs"))
}

func speakBrowse(lang lingo.Lang, doc map[string]any) string {
	total := countOf(doc, "total")
	if total == 0 {
		return lingo.T(lang, "Não encontrei nada com esses filtros.", "I found nothing with those filters.")
	}
	return fmt.Sprintf(lingo.T(lang, "Há %d resultados com esses filtros.", "%d results match those filters."),
		total)
}

func speakPlaylist(lang lingo.Lang, doc map[string]any) string {
	name := "?"
	if playlist, ok := doc["playlist"].(map[string]any); ok {
		if title, _ := playlist["name"].(string); title != "" {
			name = title
		}
	}
	return fmt.Sprintf(lingo.T(lang, "A playlist «%s» tem %d entradas.", "The playlist \"%s\" has %d entries."),
		name, lenOf(doc, "entries"))
}

func speakStarred(lang lingo.Lang, doc map[string]any) string {
	for _, key := range []string{"songs", "albums", "artists"} {
		if items, ok := doc[key].([]any); ok {
			if len(items) == 0 {
				return lingo.T(lang, "Não há favoritos nessa categoria.", "There are no starred items in that category.")
			}
			return fmt.Sprintf(lingo.T(lang, "Tens %d favoritos.", "You have %d starred items."), len(items))
		}
	}
	return lingo.T(lang, "Não há favoritos nessa categoria.", "There are no starred items in that category.")
}

func speakHistory(lang lingo.Lang, doc map[string]any) string {
	plays := lenOf(doc, "recent_plays")
	if summary, ok := doc["summary"].(map[string]any); ok {
		if total := countOf(summary, "total_plays"); total > plays {
			plays = total
		}
	}
	if plays == 0 {
		return lingo.T(lang, "Ainda não há histórico de audição.", "There is no listening history yet.")
	}
	return fmt.Sprintf(lingo.T(lang, "O histórico tem %d audições recentes.", "The history has %d recent plays."), plays)
}

func lenOf(doc map[string]any, key string) int {
	items, _ := doc[key].([]any)
	return len(items)
}

func countOf(doc map[string]any, key string) int {
	switch value := doc[key].(type) {
	case float64:
		return int(value)
	case int:
		return value
	default:
		return 0
	}
}
