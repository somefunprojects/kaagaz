package serve

import (
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
)

// Finding 1 (SMALL, this fix's — Attack 3):
// feed.goName calls fileid.New(f.root) on every invocation, so hoverRest's
// dirty() runs fileid.New(f.root) once per unsaved non-Go buffer on every
// check (3 checks per pointer rest: before the slot, inside the slot, and
// after HoverAt). With N unsaved non-Go buffers (e.g. 20 .md files), a single
// rest canonicalizes the workspace root and probes case-folding 3*N = 60 times
// (and on non-darwin OSes ReadDir-lists every ancestor directory from / down
// to f.root 60 times per rest), instead of reusing a Names table (or at most
// building one per dirty() call).
func TestZZRev2HoverClosesSavedGoNameRebuildsFileidPerBuffer(t *testing.T) {
	r := newCsRig(t, false)
	e := r.editor()
	e.warm()

	var rootEvals atomic.Int64
	stop := diskguard.Observe(func(op, path string) {
		if op == "evalsymlinks" && path == r.root {
			rootEvals.Add(1)
		}
	})
	defer stop()

	if baseRest := e.rest("a.go", 6); baseRest.text == "" {
		t.Fatalf("premise: expected baseline hover answer, got %v", baseRest)
	}
	base := rootEvals.Swap(0)

	const nBufs = 20
	for i := range nBufs {
		name := fmt.Sprintf("note%02d.md", i)
		if err := os.WriteFile(filepath.Join(r.root, name), []byte("# note\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		e.edit(name, fmt.Sprintf("# unsaved note %d\n", i))
	}

	rootEvals.Store(0)
	rest := e.rest("a.go", 6)
	stop()

	if rest.text == "" {
		t.Fatalf("premise: expected hover answer with only non-Go buffers unsaved, got %v", rest)
	}
	// A hoverRest checks dirty() 3 times (before slot, in slot, after HoverAt).
	// Reusing a Names table gives 0 extra root canonicalizations; even one per
	// dirty() call gives at most 3. Calling fileid.New(f.root) per buffer gives 3*N.
	if extra := rootEvals.Load() - base; extra > 3 {
		t.Fatalf("single rest with %d unsaved non-Go buffers ran %d extra evalSymlinks(root) calls (baseline=%d, total=%d; expected extra <= 3; fileid.New rebuilt per buffer per dirty() check)", nBufs, extra, base, rootEvals.Load())
	}
}
