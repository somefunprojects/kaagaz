package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// SMALL (doubt ii of rev11d). The ui test surface was raised from 800 to
// 1400 px tall in the text-pane retirement (headless_test.go), because the
// review's notes now wrap. At 800 px ten ui tests fail on their premise
// (the item is not painted whole when the review loads). The product's
// own loop window is 1280x820 (cmd/dt/loop.go). In it, a one-line edit's
// review opens with the edit's excerpt not painted whole: the person sees
// the base claim and workspace notes. (R115 restated: the check was the
// paint record's unseen count; it is now the added line's row painted whole
// in the pane's text item.) The test window is taller than any window the
// product opens, so no ui test sees what a person sees on first load.
func TestZZRev11dOneLineEditIsOnScreenInTheLoopWindow(t *testing.T) {
	l, _ := newLoop(t)
	defer l.Close()
	s := newSurface(t, l.W)
	s.size = port.Point{X: 1280, Y: 820} // cmd/dt/loop.go: the loop's window
	d := s.driver()
	s.settle()
	if err := d.GoTo("// Point is"); err != nil {
		t.Fatal(err)
	}
	d.Type("// Edited by hand.\n")
	d.Chord('S', 0)
	s.until("the review of the saved edit", func() bool {
		return !l.W.Document().Modified() && !l.W.Busy() && len(l.W.ReviewItems()) == 1
	})
	for range 3 {
		s.frame()
	}
	w := l.W
	_, _, text := onlyItem(t, w)
	snap, lines := w.ReviewList().EditorOf(text).PaintedRows()
	shown := false
	for _, pl := range lines {
		if snap != nil && pl.R0 <= pl.R1 && pl.R0 == 0 && pl.R1 == pl.Rows-1 {
			t0 := snap.Text()
			shown = shown || strings.Contains(t0.Slice(t0.LineStart(pl.Line), t0.LineEnd(pl.Line)).String(), "// Edited by hand.")
		}
	}
	if !shown {
		t.Fatalf("in the loop's own 1280x820 window, the review of a one-line edit opens with its added line not painted whole; the pane is %v px tall", w.reviewRect().Dy())
	}
}
