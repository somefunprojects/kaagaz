package ui

import (
	"slices"
	"testing"
)

// SMALL: codeView.wordsNow (ui/codeview.go:670-679) includes w.rv.moved and
// w.rv.err when w.rv.long is true, but omits w.rv.unchecked. When the long
// claim (More / b) is already expanded on screen in a non-empty review, a
// failed look never rebuilds the code view to show NotCheckedReload, and a
// subsequent clean look never rebuilds it to clear NotCheckedReload.
func TestZZRev1NotCheckedLongClaimUpdatesWhileMoreOpen(t *testing.T) {
	r := unaccOpen(t, map[string]string{})
	w := r.l.W

	// Expand More (b) while clean.
	w.rv.long = true
	w.refreshReview()
	r.s.settle()
	if slices.Contains(heads(w), r.notCheckedLine()) {
		t.Fatalf("premise: painted long claim already has not-checked line: %q", heads(w))
	}

	// A look fails while More stays open: the painted long claim must show NotCheckedReload.
	lookWith(t, failedLook)
	w.lookAtTree()
	r.s.settle()
	if !slices.Contains(heads(w), r.notCheckedLine()) {
		t.Fatalf("after failed look with More open: painted long claim missing %q (got %q)", r.notCheckedLine(), heads(w))
	}

	// A later clean look succeeds while More stays open: NotCheckedReload must clear.
	reviewMoved = cleanLook
	w.lookAtTree()
	r.s.settle()
	if slices.Contains(heads(w), r.notCheckedLine()) {
		t.Fatalf("after clean look with More open: painted long claim still has %q (got %q)", r.notCheckedLine(), heads(w))
	}
}
