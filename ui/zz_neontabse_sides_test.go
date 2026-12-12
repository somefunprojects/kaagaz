package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Independent review of job E (tabs-e, 9798c31a): failing tests only.

// BIG: asked from inside a results tab (right), an identical query's tab
// sitting behind the file being read on the left must move to join the
// results on the right, leaving the reading side untouched and esc working.
// Instead openResultsFrom skips carry when via != nil, so the tab stays on
// the left (covering a.go), sets its reader side to the left (its own side),
// and esc then does nothing.
func TestNeonTabsEFromResultsMovesExistingTabFromReaderSide(t *testing.T) {
	r := newDefRigOf(t, map[string]string{
		"a.go": defSrc + "func callOther() { Other() }\n",
		"b.go": "package a\n\nfunc Helper() {}\n",
		"c.go": "package b\n\nfunc Helper() {} // c\n",
		"e.go": "package a\n\nfunc Other() { Helper() }\n",
		"f.go": "package b\n\nfunc Other() {}\n",
	})
	r.size.X = 2000
	r.frame()
	w := r.w
	a := w.tabs["a.go"]
	r.key("cmd-\\") // second view of a.go on the right, with keys
	right := w.viewIn(a, paneRight)
	left := w.viewIn(a, paneLeft)
	if right == nil || left == nil || w.kside != paneRight {
		t.Fatalf("set up views: L %q R %q keys %d", sideTitles(w, paneLeft), sideTitles(w, paneRight), w.kside)
	}
	// 1. From right, look up Helper -> Helper tab opens on the left.
	r.lookUp(right.ed, "Helper")
	if v := w.sides[paneLeft].cur; v.kind != kindResults || v.res.title != "Helper" {
		t.Fatalf("first lookup: L %q R %q", sideTitles(w, paneLeft), sideTitles(w, paneRight))
	}
	// 2. Switch left back to a.go (Helper sits behind it on the left), and look up Other -> Other opens on the right.
	r.key("cmd-shift-[")
	if w.sides[paneLeft].cur != left || w.kside != paneLeft {
		t.Fatalf("left a.go: L %q keys %d", sideTitles(w, paneLeft), w.kside)
	}
	r.lookUp(left.ed, "Other")
	if v := w.sides[paneRight].cur; v.kind != kindResults || v.res.title != "Other" || w.kside != paneRight {
		t.Fatalf("second lookup: L %q R %q keys %d", sideTitles(w, paneLeft), sideTitles(w, paneRight), w.kside)
	}
	// 3. From inside Other's excerpt (e.go calls Helper), look up Helper.
	if err := w.MultibufferGoTo(r.h, "Helper()"); err != nil {
		t.Fatal(err)
	}
	r.frame()
	r.key("F12")
	r.waitAsked("Helper").answer <- defAt("b.go", "c.go")
	r.settle()
	if w.sides[paneLeft].cur != left {
		t.Fatalf("reading side covered: L %q (cur %v) R %q (cur %v) keys %d",
			sideTitles(w, paneLeft), w.sides[paneLeft].cur.kind,
			sideTitles(w, paneRight), w.sides[paneRight].cur.kind, w.kside)
	}
	if v := w.sides[paneRight].cur; v.kind != kindResults || v.res.title != "Helper" || w.kside != paneRight {
		t.Fatalf("Helper did not join Other on the right: L %q R %q keys %d", sideTitles(w, paneLeft), sideTitles(w, paneRight), w.kside)
	}
	r.key("esc")
	if w.kside != paneLeft || w.sides[paneLeft].cur != left {
		t.Fatalf("esc did not return to left reading side: keys %d L cur %v", w.kside, w.sides[paneLeft].cur.kind)
	}
}

// BIG: searching (cmd-shift-F) from the Review tab opens results in the other
// side (left), keeping Review on the right; Back (cmd-alt-left / CmdNavBack)
// must return to the Review. Instead openSearch attaches the search box to
// paneLeft (the file role), so here() records a.go on the left when results
// open, and Back covers the results with a.go instead of returning to Review.
func TestNeonTabsESearchFromReviewBackReturnsToReview(t *testing.T) {
	w, s, f := newSearch(t)
	s.size = port.Point{X: 2000, Y: 1000}
	s.frame()
	searchHits(w, s, f, "beta")
	s.key("cmd-alt-R")
	if w.kside != paneRight || w.Focus() != "review" {
		t.Fatalf("review setup: keys %d %q", w.kside, w.Focus())
	}
	s.searchFor("beta")
	if v := w.sides[paneLeft].cur; v.kind != kindResults || w.kside != paneLeft || w.sides[paneRight].cur.kind != kindReview {
		t.Fatalf("after search: L %q R %q keys %d", sideTitles(w, paneLeft), sideTitles(w, paneRight), w.kside)
	}
	if !w.Run(s.h, CmdNavBack) {
		t.Fatalf("back refused: %q", w.Message())
	}
	s.settle()
	if w.kside != paneRight || w.Focus() != "review" {
		t.Fatalf("back from search asked in Review went to keys %d %q (L cur %v), want review on right",
			w.kside, w.Focus(), w.sides[paneLeft].cur.kind)
	}
}

// SMALL: reopening a closed file tab (tab.reopen) while the keys are in
// results on the other side sets w.kside to the reopened file's side before
// showIn calls w.leave(), so Back goes to the file behind the reopened tab
// instead of back to the results.
func TestNeonTabsEReopenClosedTabFromResultsBackReturnsToResults(t *testing.T) {
	r := tabsERig(t, 2000)
	w := r.w
	if err := w.Open(r.h, "d.go", nil); err != nil {
		t.Fatal(err)
	}
	r.settle()
	r.key("cmd-W") // close d.go on the left; a.go shown
	r.settle()
	if w.cur.path != "a.go" || w.kside != paneLeft {
		t.Fatalf("after close: cur %q keys %d", w.cur.path, w.kside)
	}
	r.lookUp(w.cur.ed, "Helper")
	if v := w.sides[paneRight].cur; v.kind != kindResults || w.kside != paneRight {
		t.Fatalf("results: R %q keys %d", sideTitles(w, paneRight), w.kside)
	}
	if !w.Run(r.h, CmdTabReopen) {
		t.Fatalf("reopen failed: %q", w.Message())
	}
	r.settle()
	if w.cur.path != "d.go" || w.kside != paneLeft {
		t.Fatalf("reopened: cur %q keys %d", w.cur.path, w.kside)
	}
	if !w.Run(r.h, CmdNavBack) {
		t.Fatalf("back failed: %q", w.Message())
	}
	r.settle()
	if w.kside != paneRight || w.Focus() != "results" || !strings.Contains(sideTitles(w, paneRight), "Helper") {
		t.Fatalf("back after reopen from results went to keys %d %q (%q), want Helper results on right",
			w.kside, w.Focus(), w.cur.path)
	}
}
