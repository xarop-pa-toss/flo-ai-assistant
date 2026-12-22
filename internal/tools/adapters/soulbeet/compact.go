package soulbeet

import (
	"encoding/json"
	"sort"
	"strings"
)

// maxDetailBytes keeps one call's detail inside the model-facing tool budget
// on both the typed and live paths. A raw shelf search can be far larger than
// the model can read, so an oversized document is compacted to the fields the
// conversation actually needs instead of being dropped or cut mid-JSON.
const maxDetailBytes = 2 << 10

// detailFor returns raw when it already fits. Larger documents keep their
// ids, titles and counters in a compact JSON shape, shrinking until it fits
// the live and typed model payload limits.
func detailFor(tool string, args map[string]any, raw json.RawMessage, doc map[string]any) json.RawMessage {
	if len(raw) <= maxDetailBytes {
		return raw
	}
	for limit := 8; limit >= 0; limit-- {
		compact := compactDocument(tool, args, doc, limit)
		out, err := json.Marshal(compact)
		if err == nil && len(out) <= maxDetailBytes {
			return out
		}
	}
	marker, err := json.Marshal(map[string]any{"ok": doc["ok"], "truncated": true, "bytes": len(raw)})
	if err != nil {
		return json.RawMessage(`{"ok":false,"truncated":true}`)
	}
	return marker
}

var (
	songKeys      = []string{"song_id", "id", "track_id", "navidrome_id", "subsonic_id", "recording_mbid", "position", "title", "name", "artist", "artist_name", "album", "duration", "duration_s"}
	albumKeys     = []string{"album_id", "id", "name", "title", "artist", "artist_name", "year", "song_count", "duration_s", "starred", "mbid", "release_mbid"}
	releaseKeys   = []string{"id", "release_mbid", "mbid", "title", "artist", "date", "first_release_date", "release_types"}
	recordingKeys = []string{"id", "recording_mbid", "title", "artist", "duration_s", "release"}
	artistKeys    = []string{"artist_id", "id", "mbid", "name", "sort_name", "disambiguation", "country", "album_count", "song_count", "starred"}
	playlistKeys  = []string{"playlist_id", "id", "name", "description", "track_count", "song_count", "public", "owner", "owner_id", "created_at", "updated_at"}
	entryKeys     = []string{"entry_id", "id", "position", "song_id", "title", "name", "artist", "artist_name", "album", "duration", "duration_s"}
	playKeys      = []string{"song_id", "id", "track_id", "title", "name", "song", "artist", "artist_name", "album", "played_at", "playedAt"}
)

func compactDocument(tool string, args map[string]any, doc map[string]any, limit int) map[string]any {
	out := map[string]any{}
	if ok, present := doc["ok"].(bool); present {
		out["ok"] = ok
	}
	if failure, present := doc["error"]; present {
		out["error"] = compactGeneric(failure, 2, 96, limit)
	}

	// Keep the small scalar fields and nested status summaries; arrays are
	// handled below with an explicit shape per server tool.
	keys := make([]string, 0, len(doc))
	for key := range doc {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	kept := 0
	for _, key := range keys {
		if key == "ok" || key == "error" {
			continue
		}
		value := doc[key]
		switch typed := value.(type) {
		case string:
			if kept < 20 {
				out[key] = clamp(typed, 120)
				kept++
			}
		case bool, float64:
			if kept < 20 {
				out[key] = typed
				kept++
			}
		case map[string]any:
			if isSummaryKey(key) {
				out[key] = compactMap(typed, 2, limit+4)
				kept++
			}
		}
	}

	switch tool {
	case SearchTool:
		kind := strings.TrimSpace(stringArg(args, "kind"))
		if kind == "" {
			kind = strings.TrimSpace(stringArg(doc, "kind"))
		}
		if kind == "" {
			kind = "songs"
		}
		items := itemsForKind(doc, kind)
		if kind == "songs" {
			out["songs"] = compactItems(items, "songs", limit)
		} else if kind == "albums" {
			out["albums"] = compactItems(items, "albums", limit)
		} else {
			out["artists"] = compactItems(items, "artists", limit)
		}
	case FindTool:
		out["results"] = compactFindResults(doc["results"], limit)
	case AlbumTool:
		if album, ok := doc["album"].(map[string]any); ok {
			out["album"] = compactRecord(album, albumKeys, 96)
		}
		out["songs"] = compactItems(array(doc, "songs"), "songs", limit)
	case BrowseTool:
		kind := strings.TrimSpace(stringArg(args, "kind"))
		if kind == "" {
			kind = "songs"
		}
		out[kind] = compactItems(itemsForKind(doc, kind), kind, limit)
	case PlaylistsTool:
		out["playlists"] = compactItems(array(doc, "playlists"), "playlists", limit)
	case PlaylistTool:
		if playlist, ok := doc["playlist"].(map[string]any); ok {
			out["playlist"] = compactRecord(playlist, playlistKeys, 96)
		}
		out["entries"] = compactItems(array(doc, "entries"), "entries", limit)
	case StarredTool:
		kind := strings.TrimSpace(stringArg(args, "kind"))
		if kind == "" {
			kind = "songs"
		}
		out[kind] = compactItems(itemsForKind(doc, kind), kind, limit)
	case HistoryTool:
		out["recent_plays"] = compactItems(array(doc, "recent_plays"), "plays", limit)
		for _, key := range []string{"top_tracks", "top_artists", "top_albums"} {
			if items, ok := doc[key].([]any); ok {
				out[key] = compactItems(items, strings.TrimPrefix(key, "top_"), limit)
			}
		}
	case StatsTool:
		for _, key := range []string{"top_genres", "genres", "ratings"} {
			if value, ok := doc[key]; ok {
				out[key] = compactGeneric(value, 2, 80, limit)
			}
		}
	case MusicSearchTool:
		kind := strings.TrimSpace(stringArg(args, "kind"))
		if kind == "" {
			kind = strings.TrimSpace(stringArg(doc, "kind"))
		}
		switch kind {
		case "release":
			out["releases"] = compactItems(array(doc, "releases"), "releases", limit)
		case "recording":
			out["recordings"] = compactItems(array(doc, "recordings"), "recordings", limit)
		case "artist":
			out["artists"] = compactItems(array(doc, "artists"), "artists", limit)
		}
	case ReleaseTool:
		if release, ok := doc["release"].(map[string]any); ok {
			out["release"] = compactRecord(release, releaseKeys, 96)
		}
		out["tracks"] = compactItems(array(doc, "tracks"), "songs", limit)
	}
	return out
}

func isSummaryKey(key string) bool {
	switch key {
	case "summary", "backend", "navidrome", "importer", "status", "current_song", "artist":
		return true
	}
	return false
}

func itemsForKind(doc map[string]any, kind string) []any {
	if items, ok := doc[kind].([]any); ok {
		return items
	}
	for _, key := range []string{"items", "results", "tracks"} {
		if items, ok := doc[key].([]any); ok {
			return items
		}
	}
	return nil
}

func array(doc map[string]any, key string) []any {
	items, _ := doc[key].([]any)
	return items
}

func compactItems(items []any, kind string, limit int) []any {
	if limit <= 0 || len(items) == 0 {
		return []any{}
	}
	out := make([]any, 0, min(len(items), limit))
	for _, item := range items {
		if len(out) >= limit {
			break
		}
		object, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if matches, ok := object["matches"].([]any); ok {
			out = append(out, compactItems(matches, kind, limit-len(out))...)
			continue
		}
		if nested, ok := object["song"].(map[string]any); ok && kind == "songs" {
			object = mergeNested(object, nested)
		}
		if kind == "entries" && object["song_id"] == nil {
			if song, ok := object["song"].(map[string]any); ok {
				object = mergeNested(object, song)
			}
		}
		out = append(out, compactItem(object, kind))
	}
	return out
}

func compactFindResults(value any, limit int) []any {
	groups, ok := value.([]any)
	if !ok || limit <= 0 {
		return []any{}
	}
	out := make([]any, 0, min(len(groups), min(limit, 4)))
	for _, item := range groups {
		if len(out) >= min(limit, 4) {
			break
		}
		group, ok := item.(map[string]any)
		if !ok {
			continue
		}
		compact := map[string]any{}
		for _, key := range []string{"query", "reference", "artist", "title", "status"} {
			if text := strings.TrimSpace(stringArg(group, key)); text != "" {
				compact[key] = clamp(text, 96)
			}
		}
		compact["matches"] = compactItems(array(group, "matches"), "songs", min(limit, 4))
		out = append(out, compact)
	}
	return out
}

func compactItem(object map[string]any, kind string) map[string]any {
	switch kind {
	case "songs", "tracks":
		return compactRecord(object, songKeys, 110)
	case "albums":
		return compactRecord(object, albumKeys, 110)
	case "releases":
		return compactRecord(object, releaseKeys, 110)
	case "recordings":
		return compactRecord(object, recordingKeys, 110)
	case "artists":
		return compactRecord(object, artistKeys, 110)
	case "playlists":
		return compactRecord(object, playlistKeys, 110)
	case "entries":
		return compactRecord(object, entryKeys, 110)
	case "plays":
		return compactRecord(object, playKeys, 110)
	default:
		return compactMap(object, 2, 8)
	}
}

func compactRecord(object map[string]any, keys []string, stringLimit int) map[string]any {
	out := map[string]any{}
	for _, key := range keys {
		value, ok := object[key]
		if !ok || value == nil {
			continue
		}
		switch typed := value.(type) {
		case string:
			if strings.TrimSpace(typed) != "" {
				out[key] = clamp(typed, stringLimit)
			}
		case bool, float64:
			out[key] = typed
		case []any:
			if values, ok := stringList(typed, 6, 48); ok {
				out[key] = values
			}
		case map[string]any:
			if name := strings.TrimSpace(stringArg(typed, "name")); name != "" {
				out[key] = clamp(name, stringLimit)
			}
		}
	}
	return out
}

func stringList(values []any, maxItems, maxRunes int) ([]string, bool) {
	out := make([]string, 0, min(len(values), maxItems))
	for _, value := range values {
		if len(out) >= maxItems {
			break
		}
		text, ok := value.(string)
		if !ok || strings.TrimSpace(text) == "" {
			return nil, false
		}
		out = append(out, clamp(text, maxRunes))
	}
	return out, len(out) > 0
}

func mergeNested(outer, inner map[string]any) map[string]any {
	merged := make(map[string]any, len(inner)+len(outer))
	for key, value := range inner {
		merged[key] = value
	}
	for key, value := range outer {
		if key != "song" {
			merged[key] = value
		}
	}
	return merged
}

func compactMap(object map[string]any, depth, limit int) map[string]any {
	if depth < 0 || limit <= 0 {
		return map[string]any{}
	}
	out := map[string]any{}
	keys := make([]string, 0, len(object))
	for key := range object {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	count := 0
	for _, key := range keys {
		if count >= limit {
			break
		}
		value := object[key]
		switch typed := value.(type) {
		case string:
			out[key] = clamp(typed, 96)
		case bool, float64:
			out[key] = typed
		case map[string]any:
			out[key] = compactMap(typed, depth-1, limit)
		case []any:
			arrayOut := make([]any, 0, min(len(typed), limit))
			for _, item := range typed {
				if len(arrayOut) >= limit {
					break
				}
				switch packed := item.(type) {
				case string:
					arrayOut = append(arrayOut, clamp(packed, 80))
				case float64, bool:
					arrayOut = append(arrayOut, packed)
				case map[string]any:
					arrayOut = append(arrayOut, compactMap(packed, depth-1, limit))
				}
			}
			out[key] = arrayOut
		}
		count++
	}
	return out
}

func compactGeneric(value any, depth, stringLimit, limit int) any {
	switch typed := value.(type) {
	case string:
		return clamp(typed, stringLimit)
	case bool, float64:
		return typed
	case map[string]any:
		return compactMap(typed, depth, limit)
	case []any:
		out := make([]any, 0, min(len(typed), max(limit, 0)))
		for _, item := range typed {
			if limit >= 0 && len(out) >= limit {
				break
			}
			out = append(out, compactGeneric(item, depth-1, stringLimit, limit))
		}
		return out
	default:
		return nil
	}
}

func stringArg(object map[string]any, key string) string {
	value, _ := object[key].(string)
	return value
}

func clamp(text string, limit int) string {
	text = strings.TrimSpace(text)
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return string(runes[:limit])
}
