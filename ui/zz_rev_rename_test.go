package ui

import (
	"testing"
)

// SMALL: When focus is in the Review pane (w.focusIs(kindReview)), pressing
// cmd-shift-F opens inputSearch with in.pane == paneLeft while w.kside and
// w.focusIs(kindReview) stay on the Review pane. Pressing F2 (CmdRename) while
// that box is open bypasses !w.focusIs(kindFile) in openRename via
// `(w.inp == nil || w.inp.pane != paneLeft)` and opens inputRename over the
// background file pane instead of refusing cleanly.
func TestZZRevRenameRefusesFromReviewPaneWithSearchOpen(t *testing.T) {
	w, _, s := newRenameWorkspace(t, map[string]string{"a.go": renameSampleA}, "a.go", nil)
	caretOn(t, w, s, "Foo() int")

	w.Run(s.h, CmdReviewPane)
	s.frame()
	if w.Focus() != "review" {
		t.Fatalf("expected focus on review, got %q", w.Focus())
	}

	w.Run(s.h, CmdSearch)
	s.frame()
	if w.inp == nil || w.inp.kind != inputSearch {
		t.Fatalf("expected inputSearch open, got %v", w.inp)
	}

	if w.Run(s.h, CmdRename) {
		t.Fatalf("CmdRename succeeded from Review pane while inputSearch was open (inp.kind=%v)", w.inp.kind)
	}
	if w.inp != nil && w.inp.kind == inputRename {
		t.Fatalf("inputRename opened while focus was on Review pane")
	}
}
