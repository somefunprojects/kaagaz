package ui

import (
	"testing"
)

// Clicking a file tab on the other side must record the side and caret the
// person left from, not the destination tab on the target side.
func TestZZNeonNavSwitchToOtherSideRecordsOrigin(t *testing.T) {
	w, _, s := newNav(t)
	s.open("b.go")
	w.moveTab(s.h, paneRight)
	s.settle()
	// Focus a.go on paneLeft and jump to line 50.
	w.focusSide(s.h, paneLeft)
	s.navGoto(50)
	if navAt(w) != "a.go:50 file" || w.kside != paneLeft {
		t.Fatalf("premise: %s side=%v", navAt(w), w.kside)
	}
	// Switch to b.go on paneRight (the same path a tab click takes).
	vb := w.viewIn(w.tabs["b.go"], paneRight)
	if vb == nil || !w.switchTo(s.h, paneRight, vb) {
		t.Fatal("premise: could not switch to b.go on paneRight")
	}
	s.settle()
	if navAt(w) != "b.go:1 file" || w.kside != paneRight {
		t.Fatalf("after switchTo: %s side=%v", navAt(w), w.kside)
	}
	// Back must return to a.go:50 on paneLeft.
	w.Run(s.h, CmdNavBack)
	s.settle()
	if got := navAt(w); got != "a.go:50 file" || w.kside != paneLeft {
		t.Fatalf("back after switching to other side: at %s side=%v, want a.go:50 file side=%v (msg=%q)", got, w.kside, paneLeft, w.Message())
	}
}

// Reopening a closed file tab whose side still exists and currently shows a
// list (results or review) must reopen the tab on that side and focus it.
func TestZZNeonNavReopenOnRightSideShowingList(t *testing.T) {
	w, _, s := newNav(t)
	if err := w.OpenMultibuffer(s.h, []string{"c.go:10-20"}); err != nil {
		t.Fatal(err)
	}
	s.settle()
	s.open("b.go")
	w.moveTab(s.h, paneRight)
	s.navGoto(30)
	s.settle()
	if w.whereIs(w.viewIn(w.tabs["b.go"], paneRight)) != paneRight {
		t.Fatal("premise: b.go not on paneRight")
	}
	if err := w.CloseFile(s.h, "b.go"); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if !w.twoSides() || w.sides[paneRight].cur.kind != kindResults {
		t.Fatalf("premise: twoSides=%v rightCur=%v", w.twoSides(), w.sides[paneRight].cur)
	}
	w.Run(s.h, CmdTabReopen)
	s.settle()
	bt := w.tabs["b.go"]
	if bt == nil {
		t.Fatalf("reopen did not open b.go (msg=%q)", w.Message())
	}
	if side := w.whereIs(w.fileTab(bt)); side != paneRight {
		t.Fatalf("reopened b.go on side %v, want %v (focus=%s)", side, paneRight, w.Focus())
	}
	if got := navAt(w); got != "b.go:30 file" {
		t.Fatalf("reopened at %s, want b.go:30 file", got)
	}
}
