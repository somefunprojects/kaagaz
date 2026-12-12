package ui

import "testing"

// A clean tab that holds the text the load read of its file, or lags the
// disk the load read (it has seen nothing since the load began; it will
// take the write in), holds the review's text: its folded file is not
// changed (TestFoldedFileHeadKeyUnticks failed so under load, the tab
// taking in after the load began). No revision is compared (tabLoaded).
// An edit after it still counts.
func TestFoldedFileTabCaughtUpWithTheLoadIsNotChanged(t *testing.T) {
	l, s := fcSurface(t, 6)
	defer l.Close()
	w := l.W
	s.until("a/a.go's excerpt live", func() bool { return w.CodeGoTo(s.h, "return 222") == nil })
	// setup (manager, 2026-12-04): wait for fcSurface's tabs to take in its writes and
	// for any load they trigger to finish before folding; otherwise a 250 ms poll can
	// land after the fold and rebuild whole, releasing the clean, folded file's tab.
	fcTabsCaughtUp(t, l, s, 6)
	ffFold(t, w, s, "a/a.go", true)
	if tb := w.tabs["a/a.go"]; tb == nil || tb.doc.Modified() {
		t.Fatal("premise: a/a.go is not a clean tab")
	}
	if len(w.changedFolded()) != 0 {
		t.Fatal("premise: a clean folded file counts changed")
	}
	// an edit to it counts: the file is changed under its items
	w.setFocus(s.h, paneLeft)
	if err := w.Open(s.h, "a/a.go", nil); err != nil {
		t.Fatal(err)
	}
	s.until("a/a.go's tab", func() bool { return w.cur != nil && w.cur.path == "a/a.go" })
	if err := s.driver().GoTo("return 222"); err != nil {
		t.Fatal(err)
	}
	s.driver().Type("/*x*/ ")
	w.setFocus(s.h, paneRight)
	s.frame()
	if len(w.changedFolded()) == 0 {
		t.Fatal("an unsaved edit to the folded file does not count")
	}
}
