package ui

import (
	"testing"
)

// Reviewer (rev-tabs-c, of 598ec0dc): a path crumb's dropdown (the file
// header's, of the file shown) does not stay open over the Keys tab: the
// header no longer shows that path (it says "Keys"), so the list hangs
// under a crumb that is not there. show() closes it for any other file
// shown; the Keys tab coming to the front does not.
func TestZZRevTabsCDropdownClosesForTheKeysTab(t *testing.T) {
	w, s, _ := newSearch(t)
	s.frame()
	if len(w.lay.fileHead.Crumbs) == 0 {
		t.Fatal("no crumb to press")
	}
	s.pressPiece(w.lay.fileHead.Crumbs[0].Piece)
	s.frame()
	if !w.dropdown.open() {
		t.Fatal("the crumb's dropdown did not open")
	}
	s.key("cmd-shift-/")
	s.frame()
	if w.keysShown(paneLeft) == nil {
		t.Fatal("no Keys tab")
	}
	if w.dropdown.open() {
		t.Errorf("a.go's crumb dropdown stays open over the Keys tab (header %q)", keysTitle)
	}
}
