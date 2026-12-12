package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// A folded file's head never pins (front's ruling for piece 10 with
// pinned headers): it is the file's one row, so nothing of the file is
// under it; scrolled partly out at the top it scrolls out as any row.
func TestFoldedFileHeadNeverPins(t *testing.T) {
	l, s := fcSurface(t, 30)
	defer l.Close()
	w := l.W
	ffFold(t, w, s, "gen/g.go", true)
	gh := fileHeadID(t, w, "gen/g.go")
	snap := w.ReviewComposite()
	i, ok := snap.Index(gh)
	if !ok {
		t.Fatal("premise: the folded file has no head row")
	}
	if j, ok := snap.PinHead(i); ok {
		t.Fatalf("a folded file's head row is under a pin (head %d)", j)
	}
	list := w.ReviewList()
	list.ScrollToItem(gh)
	s.frame()
	list.Event(paneHost{s.h}, port.ScrollEvent{Delta: port.Point{Y: 3}})
	s.frame()
	s.frame()
	if id, _, ok := pinOf(w); ok && id == gh {
		t.Fatal("a folded file's head, cut at the top, pinned")
	}
}
