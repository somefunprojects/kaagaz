package lookup_test

import (
	"strings"
	"testing"

	. "github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/fakels"
)

// The feed (lookup/serve) now puts an unsaved buffer over workspace.MaxFile
// in Dirty at -1: no text of it was fed, gopls read b.go from disk. The
// gopls answer must not say gopls answered from b.go's unsaved text.
func TestZZLargeUnsavedNotClaimedFed(t *testing.T) {
	f := newFx(t, map[string]string{"b.go": "package m\n"})
	f.ls.Any = &fakels.Reply{Answer: Answer{Locs: []Loc{f.loc("a.go", 3, 6)}, Build: "darwin/arm64"}}
	res := f.lookup(Request{Kind: KindRefs, Pos: &Pos{Path: "a.go", Line: 3, Col: 6}, Dirty: map[string]int64{"b.go": -1}})
	for _, n := range res.Notes {
		if strings.Contains(n, "gopls answered from their unsaved text") {
			t.Fatalf("b.go was never fed (Dirty -1), yet the answer says %q", n)
		}
	}
}
