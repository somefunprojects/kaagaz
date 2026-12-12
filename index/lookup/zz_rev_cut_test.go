package lookup_test

import (
	"strings"
	"testing"

	. "github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/fakels"
)

// rev-cut (latent until the buffer feed lands): b.go has unsaved text that
// adds a use of ItemID. Nothing proves gopls saw that text (cut 8 deleted
// the overlay version stamps and overlayDiff, which said "your buffers
// changed since gopls answered"). gopls answers from its copy: no hit in
// b.go. Only hits *in* dirty paths are flagged, so a reference missing
// from the unsaved text is dropped in silence: not Stale, not Partial, no
// note. The index layer says "N unsaved files not searched"; the gopls
// layer says nothing. The same silence follows a lingering overlay: the
// front has no Close, so after a save an overlay outlives its dirtiness and
// later disk edits never reach gopls, with Dirty empty.
func TestZZRevCutDirtyFileWithoutHitsSilent(t *testing.T) {
	f := newFx(t, map[string]string{"b.go": "package m\n"})
	f.ls.Any = &fakels.Reply{Answer: Answer{Locs: []Loc{f.loc("a.go", 3, 6)}, Build: "darwin/arm64"}}
	res := f.lookup(Request{Kind: KindRefs, Pos: &Pos{Path: "a.go", Line: 3, Col: 6}, Dirty: map[string]int64{"b.go": 2}})
	if !res.Stale && !res.Partial && !strings.Contains(strings.Join(res.Notes, "\n"), "unsaved") {
		t.Fatalf("b.go is dirty and gopls returned no hit there: the answer says nothing (notes %q)", res.Notes)
	}
}

// SMALL (noise, not a lie): with a root go.work that uses every module,
// every refs answer is Partial and counts every module file as not
// covered, so Partial stops meaning anything. Here go.work uses ".", the
// only module, and nothing is skipped by rule.
func TestZZRevCutGoWorkUsingRootIsNotPartial(t *testing.T) {
	f := newFx(t, map[string]string{"go.work": "go 1.26\n\nuse .\n"})
	f.ls.Any = &fakels.Reply{Answer: Answer{Locs: []Loc{f.loc("a.go", 3, 6)}, Build: "darwin/arm64"}}
	res := f.lookup(Request{Kind: KindRefs, Pos: &Pos{Path: "a.go", Line: 3, Col: 6}})
	if res.Partial || res.NotCovered != 0 {
		t.Fatalf("go.work uses the only module, yet Partial=%v NotCovered=%d notes %q", res.Partial, res.NotCovered, res.Notes)
	}
}
