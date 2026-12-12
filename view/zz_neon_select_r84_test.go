package view

import (
	"testing"
)

// Review (keys-select, R84): select.allOccurrences on a wide unseen jump
// selection calls setSelFirst, which unconditionally clears hostSel. Even
// when there is no other occurrence (the selection does not change at all),
// SeenAsIs now reports true and cmd-K quotes hundreds of unseen columns.
func TestNeonSelectAllOccurrencesClearsHostSelOnUnseenJump(t *testing.T) {
	text, at := tfLong("beta")
	x := newHarness(t, text)
	e := x.ed
	x.frame()
	w := 3 * viewCols(e)
	e.Jump(x.host, at, at+w)
	x.frame()
	if e.SeenAsIs(at, at+w, true) {
		t.Fatal("setup: wide jump already counts as seen")
	}
	x.do("select.allOccurrences")
	x.frame()
	a, b := e.Selection()
	from, to := min(a, b), max(a, b)
	if from != at || to != at+w {
		t.Fatalf("selection changed to %d..%d, want %d..%d", from, to, at, at+w)
	}
	if e.SeenAsIs(from, to, true) {
		t.Errorf("after select.allOccurrences on an unseen wide jump, SeenAsIs=true (hostSel=%v): cmd-K would quote unseen columns", e.HostSel())
	}
}

// Review (keys-select, R84): expand then shrink on a wide unseen jump
// selection restores the exact jump selection via setSelFirst, which clears
// hostSel. SeenAsIs now reports true on the unseen jump range.
func TestNeonExpandShrinkClearsHostSelOnUnseenJump(t *testing.T) {
	text, at := tfLong("beta")
	x := newHarness(t, text)
	e := x.ed
	x.frame()
	w := 3 * viewCols(e)
	e.Jump(x.host, at, at+w)
	x.frame()
	if e.SeenAsIs(at, at+w, true) {
		t.Fatal("setup: wide jump already counts as seen")
	}
	if x.doArgs("select.expand", Args{}) != Done {
		t.Fatal("setup: expand failed")
	}
	if x.doArgs("select.shrink", Args{}) != Done {
		t.Fatal("setup: shrink failed")
	}
	x.frame()
	a, b := e.Selection()
	from, to := min(a, b), max(a, b)
	if from != at || to != at+w {
		t.Fatalf("shrink restored %d..%d, want %d..%d", from, to, at, at+w)
	}
	if e.SeenAsIs(from, to, true) {
		t.Errorf("after expand+shrink on an unseen wide jump, SeenAsIs=true (hostSel=%v): cmd-K would quote unseen columns", e.HostSel())
	}
}
