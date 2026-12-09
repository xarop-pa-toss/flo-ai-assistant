package music_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/music"
)

// writeTrack creates one file under dir, creating parent directories.
func writeTrack(t *testing.T, dir, rel string, content []byte) string {
	t.Helper()
	full := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", full, err)
	}
	if err := os.WriteFile(full, content, 0o644); err != nil {
		t.Fatalf("write %s: %v", full, err)
	}
	return full
}

func byTitle(tracks []music.Track) map[string]music.Track {
	out := make(map[string]music.Track, len(tracks))
	for _, track := range tracks {
		out[track.Title] = track
	}
	return out
}

func TestTrackIDStableAcrossScans(t *testing.T) {
	dir := t.TempDir()
	writeTrack(t, dir, "nested/Artist - Song.mp3", []byte("one"))

	first := music.Scan(dir)
	second := music.Scan(dir)
	if first.Len() != 1 || second.Len() != 1 {
		t.Fatalf("library sizes = %d/%d, want 1/1", first.Len(), second.Len())
	}
	a, b := first.Tracks()[0], second.Tracks()[0]
	if a.ID != b.ID {
		t.Fatalf("track id changed across scans: %q vs %q", a.ID, b.ID)
	}
	if len(a.ID) != 16 {
		t.Fatalf("track id = %q, want 16 hex characters", a.ID)
	}
	if strings.Trim(a.ID, "0123456789abcdef") != "" {
		t.Fatalf("track id = %q, want lowercase hex", a.ID)
	}
}

func TestScanParsesArtistAndTitle(t *testing.T) {
	dir := t.TempDir()
	writeTrack(t, dir, "artists/Amália/Com Que Voz/Fado.mp3", []byte("one"))
	writeTrack(t, dir, "Just A Title.flac", []byte("two"))
	writeTrack(t, dir, "Artist - Song.mp3", []byte("three"))

	tracks := byTitle(music.Scan(dir).Tracks())
	if got := tracks["Fado"]; got.Artist != "Amália" || got.Album != "Com Que Voz" {
		t.Fatalf("nested track = %+v, want artist Amália / album Com Que Voz", got)
	}
	// Flat files keep the whole filename as title, with the display fallbacks.
	for _, title := range []string{"Just A Title", "Artist - Song"} {
		if got := tracks[title]; got.Artist != music.UnknownArtist || got.Album != music.UnknownAlbum {
			t.Fatalf("flat track %q = %+v, want Sem artista/Sem álbum", title, got)
		}
	}
}

func TestScanRecursesIntoNestedDirectories(t *testing.T) {
	dir := t.TempDir()
	writeTrack(t, dir, "a/b/c/Deep.ogg", []byte("one"))

	if got := music.Scan(dir).Len(); got != 1 {
		t.Fatalf("library size = %d, want 1", got)
	}
}

func TestScanSkipsSymlinks(t *testing.T) {
	outside := t.TempDir()
	writeTrack(t, outside, "outside.mp3", []byte("outside"))
	writeTrack(t, outside, "outside-dir/inside.mp3", []byte("inside"))

	dir := t.TempDir()
	writeTrack(t, dir, "real.mp3", []byte("real"))
	if err := os.Symlink(filepath.Join(outside, "outside.mp3"), filepath.Join(dir, "linked.mp3")); err != nil {
		t.Skipf("symlinks unsupported: %v", err)
	}
	if err := os.Symlink(filepath.Join(outside, "outside-dir"), filepath.Join(dir, "linked-dir")); err != nil {
		t.Skipf("symlinks unsupported: %v", err)
	}

	lib := music.Scan(dir)
	if lib.Len() != 1 {
		t.Fatalf("library size = %d, want only the real file: %v", lib.Len(), lib.Tracks())
	}
	if lib.Tracks()[0].Title != "real" {
		t.Fatalf("indexed %q, want real", lib.Tracks()[0].Title)
	}
}

func TestScanSkipsOversizedFiles(t *testing.T) {
	dir := t.TempDir()
	big := writeTrack(t, dir, "big.mp3", nil)
	file, err := os.OpenFile(big, os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatalf("open big: %v", err)
	}
	// Sparse file just over the 200 MB cap: no bytes are actually written.
	if err := file.Truncate(200<<20 + 1); err != nil {
		_ = file.Close()
		t.Fatalf("truncate big: %v", err)
	}
	if err := file.Close(); err != nil {
		t.Fatalf("close big: %v", err)
	}
	writeTrack(t, dir, "small.mp3", []byte("small"))

	lib := music.Scan(dir)
	if lib.Len() != 1 || lib.Tracks()[0].Title != "small" {
		t.Fatalf("library = %v, want only small", lib.Tracks())
	}
}

func TestScanFiltersExtensionsCaseInsensitively(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"a.mp3", "b.M4A", "c.Aac", "d.ogg", "e.oga", "f.flac", "g.WAV"} {
		writeTrack(t, dir, name, []byte("x"))
	}
	for _, name := range []string{"note.txt", "movie.mp4", "cover.jpg", "no-extension"} {
		writeTrack(t, dir, name, []byte("x"))
	}

	if got := music.Scan(dir).Len(); got != 7 {
		t.Fatalf("library size = %d, want 7: %v", got, byTitle(music.Scan(dir).Tracks()))
	}
}

func TestSearchFoldsAccentsAndRanks(t *testing.T) {
	dir := t.TempDir()
	writeTrack(t, dir, "Música.mp3", []byte("exact"))
	writeTrack(t, dir, "Música Nova.mp3", []byte("prefix"))
	writeTrack(t, dir, "Grande Música.mp3", []byte("substring"))
	writeTrack(t, dir, "Silêncio.mp3", []byte("unrelated"))

	results := music.Scan(dir).Search("musica")
	if len(results) != 3 {
		t.Fatalf("results = %v, want 3", results)
	}
	want := []string{"Música", "Música Nova", "Grande Música"}
	for i, title := range want {
		if results[i].Title != title {
			t.Fatalf("rank %d = %q, want %q (all: %v)", i, results[i].Title, title, results)
		}
	}
	if got := music.Scan(dir).Search("SILENCIO"); len(got) != 1 || got[0].Title != "Silêncio" {
		t.Fatalf("accent-insensitive search = %v, want Silêncio", got)
	}
}

func TestSearchRanksArtistPrefix(t *testing.T) {
	dir := t.TempDir()
	writeTrack(t, dir, "artists/Amália/Com Que Voz/Fado.mp3", []byte("one"))
	writeTrack(t, dir, "Fado de Amália.mp3", []byte("two"))

	results := music.Scan(dir).Search("amalia")
	if len(results) != 2 {
		t.Fatalf("results = %v, want 2", results)
	}
	if results[0].Title != "Fado" || results[0].Artist != "Amália" {
		t.Fatalf("first result = %v, want the artist-prefixed track", results[0])
	}
}

func TestSearchCapsResults(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 30; i++ {
		writeTrack(t, dir, "Track "+string(rune('A'+i%26))+string(rune('a'+i/26))+".mp3", []byte("x"))
	}
	if got := len(music.Scan(dir).Search("track")); got != 20 {
		t.Fatalf("result count = %d, want 20", got)
	}
}

func TestServeTrackRange(t *testing.T) {
	dir := t.TempDir()
	body := []byte("0123456789abcdefghij")
	writeTrack(t, dir, "Artist - Song.mp3", body)

	lib := music.Scan(dir)
	track, ok := lib.Resolve(lib.Tracks()[0].ID)
	if !ok {
		t.Fatal("Resolve failed for an indexed track")
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/music/track/"+track.ID, nil)
	req.Header.Set("Range", "bytes=0-9")
	lib.Serve(rec, req, track)

	if rec.Code != http.StatusPartialContent {
		t.Fatalf("status = %d, want 206", rec.Code)
	}
	if got, want := rec.Header().Get("Content-Range"), "bytes 0-9/20"; got != want {
		t.Fatalf("Content-Range = %q, want %q", got, want)
	}
	if got, want := rec.Header().Get("Accept-Ranges"), "bytes"; got != want {
		t.Fatalf("Accept-Ranges = %q, want %q", got, want)
	}
	if got, want := rec.Header().Get("Content-Type"), "audio/mpeg"; got != want {
		t.Fatalf("Content-Type = %q, want %q", got, want)
	}
	if got := rec.Body.String(); got != "0123456789" {
		t.Fatalf("body = %q, want the first 10 bytes", got)
	}
}

func TestServeTrackContentTypes(t *testing.T) {
	dir := t.TempDir()
	writeTrack(t, dir, "lossless.flac", []byte("x"))
	writeTrack(t, dir, "apple.m4a", []byte("x"))
	lib := music.Scan(dir)
	for title, want := range map[string]string{"lossless": "audio/flac", "apple": "audio/mp4"} {
		track, ok := lib.Resolve(byTitle(lib.Tracks())[title].ID)
		if !ok {
			t.Fatalf("Resolve(%q) failed", title)
		}
		rec := httptest.NewRecorder()
		lib.Serve(rec, httptest.NewRequest(http.MethodGet, "/", nil), track)
		if got := rec.Header().Get("Content-Type"); got != want {
			t.Fatalf("%s Content-Type = %q, want %q", title, got, want)
		}
	}
}

func TestResolveUnknownID(t *testing.T) {
	if _, ok := music.Scan(t.TempDir()).Resolve("deadbeefdeadbeef"); ok {
		t.Fatal("Resolve accepted an unknown id")
	}
}

func TestScanMissingDirectoryIsEmpty(t *testing.T) {
	lib := music.Scan(filepath.Join(t.TempDir(), "no-such-dir"))
	if lib.Len() != 0 {
		t.Fatalf("library size = %d, want 0", lib.Len())
	}
	if len(lib.Search("anything")) != 0 {
		t.Fatal("empty library returned search results")
	}
}
