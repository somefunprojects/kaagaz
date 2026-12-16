package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

// OK on a review notice while a newer reload's build is under way
// (t3/dismiss-keeps-newer-doc): Source.Dismiss drops that build and builds
// the painted document again; its end builds the newer one. The cases
// around it: a second OK, a tick, a hide during Dismiss's build, and Done
// with the head once it settles.

// dnRig reaches the state: doc1 painted with its "changed" banner, doc2
// (a newer reload, a file added) being built in slices. It returns the
// banner's id, doc1 and doc2.
func dnRig(t *testing.T) (*Workspace, *surface, view.ItemID, *reviewdoc.Doc, *reviewdoc.Doc) {
	t.Helper()
	l, s := hstRig(t)
	w := l.W
	ppoSettle(t, w, s)
	// an unsaved edit of a hidden section's file: the reload is built whole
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

	was := w.rv.shown
	newA := "package a\n\nfunc a0() int {\n\treturn 99\n}\n"
	fcWrite(t, w.cfg.Root, "a/a.go", newA)
	w.reviewDirty.Store(true)
	s.until("reload 1 with banner", func() bool {
		if tb := w.tabs["a/a.go"]; tb != nil {
			tb.doc.CheckDisk()
			if tb.doc.Buf.Snapshot().Text().String() != newA {
				return false
			}
		}
		return !w.Busy() && !w.rv.loading && !w.rv.again && !w.rv.againNext &&
			!w.rv.looking && !w.rv.lookAgain && !w.reviewDirty.Load() &&
			!w.codeBuilding() && w.rv.shown != nil && w.rv.shown != was &&
			w.ReviewComposite().Doc == w.rv.shown
	})
	for range 3 {
		s.frame()
	}
	id := findDismissBannerID(t, w)
	doc1 := w.rv.shown

	ppoSlow(t)
	fcWrite(t, w.cfg.Root, "c/c.go", "package c\n\nfunc c0() int {\n\treturn 123\n}\n")
	w.reviewDirty.Store(true)
	s.until("reload 2 building doc2 while doc1 is painted", func() bool {
		return w.rv.shown != doc1 && w.codeBuilding() && w.rv.code.doc == w.rv.shown &&
			w.ReviewComposite().Doc == doc1 && !w.rv.loading && !w.rv.again && !w.rv.againNext
	})
	return w, s, id, doc1, w.rv.shown
}

// dnOK presses OK on the banner and checks the build begun is of the
// painted document, named as such.
func dnOK(t *testing.T, w *Workspace, s *surface, id view.ItemID, doc1 *reviewdoc.Doc) {
	t.Helper()
	w.codeAction(s.h, id, reviewcomp.ActDismiss)
	if w.codeBuilding() && w.ReviewComposite().Doc == doc1 && w.rv.code.doc != doc1 {
		t.Fatalf("after OK: Dismiss builds doc1 but the code view names another document")
	}
}

// dnSettled settles (ppoSettle: the composite and cv.doc are the shown
// document) and checks that document is doc2's line: the added file is in
// the composite, and it equals a whole build of it.
func dnSettled(t *testing.T, w *Workspace, s *surface, doc1 *reviewdoc.Doc) {
	t.Helper()
	ppoSettle(t, w, s)
	if w.ReviewComposite().Doc == doc1 || w.rv.shown == doc1 {
		t.Fatal("settled on doc1: the newer reload was dropped")
	}
	if !strings.Contains(ppoShape(w.ReviewComposite()), "c/c.go") {
		t.Errorf("settled composite has no c/c.go (the newer reload's file):\n%s", ppoShape(w.ReviewComposite()))
	}
	ppoSettledIsWhole(t, w, s)
}

// Two presses of OK during the newer build: the second is refused (the
// banner is no longer what the screen shows) or rebuilds doc1 again;
// either way doc2 is what settles.
func TestDismissNewerTwice(t *testing.T) {
	w, s, id, doc1, _ := dnRig(t)
	dnOK(t, w, s, id, doc1)
	s.frame()
	dnOK(t, w, s, id, doc1)
	dnSettled(t, w, s, doc1)
}

// A tick during Dismiss's build: the item ticked shows ticked once doc2
// settles.
func TestDismissNewerTickDuringBuild(t *testing.T) {
	w, s, id, doc1, _ := dnRig(t)
	dnOK(t, w, s, id, doc1)
	if !w.codeBuilding() {
		t.Fatal("premise: Dismiss's build finished in one slice")
	}
	its := hstItems(w, "c/c.go")
	if len(its) == 0 {
		t.Fatal("premise: no c/c.go item in the shown document")
	}
	ppoSessMark(t, w, its[0], true)
	dnSettled(t, w, s, doc1)
	if it, ok := w.rv.shown.Item(its[0].Content); !ok || it.State != reviewdoc.Reviewed {
		t.Error("the tick made during Dismiss's build is gone once settled")
	}
}

// A hide (here a show: the rig starts with Generated hidden) during
// Dismiss's build: doc2 settles with Generated shown.
func TestDismissNewerHideDuringBuild(t *testing.T) {
	w, s, id, doc1, _ := dnRig(t)
	dnOK(t, w, s, id, doc1)
	w.hideSection(reviewdoc.SectionGenerated, false)
	dnSettled(t, w, s, doc1)
	if w.rv.code.hide != w.rv.hide || w.rv.hide.Has(reviewdoc.SectionGenerated) {
		t.Errorf("settled with hide %v, built with %v: want Generated shown", w.rv.hide, w.rv.code.hide)
	}
	if !strings.Contains(ppoShape(w.ReviewComposite()), "gen/h.go") {
		t.Error("Generated shown, no gen/h.go in the settled composite")
	}
}

// Done and the head once it settles: every item ticked during Dismiss's
// build; the head and the review text agree, and say what a whole build
// of the same document says.
func TestDismissNewerDoneAndHead(t *testing.T) {
	w, s, id, doc1, _ := dnRig(t)
	dnOK(t, w, s, id, doc1)
	var c tickCount
	if err := w.tickSome(w.rv.shown.Items, true, &c); err != nil {
		t.Fatal(err)
	}
	dnSettled(t, w, s, doc1)
	done, lapsed := dwSays(t, w, "settled after OK")
	p := w.progressNow()
	w.rv.code.doc = nil
	w.refreshCode()
	ppoSettle(t, w, s)
	done2, lapsed2 := dwSays(t, w, "a whole build of it")
	if p2 := w.progressNow(); done != done2 || lapsed != lapsed2 || p != p2 {
		t.Errorf("head after OK during a newer build %+v (Done %v), after a whole build %+v (Done %v)", p, done, p2, done2)
	}
	if p.Reviewed == 0 {
		t.Errorf("premise: nothing reviewed after ticking every item (%+v)", p)
	}
}
