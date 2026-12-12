package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Independent review of 4c0f40678 (besideTour): failing tests only.

// BIG (R84/R93): when besideTour creates the second side from a single-side
// tour, the window splits (halving the tour's pane at the next layout), yet
// besideTour never calls forgetPainted(true) (unlike openEntries, moveTab,
// splitTab, turnSplit). Before a frame paints the split, returning to the tour
// and commenting opens a comment box on the stale full-width paint record
// instead of refusing until painted at the new width.
func TestZZNeonTourBackForgetPaintedOnSplit(t *testing.T) {
	x := newControlled(t)
	refsFiles(t, x)
	w, h := x.l.W, x.s.h
	x.s.size = port.Point{X: 1600, Y: 900}
	setKeys(w, PresetKeymap(PresetVSCode))
	tourBackLayout(t, x, "left", "pkg/c.go", func() {
		if _, err := x.show(t, tourOf(t, x, tourText)); err != nil {
			t.Fatal(err)
		}
	})
	x.waitMB(t, "c line 7")
	x.s.frame()
	if err := w.MultibufferGoTo(h, "c line 7"); err != nil {
		t.Fatal(err)
	}
	x.s.frame()
	if w.twoSides() {
		t.Fatal("setup: expected single side before enter")
	}
	// Synchronous enter (pkg/c.go is already held in w.tabs by the tour):
	// besideTour makes paneRight; no frame has painted the split layout yet.
	x.s.key("cmd-alt-shift-enter")
	if !w.twoSides() || w.kside != paneRight || w.cur.path != "pkg/c.go" {
		t.Fatalf("enter did not split: twoSides=%v kside=%d file=%q", w.twoSides(), w.kside, w.Summary().File)
	}
	// Return to the tour and press comment BEFORE any frame paints the split.
	x.s.key("ctrl-minus")
	if w.Focus() != "results" || w.kside != paneLeft {
		t.Fatalf("back did not focus tour: focus=%q kside=%d", w.Focus(), w.kside)
	}
	x.s.key("ctrl-alt-C")
	if w.comp != nil {
		t.Fatalf("R84/R93: comment box opened on tour before any frame painted the newly split layout")
	}
}

// BIG: a tour stop beyond the live file cap shows an "Open" button (mbuf.ActOpen)
// in its header. Clicking that button routes through mbAction -> showFrom instead
// of besideTour, so when the tour is alone on paneLeft it opens the file in the
// tour's side and covers the tour.
func TestZZNeonTourBackActOpenCoversTour(t *testing.T) {
	x := newControlled(t)
	refsFiles(t, x)
	w, h := x.l.W, x.s.h
	x.s.size = port.Point{X: 1400, Y: 1600}
	setKeys(w, PresetKeymap(PresetVSCode))
	tourBackLayout(t, x, "left", "pkg/c.go", func() {
		if _, err := x.show(t, tourOf(t, x, tourText)); err != nil {
			t.Fatal(err)
		}
	})
	x.waitMB(t, "c line 7", "d line 4")
	p := w.listResults()
	v := w.resultsTab(p)
	p.m.MaxFiles = 1
	p.m.Rebuild()
	var pt port.Point
	x.s.until("Open cell on stop 3", func() bool {
		x.s.frame()
		var ok bool
		pt, ok = w.MultibufferCellPoint(3, "Open")
		return ok
	})
	w.Event(h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Clicks: 1, Pos: pt})
	w.Event(h, port.PointerEvent{Kind: port.PointerRelease, Button: port.ButtonPrimary, Pos: pt})
	x.s.until("d.go opened", func() bool { x.s.frame(); return w.cur != nil && w.cur.path == "pkg/d.go" && w.Focus() == "file" })
	if w.whereIs(v) != paneLeft || w.sides[paneLeft].cur != v || w.kside != paneRight {
		t.Fatalf("Open button covered or moved the tour: tour in %d (cur=%v), keys %d; L %q R %q",
			w.whereIs(v), w.sides[paneLeft].cur == v, w.kside, sideTitles(w, paneLeft), sideTitles(w, paneRight))
	}
}

// SMALL: double-clicking a tour stop's header (OnHeadDouble -> mbEnter ->
// besideTour) splits a single-side window and moves focus to the new right side
// without calling endPress() (unlike moveTab and splitTab), leaving w.capture
// stuck on the tour's left side.
func TestZZNeonTourBackDoubleClickLeavesCapture(t *testing.T) {
	x := newControlled(t)
	refsFiles(t, x)
	w, h := x.l.W, x.s.h
	setKeys(w, PresetKeymap(PresetVSCode))
	tourBackLayout(t, x, "left", "pkg/c.go", func() {
		if _, err := x.show(t, tourOf(t, x, tourText)); err != nil {
			t.Fatal(err)
		}
	})
	x.waitMB(t, "c line 7")
	x.s.frame()
	pt, ok := w.MultibufferHeadPoint(2)
	if !ok {
		t.Fatal("setup: no head point for stop 2")
	}
	w.Event(h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Clicks: 2, Pos: pt})
	x.s.settle()
	if !w.twoSides() || w.kside != paneRight || w.cur.path != "pkg/c.go" {
		t.Fatalf("double-click did not open beside tour: twoSides=%v kside=%d file=%q", w.twoSides(), w.kside, w.Summary().File)
	}
	if w.capture != paneNone || w.captureTab != nil {
		t.Fatalf("besideTour left stale pointer capture on tour side after split: capture=%d captureTab=%v", w.capture, w.captureTab != nil)
	}
}
