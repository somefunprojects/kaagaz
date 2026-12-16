package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

// The document painted after OK (L2) attacked for a false tick where
// TestZZXfamr9DismissBannerDuringSlicedBuild… no longer reaches it once
// the newer doc settles (t3/dismiss-keeps-newer-doc, round 1 SMALL 1):
// m00.go folded, an unsaved edit appended outside its hunk, then unfolded
// during a sliced build; a tick of L2's m00.go must never be given.

// dnL2Rig is xfamr9's setup up to doc2 (L2) painted with its "changed"
// banner, m00.go folded with an unsaved edit outside its hunk. It returns
// doc2 and the banner's id.
func dnL2Rig(t *testing.T) (*Workspace, *surface, string, *reviewdoc.Doc, view.ItemID) {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	filler := xfamr7Filler()
	files := map[string]string{
		"open.txt": "open\n",
		"m00.go":   "package p\n\nfunc M00() int { return 1 }\n" + filler,
	}
	for i := 1; i <= 8; i++ {
		files[fmt.Sprintf("m%02d.go", i)] = fmt.Sprintf("package p\n\nfunc M%02d() int { return 1 }\n", i)
	}
	if _, err := NewScratchWorkspace(root, files); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "m00.go"), []byte("package p\n\nfunc M00() int { return 2 }\n"+filler), 0o644); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 8; i++ {
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("m%02d.go", i)), fmt.Appendf(nil, "package p\n\nfunc M%02d() int { return 2 }\n", i), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	l, err := OpenLoop(LoopOptions{Root: root, Base: "HEAD", StateDir: filepath.Join(dir, "state"), Open: "open.txt",
		Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	w := l.W
	s := newSurface(t, w)
	s.size = port.Point{X: 1100, Y: 500}
	s.settle()
	s.until("doc1 loaded", func() bool {
		return w.CodeView() && !w.Busy() && !w.codeBuilding() && w.rv.shown != nil && len(w.ReviewItems()) >= 9
	})
	if err := w.Open(s.h, filepath.Join(w.cfg.Root, "m00.go"), nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	doc1 := w.rv.shown
	m01 := "package p\n\nfunc M01() int { return 3 }\n"
	if err := os.WriteFile(filepath.Join(root, "m01.go"), []byte(m01), 0o644); err != nil {
		t.Fatal(err)
	}
	w.Run(s.h, CmdReviewReload)
	s.until("doc2 loaded", func() bool {
		return dnCaughtUp(w, "m01.go", m01) && w.rv.shown != nil && w.rv.shown.Ledger != doc1.Ledger && !w.Busy() &&
			!w.rv.loading && !w.rv.again && !w.rv.againNext && !w.rv.looking && !w.rv.lookAgain && !w.reviewDirty.Load() &&
			!w.codeBuilding() && w.ReviewComposite().Doc == w.rv.shown
	})
	s.frame()
	ffFold(t, w, s, "m00.go", true)
	xfamr7AppendUnsaved(t, w, "m00.go", "\nfunc AddedUnsaved() int { return 77 }\n")
	s.frame()
	return w, s, root, w.rv.shown, findDismissBannerID(t, w)
}

// dnCaughtUp catches name's tab up with its disk now, as its poll would
// (filestore.Local, every 250 ms): the review's read of a file opens it in
// w.tabs, and a merge landing later asks a reload (reviewDirty) that moves
// the document shown under the test. It reports whether the tab, if there
// is one, holds text.
func dnCaughtUp(w *Workspace, name, text string) bool {
	tb := w.tabs[name]
	if tb == nil {
		return true
	}
	tb.doc.CheckDisk()
	return tb.doc.Buf.Snapshot().Text().String() == text
}

// dnL2NoTick presses the mark on L2's m00.go and fails if it is ticked.
func dnL2NoTick(t *testing.T, w *Workspace, s *surface, doc2 *reviewdoc.Doc, when string) {
	t.Helper()
	it2 := xfamr7ItemOf(t, doc2, "m00.go")
	w.markItem(it2)
	s.frame()
	if ticked(w, it2.Content) {
		t.Fatalf("FALSE TICK %s: m00.go of L2 ticked over unsaved edits (painted L2=%v, building %v, openedIn(L2)=%v, msg=%q)",
			when, w.ReviewComposite().Doc == doc2, w.codeBuilding(), w.rv.code.openedIn("m00.go", doc2.Ledger), w.Message())
	}
}

// (a) OK with no newer reload, during a sliced build of the same document
// (the long claim toggled): m00.go unfolded during that build, then OK;
// L2's m00.go is ticked during Dismiss's build and once it settles.
func TestDismissNewerL2OKDuringClaimBuildNoFalseTick(t *testing.T) {
	w, s, _, doc2, id := dnL2Rig(t)
	old := codeStep
	codeStep = 1
	defer func() { codeStep = old }()
	w.codeAction(s.h, 0, reviewcomp.ActClaim)
	if !w.codeBuilding() || w.ReviewComposite().Doc != doc2 || w.rv.shown != doc2 {
		t.Fatalf("premise: no sliced claim build of doc2 (building %v)", w.codeBuilding())
	}
	w.openFileOf(xfamr7ItemOf(t, doc2, "m00.go").Content)
	if w.fileFoldedNow("m00.go") {
		t.Fatal("premise: m00.go still folded after unfold")
	}
	w.codeAction(s.h, id, reviewcomp.ActDismiss)
	if !w.codeBuilding() || w.ReviewComposite().Doc != doc2 || w.rv.code.doc != doc2 {
		t.Fatalf("premise: OK began no sliced build of L2 (building %v)", w.codeBuilding())
	}
	dnL2NoTick(t, w, s, doc2, "during Dismiss's build of L2")
	codeStep = old
	s.until("L2 settled", func() bool { return !w.codeBuilding() && w.ReviewComposite().Doc == doc2 })
	s.frame()
	if _, folded := w.ReviewComposite().FoldedHead(xfamr7ItemOf(t, doc2, "m00.go").Content); folded {
		t.Fatal("premise: m00.go folded in the settled L2")
	}
	dnL2NoTick(t, w, s, doc2, "on L2 settled after OK")
}

// (b) The frames while doc3 builds in slices after Dismiss finished L2:
// L2 painted (m00.go unfolded during doc3's first build), its m00.go
// pressed in each of them.
func TestDismissNewerL2WhileNewerBuildsNoFalseTick(t *testing.T) {
	w, s, root, doc2, id := dnL2Rig(t)
	old := codeStep
	codeStep = 1
	defer func() { codeStep = old }()
	// a file no tab holds (as dnRig's c/c.go): no poll of a tab the
	// review's read opened merges it later and asks one more reload
	if err := os.WriteFile(filepath.Join(root, "m09.go"), []byte("package p\n\nfunc M09() int { return 9 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	w.Run(s.h, CmdReviewReload)
	s.until("doc3 building in slices over L2", func() bool {
		return w.rv.shown != nil && w.rv.shown.Ledger != doc2.Ledger && w.codeBuilding() && w.ReviewComposite().Doc == doc2
	})
	doc3 := w.rv.shown
	w.openFileOf(xfamr7ItemOf(t, doc3, "m00.go").Content)
	if w.fileFoldedNow("m00.go") {
		t.Fatal("premise: m00.go still folded after unfold")
	}
	w.codeAction(s.h, id, reviewcomp.ActDismiss)
	pressed := 0
	for range 2000 {
		if w.ReviewComposite().Doc != doc2 {
			break
		}
		if w.rv.code.doc == w.rv.shown && w.rv.shown != doc2 { // Dismiss's build of L2 ended; the newer one's under way
			if _, folded := w.ReviewComposite().FoldedHead(xfamr7ItemOf(t, doc2, "m00.go").Content); !folded {
				dnL2NoTick(t, w, s, doc2, "while doc3 builds after Dismiss")
				pressed++
				continue
			}
		}
		s.frame()
	}
	if pressed == 0 {
		t.Fatal("premise: no frame painted an unfolded L2 while doc3 built after Dismiss")
	}
	codeStep = old
	s.until("the newer doc settled", func() bool {
		return !w.codeBuilding() && w.ReviewComposite().Doc == w.rv.shown && w.rv.shown.Ledger != doc2.Ledger
	})
}
