package music

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIndexReloadSeesNewFile(t *testing.T) {
	dir := t.TempDir()
	ix := NewIndex(dir)
	if got := ix.Snapshot().Len(); got != 0 {
		t.Fatalf("initial Len = %d, want 0", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "New.mp3"), []byte("abc"), 0o644); err != nil {
		t.Fatalf("write track: %v", err)
	}
	ix.Reload()
	if got := ix.Snapshot().Len(); got != 1 {
		t.Fatalf("Len after Reload = %d, want 1", got)
	}
}

func TestAddFileIndexesNewTrack(t *testing.T) {
	ix := NewIndex(t.TempDir())
	track, err := ix.AddFile("", "", "Amália - Fado.mp3", strings.NewReader("abc"), 1024)
	if err != nil {
		t.Fatalf("AddFile: %v", err)
	}
	if track.Title != "Amália - Fado" || track.Artist != UnknownArtist || track.Album != UnknownAlbum {
		t.Fatalf("track = %+v, want the untagged flat fallback", track)
	}
	if track.Size != 3 {
		t.Fatalf("Size = %d, want 3", track.Size)
	}
	if _, ok := ix.Snapshot().Resolve(track.ID); !ok {
		t.Fatalf("new track %q is not resolvable", track.ID)
	}
}

func TestAddFileRejectsTraversalNames(t *testing.T) {
	ix := NewIndex(t.TempDir())
	for _, name := range []string{"../x.mp3", "/etc/x.mp3", "sub/x.mp3", "..", "."} {
		if _, err := ix.AddFile("", "", name, strings.NewReader("x"), 1024); err == nil {
			t.Fatalf("AddFile(%q) accepted a traversal name", name)
		}
	}
}

func TestAddFileRejectsUnknownExtension(t *testing.T) {
	ix := NewIndex(t.TempDir())
	if _, err := ix.AddFile("", "", "notes.txt", strings.NewReader("x"), 1024); !errors.Is(err, ErrBadExtension) {
		t.Fatalf("err = %v, want ErrBadExtension", err)
	}
}

func TestAddFileRejectsOversizedBodyAndRemovesTemp(t *testing.T) {
	dir := t.TempDir()
	ix := NewIndex(dir)
	if _, err := ix.AddFile("", "", "big.mp3", strings.NewReader("0123456789"), 4); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("err = %v, want ErrTooLarge", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read dir: %v", err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".upload-") {
			t.Fatalf("temp file %q left behind", entry.Name())
		}
	}
	if got := ix.Snapshot().Len(); got != 0 {
		t.Fatalf("Len = %d, want 0", got)
	}
}

func TestAddFileDeduplicatesName(t *testing.T) {
	dir := t.TempDir()
	original := filepath.Join(dir, ArtistsDir, UnknownArtist, UnknownAlbum, "song.mp3")
	if err := os.MkdirAll(filepath.Dir(original), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(original, []byte("old"), 0o644); err != nil {
		t.Fatalf("write original: %v", err)
	}
	ix := NewIndex(dir)
	track, err := ix.AddFile("", "", "song.mp3", strings.NewReader("new"), 1024)
	if err != nil {
		t.Fatalf("AddFile: %v", err)
	}
	if got, want := filepath.Base(track.AbsPath), "song-2.mp3"; got != want {
		t.Fatalf("stored name = %q, want %q", got, want)
	}
	data, err := os.ReadFile(original)
	if err != nil {
		t.Fatalf("read original: %v", err)
	}
	if string(data) != "old" {
		t.Fatalf("original was overwritten: %q", data)
	}
}

func TestAddFileDisabledWhenCapIsZero(t *testing.T) {
	ix := NewIndex(t.TempDir())
	if _, err := ix.AddFile("", "", "song.mp3", strings.NewReader("x"), 0); !errors.Is(err, ErrUploadsDisabled) {
		t.Fatalf("err = %v, want ErrUploadsDisabled", err)
	}
}

func TestDeleteFileRemovesTrack(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "song.mp3"), []byte("abc"), 0o644); err != nil {
		t.Fatalf("write track: %v", err)
	}
	ix := NewIndex(dir)
	track, ok := ix.Snapshot().Resolve(trackID("song.mp3"))
	if !ok {
		t.Fatalf("fixture track not indexed: %+v", ix.Snapshot().Tracks())
	}
	if err := ix.DeleteFile(track.ID); err != nil {
		t.Fatalf("DeleteFile: %v", err)
	}
	if _, err := os.Stat(track.AbsPath); !os.IsNotExist(err) {
		t.Fatalf("file still exists: %v", err)
	}
	if got := ix.Snapshot().Len(); got != 0 {
		t.Fatalf("Len = %d, want 0", got)
	}
}

func TestDeleteFileUnknownID(t *testing.T) {
	ix := NewIndex(t.TempDir())
	if err := ix.DeleteFile("deadbeefdeadbeef"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestDeleteFileRefusesPathOutsideRoot(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.mp3")
	if err := os.WriteFile(outside, []byte("keep"), 0o644); err != nil {
		t.Fatalf("write outside track: %v", err)
	}
	lib := &Library{
		dir:  dir,
		byID: map[string]Track{"evil": {ID: "evil", AbsPath: outside}},
	}
	ix := &Index{dir: dir, lib: lib}
	if err := ix.DeleteFile("evil"); !errors.Is(err, ErrOutsideRoot) {
		t.Fatalf("err = %v, want ErrOutsideRoot", err)
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatalf("outside file was removed: %v", err)
	}
}
