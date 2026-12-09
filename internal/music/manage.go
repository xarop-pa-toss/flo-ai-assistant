package music

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var (
	// ErrBadExtension rejects a file the library could never play.
	ErrBadExtension = errors.New("music: unsupported audio extension")
	// ErrTooLarge rejects an upload that arrives over the configured cap.
	ErrTooLarge = errors.New("music: file exceeds the upload limit")
	// ErrNotFound reports an id that is not in the current snapshot.
	ErrNotFound = errors.New("music: track not found")
	// ErrOutsideRoot rejects a path that does not resolve inside the library.
	ErrOutsideRoot = errors.New("music: path is outside the library")
	// ErrInvalidName rejects an artist or album that is not one safe path element.
	ErrInvalidName = errors.New("music: invalid artist or album name")
	// ErrUploadsDisabled reports a zero upload cap.
	ErrUploadsDisabled = errors.New("music: uploads are disabled")
)

// AddFile copies one uploaded audio file into artists/<artist>/<album>/. The
// name is reduced to its base component, extensions outside audioExtensions
// are refused, an existing name is never overwritten, and the index is
// reloaded before the new track is returned. Empty artist/album values mean
// the UnknownArtist/UnknownAlbum display buckets; any value that is not one
// safe path element is rejected.
func (ix *Index) AddFile(artist, album, name string, r io.Reader, maxBytes int64) (Track, error) {
	if ix == nil || r == nil {
		return Track{}, ErrUploadsDisabled
	}
	if maxBytes <= 0 {
		return Track{}, ErrUploadsDisabled
	}
	artist, err := sanitizeSegment(artist, UnknownArtist)
	if err != nil {
		return Track{}, err
	}
	album, err = sanitizeSegment(album, UnknownAlbum)
	if err != nil {
		return Track{}, err
	}
	raw := strings.TrimSpace(name)
	base := filepath.Base(raw)
	if base == "" || base == "." || base == ".." || base == string(filepath.Separator) {
		return Track{}, ErrOutsideRoot
	}
	// filepath.Base would silently turn "../x.mp3" into "x.mp3". Uploads never
	// carry a directory, so any path component is a traversal attempt.
	if base != raw {
		return Track{}, ErrOutsideRoot
	}
	ext := strings.ToLower(filepath.Ext(base))
	if _, ok := audioExtensions[ext]; !ok {
		return Track{}, ErrBadExtension
	}

	dir := ix.Dir()
	if dir == "" {
		return Track{}, ErrUploadsDisabled
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return Track{}, fmt.Errorf("resolve music dir: %w", err)
	}
	targetDir := filepath.Join(absDir, ArtistsDir, artist, album)
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return Track{}, fmt.Errorf("create music dir: %w", err)
	}

	ix.writeMu.Lock()
	defer ix.writeMu.Unlock()

	// The temp file lives in the target directory so the final rename stays on
	// one filesystem and is atomic.
	tmp, err := os.CreateTemp(targetDir, ".upload-*")
	if err != nil {
		return Track{}, fmt.Errorf("create upload temp file: %w", err)
	}
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
	}
	written, err := io.Copy(tmp, io.LimitReader(r, maxBytes+1))
	if err != nil {
		cleanup()
		return Track{}, fmt.Errorf("write upload: %w", err)
	}
	if written > maxBytes {
		cleanup()
		return Track{}, ErrTooLarge
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return Track{}, fmt.Errorf("sync upload: %w", err)
	}
	// CreateTemp makes 0600; a library file is ordinary household data the
	// operator may copy around, so widen it to the usual 0644.
	if err := tmp.Chmod(0o644); err != nil {
		cleanup()
		return Track{}, fmt.Errorf("chmod upload: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmp.Name())
		return Track{}, fmt.Errorf("close upload: %w", err)
	}

	target := uniqueName(targetDir, base)
	final := filepath.Join(targetDir, target)
	if err := os.Rename(tmp.Name(), final); err != nil {
		_ = os.Remove(tmp.Name())
		return Track{}, fmt.Errorf("install upload: %w", err)
	}

	lib := ix.reloadLocked()
	for _, candidate := range lib.Tracks() {
		if candidate.AbsPath == final {
			return candidate, nil
		}
	}
	return Track{}, ErrNotFound
}

// DeleteFile removes one indexed file. It refuses any path that does not sit
// inside the library root, even if a crafted snapshot says otherwise.
func (ix *Index) DeleteFile(id string) error {
	if ix == nil {
		return ErrNotFound
	}
	ix.writeMu.Lock()
	defer ix.writeMu.Unlock()

	track, ok := ix.Snapshot().Resolve(id)
	if !ok {
		return ErrNotFound
	}
	root := ix.dir
	if abs, err := filepath.Abs(root); err == nil {
		root = abs
	}
	rel, err := filepath.Rel(root, track.AbsPath)
	if err != nil || filepath.IsAbs(rel) {
		return ErrOutsideRoot
	}
	rel = filepath.Clean(rel)
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return ErrOutsideRoot
	}

	if err := os.Remove(track.AbsPath); err != nil {
		if os.IsNotExist(err) {
			return ErrNotFound
		}
		return fmt.Errorf("delete track: %w", err)
	}
	pruneEmptyDirs(root, filepath.Dir(track.AbsPath))
	ix.reloadLocked()
	return nil
}

// sanitizeSegment turns an upload's artist/album field into exactly one safe
// path element. Empty-after-trim values take the display fallback; separators,
// dot-dot, NUL, and anything filepath.Base would change are rejected.
func sanitizeSegment(raw, fallback string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return fallback, nil
	}
	if strings.ContainsAny(value, "/\\\x00") || strings.Contains(value, "..") {
		return "", ErrInvalidName
	}
	if value == "." || value == ".." || filepath.Base(value) != value {
		return "", ErrInvalidName
	}
	return value, nil
}

// pruneEmptyDirs removes the deleted track's album and artist directories when
// they became empty, stopping at the library root or the artists container. A
// non-empty directory makes os.Remove fail, which ends the walk.
func pruneEmptyDirs(root, start string) {
	dir := filepath.Clean(start)
	root = filepath.Clean(root)
	artistsRoot := filepath.Join(root, ArtistsDir)
	for dir != root && dir != artistsRoot && strings.HasPrefix(dir, root+string(filepath.Separator)) {
		if err := os.Remove(dir); err != nil {
			return
		}
		dir = filepath.Dir(dir)
	}
}

// uniqueName picks the first free "stem[-n].ext" in dir, never reusing a name
// that already exists.
func uniqueName(dir, base string) string {
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	name := base
	for n := 2; n <= MaxTracks+2; n++ {
		if _, err := os.Lstat(filepath.Join(dir, name)); os.IsNotExist(err) {
			return name
		}
		name = fmt.Sprintf("%s-%d%s", stem, n, ext)
	}
	return fmt.Sprintf("%s-%d%s", stem, time.Now().UnixNano(), ext)
}
