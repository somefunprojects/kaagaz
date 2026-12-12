package view

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
)

// Reviewer (piece 11, 8a7c275f8, item 1): the person scrolls right to read a
// long removed line, then scrolls down (a vertical wheel, no sideways part).
// A long text line leaves the sideways scroll where it was once it is out of
// view (maxLineW keeps the widest line laid out); an open removed block's long
// line must do the same, not snap the view left as it leaves the screen.
func TestP11gHScrollRemovedLineKeepsXOnVerticalScroll(t *testing.T) {
	long := strings.Repeat("removed ", 25) + "TAIL" // 204 columns
	var b strings.Builder
	for i := range 300 {
		b.WriteString("s")
		_ = i
		b.WriteString("\n")
	}
	run := func(t *testing.T, text string, blocks bool) (before, after float64) {
		x := newHarness(t, text)
		e := x.ed
		e.Blocks = e.Theme.ListStyle().Blocks
		if blocks {
			e.RowBlocks = func(*buffer.Snapshot) []RowBlock {
				return []RowBlock{{Key: 7, Line: 1, Lines: []string{long}, BaseLine: 1, Toggle: true}}
			}
		}
		x.frame()
		x.frame()
		e.Event(x.host, port.ScrollEvent{Pos: port.Point{X: e.textLeft() + 20, Y: 20}, Delta: port.Point{X: 50000}, Precise: true})
		x.frame()
		before = e.scrollX
		e.Event(x.host, port.ScrollEvent{Pos: port.Point{X: e.textLeft() + 20, Y: 20}, Delta: port.Point{Y: 3000}, Precise: true})
		x.frame()
		x.frame()
		return before, e.scrollX
	}
	// control: the long line is a text line
	cb, ca := run(t, "a\n"+long+"\n"+b.String(), false)
	t.Logf("text line: scrollX %v -> %v", cb, ca)
	if cb <= 0 || ca != cb {
		t.Fatalf("control: a long text line, scrollX %v -> %v; the test's premise is wrong", cb, ca)
	}
	rb, ra := run(t, "a\nb\n"+b.String(), true)
	t.Logf("removed line: scrollX %v -> %v", rb, ra)
	if rb <= 0 {
		t.Fatalf("scrollX = %v, want > 0 while the long removed line is in view", rb)
	}
	if ra != rb {
		t.Errorf("scrolling down past an open removed block's long line moved the view sideways: scrollX %v -> %v (a long text line keeps %v)", rb, ra, cb)
	}
}
