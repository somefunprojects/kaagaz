package workspace

import (
	"bytes"
	"runtime"
	"sync"
	"weak"
)

// blob is one file's bytes, held once per process: every workspace's
// snapshot whose file has the same SHA-256 points at the same blob. The
// bytes are never written after the read that made them.
type blob struct{ b []byte }

// store finds the live blob for a hash. It holds weak pointers only: a blob
// goes when no snapshot (no open index) refers to it, and its entry is
// removed by the blob's cleanup. No disk, no base branch.
var store = struct {
	mu sync.Mutex
	m  map[Blob]weak.Pointer[blob]
}{m: map[Blob]weak.Pointer[blob]{}}

type storeKey struct {
	sum Blob
	wp  weak.Pointer[blob]
}

// intern returns the process's blob for data (sum is its SHA-256), adding
// data as it if none is live. The bytes are compared outside the lock.
func intern(sum Blob, data []byte) *blob {
	store.mu.Lock()
	c := store.m[sum].Value()
	if c == nil {
		c = &blob{b: data}
		wp := weak.Make(c)
		store.m[sum] = wp
		runtime.AddCleanup(c, forget, storeKey{sum, wp})
		store.mu.Unlock()
		return c
	}
	store.mu.Unlock()
	if bytes.Equal(c.b, data) {
		return c
	}
	return &blob{b: data} // a SHA-256 collision: kept unshared
}

// forget drops a dead blob's entry unless a newer blob took its place.
func forget(k storeKey) {
	store.mu.Lock()
	if store.m[k.sum] == k.wp {
		delete(store.m, k.sum)
	}
	store.mu.Unlock()
}
