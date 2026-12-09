package music

import "sync"

// Index is the mutable handle around an immutable Library snapshot. Tools take
// a snapshot once per call, so a reload never changes the tracks a request is
// already reading, and the next call sees the new file set without a restart.
type Index struct {
	mu sync.RWMutex
	// writeMu serialises filesystem mutations (uploads and deletes) with each
	// other and with a reload, so two uploads cannot race for one target name.
	writeMu sync.Mutex
	dir     string
	lib     *Library
}

// emptyLibrary is the zero-value snapshot returned by a nil Index. Reads stay
// callable without a nil check at every tool site.
var emptyLibrary = &Library{byID: map[string]Track{}}

// NewIndex scans dir once and returns a mutable index over it.
func NewIndex(dir string) *Index {
	return &Index{dir: dir, lib: Scan(dir)}
}

// Dir reports the library root, or "" for a nil Index.
func (ix *Index) Dir() string {
	if ix == nil {
		return ""
	}
	return ix.dir
}

// Snapshot returns the current immutable library. The pointer is returned
// under a read lock, so a concurrent Reload either hands over the old or the
// new snapshot, never a torn one.
func (ix *Index) Snapshot() *Library {
	if ix == nil {
		return emptyLibrary
	}
	ix.mu.RLock()
	lib := ix.lib
	ix.mu.RUnlock()
	if lib == nil {
		return emptyLibrary
	}
	return lib
}

// Reload rescans the library directory and swaps in the new snapshot.
func (ix *Index) Reload() *Library {
	if ix == nil {
		return emptyLibrary
	}
	ix.writeMu.Lock()
	defer ix.writeMu.Unlock()
	return ix.reloadLocked()
}

// reloadLocked rescans and swaps. Callers must hold writeMu. Scan cannot fail,
// so the old snapshot never survives a reload.
func (ix *Index) reloadLocked() *Library {
	lib := Scan(ix.dir)
	ix.mu.Lock()
	ix.lib = lib
	ix.mu.Unlock()
	return lib
}
