// Package music indexes the operator's local audio library. It owns only
// filesystem discovery and byte serving: playback happens in the browser, so
// the server never decodes or streams anything by itself.
package music

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"
)

const (
	// MaxTracks caps the in-memory index. A household library that large is a
	// configuration mistake, not a target.
	MaxTracks = 5000
	// maxTrackBytes skips oversized files so the scanner never indexes
	// something a Range request cannot comfortably serve.
	maxTrackBytes = 200 << 20
	// searchLimit bounds Search results so a two-letter query cannot flood a
	// tool result.
	searchLimit = 20
)

// audioExtensions is the playable set, matched case-insensitively.
var audioExtensions = map[string]struct{}{
	".mp3":  {},
	".m4a":  {},
	".aac":  {},
	".ogg":  {},
	".oga":  {},
	".flac": {},
	".wav":  {},
}

// Track is one indexed audio file. ID is stable across restarts because it
// derives from the path relative to the library root.
type Track struct {
	ID      string
	Title   string
	Artist  string
	AbsPath string
	Size    int64
	ModTime time.Time
}

// Library is an immutable after Scan index. Reads are lock-free for callers
// because the maps and slice are never mutated after construction.
type Library struct {
	dir    string
	tracks []Track
	byID   map[string]Track
}

// Scan indexes dir (recursively) and returns a Library. A missing or
// unreadable directory yields an empty library with one log line; it never
// fails startup. Symlinks, including symlinked directories, are skipped.
func Scan(dir string) *Library {
	lib := &Library{dir: dir, byID: make(map[string]Track)}
	root := strings.TrimSpace(dir)
	if root == "" {
		return lib
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		log.Printf("music: library directory %q is unusable: %v", root, err)
		return lib
	}
	info, err := os.Stat(abs)
	if err != nil {
		log.Printf("music: library directory %q not found; library is empty", abs)
		return lib
	}
	if !info.IsDir() {
		log.Printf("music: library path %q is not a directory; library is empty", abs)
		return lib
	}

	walkErr := filepath.WalkDir(abs, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			log.Printf("music: skipping %s: %v", path, err)
			if entry != nil && entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		// WalkDir never follows symlinks; skipping them explicitly also keeps
		// symlinked files out of the index.
		if entry.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		if entry.IsDir() {
			return nil
		}
		if len(lib.tracks) >= MaxTracks {
			return fs.SkipAll
		}
		ext := strings.ToLower(filepath.Ext(entry.Name()))
		if _, ok := audioExtensions[ext]; !ok {
			return nil
		}
		fileInfo, err := entry.Info()
		if err != nil {
			log.Printf("music: skipping %s: %v", path, err)
			return nil
		}
		if fileInfo.Size() > maxTrackBytes {
			log.Printf("music: skipping %s: file exceeds %d bytes", path, maxTrackBytes)
			return nil
		}
		rel, err := filepath.Rel(abs, path)
		if err != nil {
			log.Printf("music: skipping %s: %v", path, err)
			return nil
		}
		rel = filepath.ToSlash(rel)
		track := Track{
			ID:      trackID(rel),
			AbsPath: path,
			Size:    fileInfo.Size(),
			ModTime: fileInfo.ModTime(),
		}
		track.Title, track.Artist = splitArtistTitle(strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name())))
		lib.tracks = append(lib.tracks, track)
		lib.byID[track.ID] = track
		return nil
	})
	if walkErr != nil && !errors.Is(walkErr, fs.SkipAll) {
		log.Printf("music: library scan stopped early: %v", walkErr)
	}
	// A stable title order makes ranking deterministic and lets Search rely on
	// a stable sort by score alone.
	sort.Slice(lib.tracks, func(i, j int) bool {
		left, right := fold(lib.tracks[i].Title), fold(lib.tracks[j].Title)
		if left != right {
			return left < right
		}
		return lib.tracks[i].ID < lib.tracks[j].ID
	})
	return lib
}

// Len reports how many tracks were indexed.
func (l *Library) Len() int {
	if l == nil {
		return 0
	}
	return len(l.tracks)
}

// Tracks returns a copy of the indexed tracks in title order.
func (l *Library) Tracks() []Track {
	if l == nil {
		return nil
	}
	out := make([]Track, len(l.tracks))
	copy(out, l.tracks)
	return out
}

// Resolve returns the track with the given id.
func (l *Library) Resolve(id string) (Track, bool) {
	if l == nil {
		return Track{}, false
	}
	track, ok := l.byID[strings.TrimSpace(id)]
	return track, ok
}

// Search matches a case/accent-insensitive substring of title or artist and
// ranks exact title, title prefix, artist prefix, then substring. At most
// searchLimit tracks are returned.
func (l *Library) Search(query string) []Track {
	if l == nil {
		return nil
	}
	q := fold(strings.TrimSpace(query))
	if q == "" {
		return nil
	}
	type match struct {
		rank  int
		track Track
	}
	matches := make([]match, 0, searchLimit)
	for _, track := range l.tracks {
		title, artist := fold(track.Title), fold(track.Artist)
		rank := -1
		switch {
		case title == q:
			rank = 0
		case strings.HasPrefix(title, q):
			rank = 1
		case artist != "" && strings.HasPrefix(artist, q):
			rank = 2
		case strings.Contains(title, q) || strings.Contains(artist, q):
			rank = 3
		}
		if rank >= 0 {
			matches = append(matches, match{rank: rank, track: track})
		}
	}
	// tracks are title-sorted, so a stable sort by rank is deterministic.
	sort.SliceStable(matches, func(i, j int) bool { return matches[i].rank < matches[j].rank })
	if len(matches) > searchLimit {
		matches = matches[:searchLimit]
	}
	out := make([]Track, len(matches))
	for i, m := range matches {
		out[i] = m.track
	}
	return out
}

// Serve writes one track with http.ServeContent so Range and
// If-Modified-Since requests work without buffering the whole file.
func (l *Library) Serve(w http.ResponseWriter, r *http.Request, track Track) {
	file, err := os.Open(track.AbsPath)
	if err != nil {
		http.Error(w, "track unavailable", http.StatusInternalServerError)
		return
	}
	defer func() { _ = file.Close() }()
	w.Header().Set("Content-Type", contentType(track.AbsPath))
	w.Header().Set("Accept-Ranges", "bytes")
	http.ServeContent(w, r, filepath.Base(track.AbsPath), track.ModTime, file)
}

// trackID is hex(sha256(relativeSlashPath))[:16].
func trackID(relSlashPath string) string {
	sum := sha256.Sum256([]byte(relSlashPath))
	return hex.EncodeToString(sum[:])[:16]
}

// splitArtistTitle parses "Artist - Title"; anything else is a bare title.
func splitArtistTitle(base string) (title, artist string) {
	const separator = " - "
	if artistPart, titlePart, ok := strings.Cut(base, separator); ok {
		artistPart = strings.TrimSpace(artistPart)
		titlePart = strings.TrimSpace(titlePart)
		if artistPart != "" && titlePart != "" {
			return titlePart, artistPart
		}
	}
	return strings.TrimSpace(base), ""
}

// contentType maps an extension to an audio MIME type, falling back to
// audio/mpeg for unknown playable extensions.
func contentType(path string) string {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".m4a":
		return "audio/mp4"
	case ".flac":
		return "audio/flac"
	}
	if byExtension := mime.TypeByExtension(ext); byExtension != "" {
		return byExtension
	}
	return "audio/mpeg"
}

// fold lowercases and strips the Portuguese accents Flo's household types, so
// "musica" finds "Música" without a new dependency.
func fold(s string) string {
	return strings.Map(func(r rune) rune {
		r = unicode.ToLower(r)
		switch r {
		case 'á', 'à', 'â', 'ã', 'ä', 'å':
			return 'a'
		case 'é', 'è', 'ê', 'ë':
			return 'e'
		case 'í', 'ì', 'î', 'ï':
			return 'i'
		case 'ó', 'ò', 'ô', 'õ', 'ö':
			return 'o'
		case 'ú', 'ù', 'û', 'ü':
			return 'u'
		case 'ç':
			return 'c'
		case 'ñ':
			return 'n'
		case 'ý', 'ÿ':
			return 'y'
		}
		return r
	}, s)
}
