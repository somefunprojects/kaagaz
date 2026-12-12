package mbuf

import (
	"fmt"
	"runtime"
	"testing"
	"weak"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/rope"
)

//go:noinline
func probeNonReviewHome(t *testing.T, ix *Index[*Excerpt], i int) weak.Pointer[buffer.Snapshot] {
	t.Helper()
	buf := buffer.New(rope.FromString(fmt.Sprintf("package p%d\nfunc F() {}\n", i)), buffer.Options{})
	snap := buf.Snapshot()
	wp := weak.Make(snap)
	if _, _, _, ok := ix.Home(fmt.Sprintf("nonreview/f%03d.go", i), snap, 0, 0); ok {
		t.Fatalf("premise: non-review file %d matched an excerpt", i)
	}
	return wp
}

// TestZZSMHomeNonReviewPathRetainsSnapshot proves that Index.Home populates
// homes.files even when path has no live excerpts in the index (len(las) == 0).
// In a long session, ui's foldOf calls snap.Home(v.Path, bs, first, last) for
// open tabs with comments whenever any review item is folded; every non-review
// path queried leaks a map entry and pins its *buffer.Snapshot (rope, markers,
// log, raw bytes) until the index is rebuilt or bumped.
func TestZZSMHomeNonReviewPathRetainsSnapshot(t *testing.T) {
	ix := newIndex[*Excerpt]()
	const n = 64
	ptrs := make([]weak.Pointer[buffer.Snapshot], n)
	for i := range n {
		ptrs[i] = probeNonReviewHome(t, ix, i)
	}
	for range 5 {
		runtime.GC()
	}
	ix.homes.mu.Lock()
	gotEntries := len(ix.homes.files)
	ix.homes.mu.Unlock()
	alive := 0
	for _, p := range ptrs {
		if p.Value() != nil {
			alive++
		}
	}
	if gotEntries != 0 || alive != 0 {
		t.Fatalf("Index.Home on %d paths not in ix.lives retained %d homes.files entries and pinned %d snapshots (want 0, 0)", n, gotEntries, alive)
	}
}
