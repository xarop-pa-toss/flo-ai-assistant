package music_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/music"
)

func TestScanBuildsArtistAlbumTree(t *testing.T) {
	dir := t.TempDir()
	writeTrack(t, dir, "artists/Limp Bizkit/Significant Other/Nookie.mp3", []byte("a"))
	writeTrack(t, dir, "artists/Limp Bizkit/Chocolate Starfish/My Generation.mp3", []byte("b"))
	writeTrack(t, dir, "artists/Limp Bizkit/Chocolate Starfish/Hot Dog.mp3", []byte("c"))
	writeTrack(t, dir, "legacy/Old Song.mp3", []byte("d"))

	artists := music.Scan(dir).Artists()
	if len(artists) != 2 {
		t.Fatalf("artists = %+v, want two", artists)
	}
	if artists[0].Name != "Limp Bizkit" || artists[1].Name != music.UnknownArtist {
		t.Fatalf("artist order = %q, %q, want Limp Bizkit then Sem artista", artists[0].Name, artists[1].Name)
	}
	albums := artists[0].Albums
	if len(albums) != 2 || albums[0].Name != "Chocolate Starfish" || albums[1].Name != "Significant Other" {
		t.Fatalf("albums = %+v, want Chocolate Starfish then Significant Other", albums)
	}
	if len(albums[0].Tracks) != 2 || albums[0].Tracks[0].Title != "Hot Dog" || albums[0].Tracks[1].Title != "My Generation" {
		t.Fatalf("tracks = %+v, want Hot Dog then My Generation", albums[0].Tracks)
	}
	if got := artists[1].Albums[0].Name; got != music.UnknownAlbum {
		t.Fatalf("legacy album = %q, want %q", got, music.UnknownAlbum)
	}
}

func TestAddFileRejectsInvalidArtistOrAlbum(t *testing.T) {
	ix := music.NewIndex(t.TempDir())
	for _, tc := range []struct{ artist, album string }{
		{"../../etc", "Album"},
		{"a/b", "Album"},
		{"Artist", `a\b`},
		{"..", "Album"},
		{"Artist", ".."},
		{".", "Album"},
		{"Art\x00ist", "Album"},
	} {
		if _, err := ix.AddFile(tc.artist, tc.album, "song.mp3", strings.NewReader("x"), 1024); !errors.Is(err, music.ErrInvalidName) {
			t.Fatalf("AddFile(%q, %q) err = %v, want ErrInvalidName", tc.artist, tc.album, err)
		}
	}
}

func TestAddFileEmptyFieldsUseSemFallbacks(t *testing.T) {
	dir := t.TempDir()
	ix := music.NewIndex(dir)
	track, err := ix.AddFile("   ", "", "song.mp3", strings.NewReader("abc"), 1024)
	if err != nil {
		t.Fatalf("AddFile: %v", err)
	}
	if track.Artist != music.UnknownArtist || track.Album != music.UnknownAlbum {
		t.Fatalf("track = %+v, want Sem artista/Sem álbum", track)
	}
	want := filepath.Join(dir, music.ArtistsDir, music.UnknownArtist, music.UnknownAlbum, "song.mp3")
	if track.AbsPath != want {
		t.Fatalf("path = %q, want %q", track.AbsPath, want)
	}
	info, err := os.Stat(track.AbsPath)
	if err != nil {
		t.Fatalf("stat upload: %v", err)
	}
	if info.Mode().Perm() != 0o644 {
		t.Fatalf("file mode = %o, want 644", info.Mode().Perm())
	}
}

func TestAddFileVisibleOnNextSnapshotWithoutReload(t *testing.T) {
	ix := music.NewIndex(t.TempDir())
	before := ix.Snapshot()
	if before.Len() != 0 {
		t.Fatalf("initial Len = %d, want 0", before.Len())
	}
	track, err := ix.AddFile("Limp Bizkit", "Chocolate Starfish", "Hot Dog.mp3", strings.NewReader("abc"), 1024)
	if err != nil {
		t.Fatalf("AddFile: %v", err)
	}
	after := ix.Snapshot()
	if after.Len() != 1 {
		t.Fatalf("Len after upload = %d, want 1", after.Len())
	}
	if _, ok := after.Resolve(track.ID); !ok {
		t.Fatalf("uploaded track %q is not resolvable immediately", track.ID)
	}
	if after == before {
		t.Fatal("AddFile returned the same snapshot; index did not reload")
	}
}

func TestDeleteFilePrunesEmptyArtistAndAlbumDirs(t *testing.T) {
	dir := t.TempDir()
	writeTrack(t, dir, "artists/Limp Bizkit/Chocolate Starfish/Hot Dog.mp3", []byte("abc"))
	ix := music.NewIndex(dir)
	track, ok := ix.Snapshot().Resolve(trackIDFor(t, dir, "artists/Limp Bizkit/Chocolate Starfish/Hot Dog.mp3"))
	if !ok {
		t.Fatalf("fixture track not indexed: %+v", ix.Snapshot().Tracks())
	}
	if err := ix.DeleteFile(track.ID); err != nil {
		t.Fatalf("DeleteFile: %v", err)
	}
	for _, gone := range []string{
		filepath.Join(dir, "artists", "Limp Bizkit", "Chocolate Starfish"),
		filepath.Join(dir, "artists", "Limp Bizkit"),
	} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Fatalf("directory %q survived delete: %v", gone, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "artists")); err != nil {
		t.Fatalf("artists root should stay: %v", err)
	}
}

func TestDeleteFileKeepsDirWithSiblingTrack(t *testing.T) {
	dir := t.TempDir()
	writeTrack(t, dir, "artists/Limp Bizkit/Chocolate Starfish/Hot Dog.mp3", []byte("abc"))
	writeTrack(t, dir, "artists/Limp Bizkit/Chocolate Starfish/My Generation.mp3", []byte("abc"))
	ix := music.NewIndex(dir)
	track, ok := ix.Snapshot().Resolve(trackIDFor(t, dir, "artists/Limp Bizkit/Chocolate Starfish/Hot Dog.mp3"))
	if !ok {
		t.Fatalf("fixture track not indexed: %+v", ix.Snapshot().Tracks())
	}
	if err := ix.DeleteFile(track.ID); err != nil {
		t.Fatalf("DeleteFile: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "artists", "Limp Bizkit", "Chocolate Starfish")); err != nil {
		t.Fatalf("non-empty album dir was pruned: %v", err)
	}
}

// trackIDFor derives the id the index must assign to a slash-relative path.
func trackIDFor(t *testing.T, dir, rel string) string {
	t.Helper()
	lib := music.Scan(dir)
	for _, track := range lib.Tracks() {
		if track.AbsPath == filepath.Join(dir, filepath.FromSlash(rel)) {
			return track.ID
		}
	}
	t.Fatalf("no track at %q in %+v", rel, lib.Tracks())
	return ""
}
