package ui

// Fresh review of R103 Stage 0 part 3 (7d29c99e), promise 4: a patch and
// a slow full build never mix; no frame paints an older state of a file
// after a newer one was painted. A full build is under way (a theme); the
// person marks B, patched on the composite shown (the ✓ painted); an
// agent's edit then lands whose patch is refused (a file moves past
// MaxFiles: an accepted fallback to a full build). The build under way
// ends with its own document, older than the mark; the newest cannot be
// patched onto it, so a full build of the newest begins. Every frame from
// the mark on must paint B marked.

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

func TestZZRevInplaceRefusedReloadAfterBuildNeverUnmarks(t *testing.T) {
	g, sc := inplaceRig(t, 150)
	defer func(n int) { codeStep = n }(codeStep)
	codeStep = 64 * 40
	k := 3
	if err := g.w.CodeReveal(k); err != nil {
		t.Fatal(err)
	}
	g.rest()
	hd := g.w.codeHeads()[k-1]
	itB := g.w.ReviewComposite().ItemOf(hd)
	// the file the agent grows: past the cap, so the reload moves which
	// files are live (zz_rev_inplace_cap_test.go: refused, built whole)
	itA := g.w.ReviewComposite().ItemOf(g.w.codeHeads()[79])
	cv := &g.w.rv.code
	// the agent writes A; the load starts (off the UI thread)
	rel := itA.NewPath
	text := gfile(filepath.Dir(rel), rel, 2, 8, 0) + gfunc("F00002", 9, 1, rel)
	if err := os.WriteFile(filepath.Join(sc.root, rel), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	g.w.reviewDirty.Store(true)
	g.frame()
	cv.words = "" // a theme: the same document built again in slices
	g.w.refreshCode()
	g.frame()
	if !g.w.codeBuilding() {
		t.Fatal("premise: a build under way")
	}
	g.w.codeAction(g.h, hd, reviewcomp.ActMark)
	if cur, _ := g.w.rv.shown.Item(itB.Content); !(cur.State == reviewdoc.Reviewed) {
		t.Fatalf("premise: the mark during the build acted: %q", g.w.Message())
	}
	g.awaitLoad() // the reload is ready: the next frame takes it in, the build still under way
	l := g.w.ReviewList()
	paintedMarked := func() (bool, bool) {
		p, _ := l.Painted().(*reviewcomp.Snapshot)
		h2, ok := p.Head(itB.Content)
		if !ok {
			return false, false
		}
		i, _ := p.Index(h2)
		for _, c := range p.Item(i).Head.Cells {
			if c.Role == view.CellMark {
				return c.Mark != view.MarkOpen, true
			}
		}
		return false, false
	}
	shown := g.w.rv.shown
	loaded, builds := false, 0
	wasBuilding, first := true, 0
	for f := 1; f < 3000; f++ {
		g.frame()
		if g.w.rv.shown != shown {
			loaded = true // the agent's edit taken in
		}
		b := g.w.codeBuilding()
		if b && !wasBuilding {
			builds++
		}
		wasBuilding = b
		m, ok := paintedMarked()
		if ok && m && first == 0 {
			first = f
		}
		if ok && !m {
			if first == 0 {
				t.Fatalf("frame %d: the mark was never painted (R103 promise 1)", f)
			}
			t.Fatalf("frame %d after the mark (painted marked from frame %d; building %v, reload taken in %v, refusal %q): B painted unmarked again", f, first, b, loaded, cv.src.Refusal())
		}
		if loaded && !b && !g.w.Busy() {
			t.Logf("settled after %d frames, %d builds begun after the first", f, builds)
			break
		}
		time.Sleep(time.Millisecond)
	}
	if !loaded {
		t.Fatal("premise: the agent's edit was loaded")
	}
}
