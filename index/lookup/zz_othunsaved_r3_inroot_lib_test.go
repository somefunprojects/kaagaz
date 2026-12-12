package lookup_test

import (
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/index/internal/fixture"
	. "github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/fakels"
)

// Review round 3 (other-unsaved), part: stale mark.
//
// A toolchain kept inside the worktree and gitignored (".toolchains/go",
// the GOROOT gopls reports) is a plain file of the worktree to an editor:
// editor A may open .toolchains/go/src/fmt/print.go and leave it unsaved,
// and A's feed hands it to the front (GoRelevant, routed to the shared
// folder), so gopls holds A's text of it. The front then lists it in
// Answer.Others for editor B's question. finish checks Others only on the
// worktree path (snap.Files has it); this file is not in the snapshot
// (gitignored), so it takes the env.external branch first and the hit,
// counted in A's unsaved text, comes back unmarked: Fed 0, not Stale. The
// ui lands an External hit from disk, at a line counted in other text.
// Not an admitted case: the hit is IN the file whose gopls text is A's.
func TestZZOthUnsavedR3InRootLibraryOthersUnmarked(t *testing.T) {
	f := newFx(t, nil)
	fixture.Write(t, f.root, map[string]string{
		".gitignore":                      ".toolchains/\n",
		".toolchains/go/src/fmt/print.go": "package fmt\n\nfunc Println() {}\n",
	})
	gr := filepath.Join(f.root, ".toolchains/go")
	target := filepath.Join(gr, "src/fmt/print.go")
	f.ls.Any = &fakels.Reply{Answer: Answer{
		Locs:      []Loc{{Path: target, Line: 3, Col: 6}},
		GoRoot:    gr,
		GoVersion: "go1.99.0",
		Others:    []string{target}, // A's unsaved text of print.go is what gopls read
	}}
	res := f.lookup(Request{Kind: KindDef, Pos: &Pos{Path: "a.go", Line: 3, Col: 6}})
	if len(res.Hits) != 1 {
		t.Fatalf("hits %+v (notes %q), want the one library hit", res.Hits, res.Notes)
	}
	h := res.Hits[0]
	if h.Fed != FedMoved || !h.Stale {
		t.Fatalf("hit %s:%d counted in another editor's unsaved text of an in-root library file came back unmarked (Fed=%d Stale=%v External=%v); want Fed=%d (FedMoved), Stale",
			h.Path, h.Line, h.Fed, h.Stale, h.External, FedMoved)
	}
}
