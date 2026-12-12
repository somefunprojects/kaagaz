package view

import "testing"

// BIG: with Wrap=false, addCursorVert computes Line+dir instead of shownStep,
// placing a new cursor directly on a hidden line inside a fold.
func TestZZCF_AddCursorVertUnwrappedSkipsFold(t *testing.T) {
	x := newSticky(t, stickySrc())
	x.ed.Wrap = false
	x.ed.FoldAll()
	x.frame()

	x.goTo(x.ed.text.LineStart(lnF))
	x.frame()
	x.do("select.addCursorBelow")
	for _, r := range x.ed.Selections().Ranges() {
		if l := x.ed.pt(r.Head).Line; x.ed.hiddenTo(l) >= 0 {
			t.Errorf("select.addCursorBelow (Wrap=false) put cursor on hidden line %d", l)
		}
	}
	x.frame()
	if x.ed.Folded(lnF) == 0 {
		t.Errorf("select.addCursorBelow on folded head opened F")
	}

	x.ed.FoldAll()
	x.goTo(x.ed.text.LineStart(endF + 1))
	x.frame()
	x.do("select.addCursorAbove")
	for _, r := range x.ed.Selections().Ranges() {
		if l := x.ed.pt(r.Head).Line; x.ed.hiddenTo(l) >= 0 {
			t.Errorf("select.addCursorAbove (Wrap=false) put cursor on hidden line %d", l)
		}
	}
	x.frame()
	if x.ed.Folded(lnF) == 0 {
		t.Errorf("select.addCursorAbove below fold opened F")
	}
}
