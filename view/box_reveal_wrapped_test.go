package view

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// A box revealed far below, under rows not laid out yet that wrap: the
// rows between come out taller than they were counted when the reveal was
// worked out. The rows above the box are measured before it is placed
// (the owner's seat, 2026-12-14: a comment box on a line of a long
// Markdown file opened off screen).
func TestRevealBoxUnderWrappedRowsNotLaidOutYet(t *testing.T) {
	long := strings.Repeat("word ", 60) // several rows at the harness width
	var b strings.Builder
	for range 400 {
		b.WriteString(long + "\n")
	}
	x := newHarness(t, b.String())
	x.ed.Wrap = true
	x.frame()
	H := x.ed.viewH()
	const line = 300
	setBoxes(x, nil, testBox{"c", line, 63})
	x.ed.RevealBox("c")
	x.frame()
	x.frame()
	r, ok := x.ed.BoxRect("c")
	if !ok || r.Max.Y > H+0.5 || r.Min.Y < 0 {
		t.Fatalf("the box is at %v (painted: %v), the view is %v tall: typed text would land unseen", r, ok, H)
	}
	// in view: asked again, nothing scrolls, and a scroll by hand after is kept
	y := x.ed.ScrollY()
	x.ed.RevealBox("c")
	x.frame()
	if x.ed.ScrollY() != y {
		t.Fatalf("revealing a box in view scrolled from %v to %v", y, x.ed.ScrollY())
	}
	x.ed.Event(x.host, port.ScrollEvent{Pos: port.Point{X: 100, Y: 100}, Delta: port.Point{Y: -3 * x.ed.lineH}})
	x.frame()
	x.frame()
	if got := x.ed.ScrollY(); got >= y {
		t.Fatalf("a scroll by hand after the reveal was undone: at %v, was %v", got, y)
	}
}
