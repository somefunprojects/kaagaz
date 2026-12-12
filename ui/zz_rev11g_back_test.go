package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// rev11g, R71 3, SMALL: "cmd-alt-left goes back". Reading by the wheel
// leaves the caret where it was, so the step back (backHere keeps the
// selection only, and SelectRange reveals it) comes back to the caret's
// line and not to what was on screen when the file was picked.
func TestZZRev11gBackReturnsToWhatWasOnScreen(t *testing.T) {
	t.Skip("listed SMALL (eleventh manager, 2026-11-22): back returns to the caret, not the scrolled view; backHere is shared by every jump, outside R71; see notes/NEXT.md")
	w, s := rev11gTree(t, port.Point{X: 1280, Y: 800}, "b.go")
	w.Event(s.h, port.ScrollEvent{Pos: port.Point{X: 200, Y: 300}, Delta: port.Point{Y: 1500}})
	s.settle()
	top := w.FileEditor().TopLine()
	if top == 0 {
		t.Fatal("setup: the wheel did not scroll")
	}
	s.pressCrumb("pkg")
	s.click(s.rowAt("b.go"), 1)
	s.settle()
	if f := w.Summary().File; f != "pkg/b.go" {
		t.Fatalf("setup: shown %q", f)
	}
	rev11gBack(w, s)
	if got := w.FileEditor().TopLine(); got != top {
		t.Errorf("back shows line %d at the top, left at line %d", got+1, top+1)
	}
}
