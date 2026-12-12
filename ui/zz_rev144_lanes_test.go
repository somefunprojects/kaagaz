package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// twoLaneSurface is a code view over a review with two lanes of one section
// (Code, R114): a new exported function (Decisions) and a comment edit
// (Logic).
func twoLaneSurface(t *testing.T) (*Loop, *surface) {
	t.Helper()
	l, _ := newLoop(t)
	s := newSurface(t, l.W)
	d := s.driver()
	inRank(l.W) // its users read items by their rank index
	s.settle()
	if err := d.GoTo("// Point is"); err != nil {
		t.Fatal(err)
	}
	d.Type("// Edited by hand.\n")
	if err := d.GoTo("// Empty reports"); err != nil {
		t.Fatal(err)
	}
	d.Type("// Zero is the origin.\nfunc Zero() Point { return Point{} }\n\n")
	d.Chord('S', 0)
	s.until("the review of both edits", func() bool { return !l.W.Document().Modified() && !l.W.Busy() && len(l.W.ReviewItems()) >= 2 })
	s.frame()
	s.frame()
	if n := len(l.W.laneSegs()); n < 1 { // one section, Code (R114): the lane strip tests add Tests
		l.Close()
		t.Fatalf("premise: %d lanes", n)
	}
	return l, s
}

// A press on the second lane's segment puts that lane's head at the top of
// the list; the strip must then name the second lane as the current one.
// laneSegs tests "top" before it appends the lane whose head is top, so
// the lane above (or, for the first, none) is marked current.
func TestZZRev144PressedLaneIsCurrent(t *testing.T) {
	l, s := twoLaneSurface(t)
	defer l.Close()
	addTestSection(t, l, s) // the strip's lanes are the review's sections (R114)
	w := l.W
	segs := w.laneSegs()
	sr := laneRects(w.lay.lanes, len(segs), w.th.Space)[1]
	p := port.Point{X: sr.Min.X + 2, Y: sr.Min.Y + 4}
	w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1})
	w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: p})
	s.frame()
	if vis := w.ReviewList().Visible(); len(vis) == 0 || vis[0] != segs[1].id {
		t.Fatalf("premise: the list starts at %v, not the second lane's head %d", vis, segs[1].id)
	}
	after := w.laneSegs()
	if !after[1].cur || after[0].cur {
		t.Fatalf("the second lane's head is the first row in view, yet the strip marks %+v current", after)
	}
}
