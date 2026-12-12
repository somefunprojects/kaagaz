package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

// Drag autoscroll in the review pane (view/list.go, edgeTick): a drag held
// below the pane keeps extending the selection down the excerpt on the
// frame clock, with no new pointer event; a wheel during the drag goes to
// the pane being dragged in.
func TestReviewPaneDragAutoscroll(t *testing.T) {
	l, _ := newLoop(t)
	defer l.Close()
	s := newSurface(t, l.W)
	d := s.driver()
	s.settle()
	d.GoTo("func Dist")
	d.Type(strings.Repeat("// one\n", 40)) // an excerpt taller than the pane
	d.Chord('S', 0)
	s.until("an item", func() bool { return l.W.Summary().Total >= 1 && !l.W.Busy() })
	s.size = port.Point{X: 1100, Y: 260} // a pane of a few rows: the excerpt is taller
	s.frame()
	rv := l.W.reviewRect()
	if !visible(rv) {
		t.Fatalf("no review pane: %v", rv)
	}
	now := time.Now()
	step := func(dt time.Duration) {
		now = now.Add(dt)
		s.w.Frame(s.h, port.FrameInfo{Now: now, Size: s.size, Scale: 2}, s.c, testShaper{W: 8})
	}
	snap := l.W.ReviewComposite()
	if snap.Doc == nil || len(snap.Doc.Items) == 0 || len(snap.Texts(snap.Doc.Items[0].Content)) == 0 {
		t.Fatal("no excerpt in the review")
	}
	text := snap.Texts(snap.Doc.Items[0].Content)[0]
	l.W.ReviewList().ScrollToItem(text)
	s.frame()
	oy, ok := l.W.ReviewList().TextOrigin(text)
	ed := l.W.ReviewList().EditorOf(text)
	if !ok || ed == nil {
		t.Fatal("the excerpt is not in view")
	}
	head := func() int { return ed.TextView().Selections.Main().Head }
	in := port.Point{X: rv.Min.X + 80, Y: rv.Min.Y + oy + ed.LineHeight()*1.5}
	s.w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: in, Clicks: 1})
	step(16 * time.Millisecond)
	out := port.Point{X: in.X, Y: rv.Max.Y + 30}
	s.w.Event(s.h, port.PointerEvent{Kind: port.PointerDrag, Pos: out})
	step(16 * time.Millisecond)
	atEdge := head()
	for range 120 { // two seconds, no pointer events
		step(16 * time.Millisecond)
	}
	if head() <= atEdge {
		t.Fatalf("the drag held below the review pane did not extend: head %d, at the edge %d (review text %d bytes)", head(), atEdge, len(l.W.ReviewText()))
	}
	s.w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: out})
	step(16 * time.Millisecond)
	end := head()
	for range 30 {
		step(16 * time.Millisecond)
	}
	if head() != end {
		t.Errorf("released: the head still moved, %d -> %d", end, head())
	}

	// a wheel during a drag goes to the dragged pane even when the pointer
	// has left it
	s.w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: in, Clicks: 1})
	step(16 * time.Millisecond)
	s.w.Event(s.h, port.PointerEvent{Kind: port.PointerDrag, Pos: port.Point{X: in.X, Y: in.Y + 20}})
	step(16 * time.Millisecond)
	before := head()
	s.w.Event(s.h, port.ScrollEvent{Pos: port.Point{X: l.W.fileRect().Min.X + 5, Y: in.Y}, Delta: port.Point{Y: -60}})
	step(16 * time.Millisecond)
	if head() >= before { // the view went up: so did the row under the pointer
		t.Errorf("a wheel during a review-pane drag did not move the range: head %d, was %d", head(), before)
	}
	s.w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: in})
}
