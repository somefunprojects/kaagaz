package view

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

// Drag autoscroll at the top and bottom edges (pointer.go, edgeScroll),
// driven by pointer events and frames on a fake clock: no window, no timer.
// Each step is one input or one frame at a given time, so these port to a
// scenario runner one line per step.

// clockHost remembers the frame time the editor last asked to be woken at.
type clockHost struct {
	nopHost
	wakeAt time.Time
}

func (h *clockHost) InvalidateAt(t time.Time) { h.wakeAt = t }

type edgeRig struct {
	*harness
	h   *clockHost
	now time.Time
}

func newEdgeRig(t *testing.T, lines int) *edgeRig {
	var b strings.Builder
	for i := range lines {
		fmt.Fprintf(&b, "line %03d\n", i)
	}
	x := newHarness(t, b.String())
	r := &edgeRig{harness: x, h: &clockHost{}, now: time.Unix(1_800_000_000, 0)}
	r.ed.Event(r.h, port.FocusEvent{Focused: true})
	r.step(0)
	return r
}

// step advances the fake clock by d and builds a frame at that time.
func (r *edgeRig) step(d time.Duration) {
	r.now = r.now.Add(d)
	c := &recCanvas{}
	r.ed.Frame(r.h, port.FrameInfo{Now: r.now, Size: port.Point{X: testW, Y: testH}, Scale: 2}, c, fakeShaper{W: testCW})
	if c.depth != 0 {
		r.t.Fatalf("unbalanced canvas stack: %d", c.depth)
	}
}

// run builds frames every 16 ms for d.
func (r *edgeRig) run(d time.Duration) {
	for t := time.Duration(0); t < d; t += 16 * time.Millisecond {
		r.step(16 * time.Millisecond)
	}
}

func (r *edgeRig) ev(e port.Event) { r.ed.Event(r.h, e) }
func (r *edgeRig) pressAt(p port.Point) {
	r.ev(port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1})
}
func (r *edgeRig) dragAt(p port.Point) { r.ev(port.PointerEvent{Kind: port.PointerDrag, Pos: p}) }
func (r *edgeRig) releaseAt(p port.Point) {
	r.ev(port.PointerEvent{Kind: port.PointerRelease, Pos: p})
}

func (r *edgeRig) scrollPx() float64 { return r.ed.scrollYU().Px() }
func (r *edgeRig) headLine() int     { return r.ed.pt(r.ed.sel.Main().Head).Line }
func (r *edgeRig) anchorLine() int   { return r.ed.pt(r.ed.sel.Main().Anchor).Line }

// below and above are points dist px past the bottom and top of the text area.
func (r *edgeRig) below(dist float32) port.Point {
	return port.Point{X: r.ed.textX() + 3*testCW, Y: r.ed.viewH() - 1 + dist}
}
func (r *edgeRig) above(dist float32) port.Point {
	return port.Point{X: r.ed.textX() + 3*testCW, Y: -dist}
}

// lastWholeLine is the line just below the last row the text area shows.
func (r *edgeRig) lastWholeLine() int {
	return int((r.scrollPx() + float64(r.ed.viewH())) / float64(r.ed.lineH))
}

func TestDragAutoscrollBottomAndTop(t *testing.T) {
	r := newEdgeRig(t, 400)
	lh := float64(r.ed.lineH)
	r.pressAt(r.at(2, 1))
	r.step(16 * time.Millisecond)
	r.dragAt(r.below(20))
	r.step(16 * time.Millisecond) // the tick starts here: nothing scrolled yet
	if s := r.scrollPx(); s != 0 {
		t.Fatalf("scrolled %.1f px on the frame the pointer left; the first tick only starts the clock", s)
	}
	if r.h.wakeAt.IsZero() || !r.h.wakeAt.After(r.now) {
		t.Fatalf("no next tick asked for: wakeAt %v, now %v", r.h.wakeAt, r.now)
	}
	r.run(time.Second)
	s1 := r.scrollPx()
	// 20 px past the edge: 8 + 0.25*20 = 13 lines a second
	if want := 13 * lh; s1 < 0.8*want || s1 > 1.2*want {
		t.Errorf("one second 20 px below the edge scrolled %.0f px, want about %.0f (13 lines)", s1, want)
	}
	if got, want := r.headLine(), r.lastWholeLine()-1; got < want-1 || got > want+1 {
		t.Errorf("selection head on line %d, want the row at the bottom edge (about %d)", got, want)
	}
	if r.anchorLine() != 2 {
		t.Errorf("anchor moved to line %d, want 2", r.anchorLine())
	}

	// farther out: faster
	r.dragAt(r.below(120))
	r.run(time.Second)
	if s2 := r.scrollPx() - s1; s2 < 2*s1 {
		t.Errorf("one second 120 px below scrolled %.0f px, not much faster than %.0f at 20 px", s2, s1)
	}

	// back inside: it stops
	r.dragAt(port.Point{X: r.ed.textX() + 3*testCW, Y: r.ed.viewH() / 2})
	r.step(16 * time.Millisecond)
	s3 := r.scrollPx()
	r.run(500 * time.Millisecond)
	if s := r.scrollPx(); s != s3 {
		t.Errorf("pointer back inside, still scrolled %.1f px", s-s3)
	}

	// the top edge: scrolls up, the head follows the top row
	r.dragAt(r.above(0))
	r.step(16 * time.Millisecond)
	r.run(time.Second)
	s4 := r.scrollPx()
	if up := s3 - s4; up < 0.8*8*lh || up > 1.2*8*lh {
		t.Errorf("one second at the top edge scrolled up %.0f px, want about %.0f (8 lines)", up, 8*lh)
	}
	if got, want := r.headLine(), int(s4/lh); got < want || got > want+1 {
		t.Errorf("selection head on line %d, want the top row %d", got, want)
	}

	// released outside: it stops
	r.releaseAt(r.above(40))
	r.step(16 * time.Millisecond)
	s5 := r.scrollPx()
	r.run(500 * time.Millisecond)
	if s := r.scrollPx(); s != s5 {
		t.Errorf("button released, still scrolled %.1f px", s-s5)
	}
}

// A frame that comes late scrolls by the time that passed, capped, so a
// stall does not throw the view a screen away.
func TestDragAutoscrollUsesFrameClock(t *testing.T) {
	r := newEdgeRig(t, 400)
	r.pressAt(r.at(2, 1))
	r.dragAt(r.below(0))
	r.step(16 * time.Millisecond)
	r.step(50 * time.Millisecond)
	a := r.scrollPx()
	if want := 8 * float64(r.ed.lineH) * 0.05; a < want*0.9 || a > want*1.1 {
		t.Errorf("50 ms at the edge scrolled %.2f px, want %.2f", a, want)
	}
	r.step(10 * time.Second)
	if b := r.scrollPx() - a; b > 8*float64(r.ed.lineH)*0.11 {
		t.Errorf("a 10 s gap scrolled %.0f px: the step is not capped", b)
	}
	// no time passing: no scroll
	c := r.scrollPx()
	r.step(0)
	if r.scrollPx() != c {
		t.Error("a frame at the same time scrolled")
	}
}

// A wheel scroll while the button is held: the range follows the row now
// under the (still) pointer.
func TestDragWithWheel(t *testing.T) {
	r := newEdgeRig(t, 400)
	r.pressAt(r.at(2, 1))
	r.dragAt(r.at(6, 1))
	r.step(16 * time.Millisecond)
	if r.headLine() != 6 {
		t.Fatalf("head on line %d, want 6", r.headLine())
	}
	r.ev(port.ScrollEvent{Pos: r.at(6, 1), Delta: port.Point{Y: 10 * r.ed.lineH}})
	r.step(16 * time.Millisecond)
	if r.headLine() != 16 || r.anchorLine() != 2 {
		t.Errorf("after a 10-line wheel scroll: anchor line %d, head line %d; want 2 and 16", r.anchorLine(), r.headLine())
	}
	// without a button: a wheel moves only the view
	r.releaseAt(r.at(6, 1))
	r.step(16 * time.Millisecond)
	r.ev(port.ScrollEvent{Pos: r.at(6, 1), Delta: port.Point{Y: 10 * r.ed.lineH}})
	r.step(16 * time.Millisecond)
	if r.headLine() != 16 {
		t.Errorf("wheel without a drag moved the head to line %d", r.headLine())
	}
}

// A triple click takes the line and its line ending: the head is at the
// start of the next line (DECISIONS.md, "Triple click"; pointer.go unitAt).
func TestTripleClickTakesLineEnding(t *testing.T) {
	x := newHarness(t, "one\ntwo\nthree")
	x.click(1, 1, 3, 0)
	x.wantSel("4>8") // "two\n": the caret at the start of "three"
	x.click(2, 1, 3, 0)
	x.wantSel("8>13") // the last line has no ending to take
}
