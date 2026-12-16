package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

func findDismissBannerID(t *testing.T, w *Workspace) view.ItemID {
	t.Helper()
	snap := w.ReviewComposite()
	for i := 0; i < snap.Len(); i++ {
		it := snap.Item(i)
		if it.Head != nil {
			for _, c := range it.Head.Cells {
				if c.Action == reviewcomp.ActDismiss {
					return it.ID
				}
			}
		}
	}
	t.Fatal("premise: no ActDismiss banner painted")
	return 0
}

// TestZZRevTruthDismissDuringNewReloadBuildDropsNewDoc checks that clicking OK
// (ActDismiss) on a painted banner while a newer reload is being built in
// slices never drops the newer document.
//
// ActDismiss calls Source.Dismiss (which begins a build of s.cur.Doc, the old
// painted doc1) without updating cv.doc (which points to doc2, the newer reload).
// When Dismiss's build of doc1 commits, stepCode calls refreshCode -> beginCode,
// which sees cv.doc == w.rv.shown (doc2 == doc2) and returns false, leaving
// the painted composite stuck on doc1 forever while w.rv.shown is doc2.
func TestZZRevTruthDismissDuringNewReloadBuildDropsNewDoc(t *testing.T) {
	l, s := hstRig(t)
	w := l.W
	ppoSettle(t, w, s)

	// Open gen/g.go and make an unsaved edit so PatchReload naturally refuses
	// ("unsaved edits show items of a hidden section") and Reload 2 builds whole.
	if err := w.Open(s.h, "gen/g.go", nil); err != nil {
		t.Fatal(err)
	}
	s.until("gen/g.go open", func() bool { return w.tabs["gen/g.go"] != nil })
	tb := w.tabs["gen/g.go"]
	bs := tb.doc.Buf.Snapshot()
	at := strings.Index(bs.Text().String(), "return 2")
	cs, err := change.New(bs.Text().Len(), change.Replace{Start: at, End: at + len("return 2"), Text: "return 9"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tb.doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: bs.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	ppoSettle(t, w, s)

	// Reload 1: change a/a.go on disk so doc1 gets the "changed" banner (ActDismiss).
	was1 := w.rv.shown
	newA1 := "package a\n\nfunc a0() int {\n\treturn 99\n}\n"
	fcWrite(t, w.cfg.Root, "a/a.go", newA1)
	w.reviewDirty.Store(true)
	s.until("reload 1 with banner", func() bool {
		if tb := w.tabs["a/a.go"]; tb != nil {
			tb.doc.CheckDisk()
			if tb.doc.Buf.Snapshot().Text().String() != newA1 {
				return false
			}
		}
		return !w.Busy() && !w.rv.loading && !w.rv.again && !w.rv.againNext &&
			!w.rv.looking && !w.rv.lookAgain && !w.reviewDirty.Load() &&
			!w.codeBuilding() && w.rv.shown != nil && w.rv.shown != was1 &&
			w.ReviewComposite().Doc == w.rv.shown
	})
	for range 3 {
		s.frame()
	}
	bannerID := findDismissBannerID(t, w)
	doc1 := w.rv.shown

	// Slow builds so Reload 2 builds in slices (cur.Doc stays doc1 while cv.doc becomes doc2).
	ppoSlow(t)

	// Reload 2: add a new file c/c.go on disk (not in w.tabs, so no follow-up tab merge)
	// so doc2 lands and starts a sliced build of doc2 while doc1's banner is still painted.
	fcWrite(t, w.cfg.Root, "c/c.go", "package c\n\nfunc c0() int {\n\treturn 123\n}\n")
	w.reviewDirty.Store(true)
	s.until("reload 2 building doc2 while cur.Doc is doc1", func() bool {
		return w.rv.shown != doc1 && w.codeBuilding() && w.rv.code.doc == w.rv.shown &&
			w.ReviewComposite().Doc == doc1 && !w.rv.loading && !w.rv.again && !w.rv.againNext
	})
	doc2 := w.rv.shown

	// Click OK (ActDismiss) on doc1's painted banner while doc2 is building.
	w.codeAction(s.h, bannerID, reviewcomp.ActDismiss)

	// Let everything settle.
	s.until("settled after dismiss", func() bool {
		return !w.Busy() && !w.rv.loading && !w.codeBuilding() && !w.rv.again && !w.rv.againNext && !w.reviewDirty.Load()
	})
	for range 3 {
		s.frame()
	}

	if w.ReviewComposite().Doc != w.rv.shown || w.rv.shown != doc2 {
		t.Fatalf("after ActDismiss during reload 2's build: composite.Doc=%p (is doc1=%v, is doc2=%v), rv.shown=%p (is doc2=%v); shape contains c/c.go=%v",
			w.ReviewComposite().Doc, w.ReviewComposite().Doc == doc1, w.ReviewComposite().Doc == doc2,
			w.rv.shown, w.rv.shown == doc2, strings.Contains(ppoShape(w.ReviewComposite()), "c/c.go"))
	}
}
