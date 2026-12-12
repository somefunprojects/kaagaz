package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/wire"
)

// TestZZRevRoles5bComposerBackSideNavAfterListCloses checks that nav history
// (here() in nav.go) does not record an unrelated file on backSide when the
// list tab the comment box came from closes while the box stays open on its
// file tab (e.g. host CloseMultibuffer followed by host Open, then nav back).
func TestZZRevRoles5bComposerBackSideNavAfterListCloses(t *testing.T) {
	w, s, f := newSearchIn(t, map[string]string{
		"a.go": "alpha one\nalpha two\n",
		"b.go": "beta one\nbeta two\n",
		"c.go": "gamma one\ngamma two\n",
	})

	// Put a.go in side 0 and b.go in side 1.
	w.Open(s.h, "b.go", nil)
	s.settle()
	s.key("ctrl-cmd-right")
	s.settle()
	w.focusSide(s.h, paneLeft)
	s.settle()
	wantKinds(t, w, "file|file")

	// Open a results tab in side 1 alongside b.go (side 1 shows results with keys).
	f.res["alpha"] = hits(false, false, "a.go:1", "a.go:2")
	s.key("cmd-shift-F")
	s.typeText("alpha")
	s.key("enter")
	s.settle()
	wantKinds(t, w, "file|results")
	if w.kside != paneRight {
		t.Fatalf("setup: expected keys on results side (paneRight), got %v", w.kside)
	}

	// Open a stray base draft in the composer from the results side:
	// the box opens on a.go (side 0) with backSide=paneRight, backList=true.
	v, err := w.cfg.Book.AddBase("a.go", comments.BaseSelection{
		Base: "session", Label: "base", Text: "old line\n", Start: 0, End: 9, Quote: "old line\n",
	}, "draft on removed line", comments.Human)
	if err != nil {
		t.Fatalf("AddBase: %v", err)
	}
	w.bookChanged()
	w.openStray(s.h, v.ID)
	s.settle()
	if w.comp == nil || w.comp.tab.path != "a.go" {
		t.Fatalf("setup: composer not open on a.go (comp=%v)", w.comp)
	}

	// Host closes the results tab on side 1: side 1 now shows b.go (a file),
	// while the composer remains open on a.go in side 0.
	w.CloseMultibuffer(s.h)
	s.settle()
	if w.comp == nil {
		t.Fatalf("setup: composer should stay open on a.go after CloseMultibuffer")
	}
	wantKinds(t, w, "file|file")

	// Host opens c.go (recording the place left via here()) and then the user
	// navigates back: back must return to a.go (where the composer was), not
	// b.go (the unrelated file uncovered on side 1 when results closed).
	w.Open(s.h, "c.go", &wire.LineRange{From: 1, To: 1})
	s.settle()
	if w.cur.path != "c.go" {
		t.Fatalf("setup: expected c.go open, got %q", w.cur.path)
	}
	// Click/focus c.go to release the R84 hold from parking the composer, then go back.
	w.focusSide(s.h, w.kside)
	s.settle()

	w.Run(s.h, CmdNavBack)
	s.settle()
	if w.cur.path != "a.go" {
		t.Fatalf("nav back after host Open while composer was on a.go landed on %q (msg=%q), want a.go (backSide pointed at side 1's b.go after results closed)", w.cur.path, w.Message())
	}
}
