package view

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
)

// A removed line wider than every line of the file's text, in a tab that
// does not wrap (a code tab): the person scrolls right to read its end. The
// horizontal scroll's range comes from the buffer's lines only (maxLineW),
// so the removed line's tail is cut at the pane's edge and nothing brings it
// into view.
func TestP11FLongRemovedLineScrollsIntoView(t *testing.T) {
	long := strings.Repeat("removed ", 200) + "TAIL" // far wider than the view
	// control: the same scroll over a buffer line that wide does scroll
	ctl := newHarness(t, "a\n"+long+"\nc\n")
	ctl.frame()
	ctl.ed.Event(ctl.host, port.ScrollEvent{Pos: port.Point{X: ctl.ed.textLeft() + 20, Y: 20}, Delta: port.Point{X: 5000}, Precise: true})
	ctl.frame()
	if ctl.ed.scrollX <= 0 {
		t.Fatal("premise: a horizontal scroll over a long buffer line does not scroll")
	}
	x := newHarness(t, "a\nb\nc\n")
	e := x.ed
	e.Blocks = e.Theme.ListStyle().Blocks
	lines := []string{long}
	e.RowBlocks = func(*buffer.Snapshot) []RowBlock {
		return []RowBlock{{Key: 7, Line: 1, Lines: lines, BaseLine: 1, Toggle: true}}
	}
	x.frame()
	x.frame()
	if e.wrapW > 0 {
		t.Fatal("premise: the editor wraps")
	}
	if _, ok := e.BlockRowPoint(func(_ uint64, _ int, text string) bool { return strings.HasSuffix(text, "TAIL") }); !ok {
		t.Fatal("premise: the removed row is not painted")
	}
	if float32(len(long))*e.charW <= e.size.X {
		t.Fatalf("premise: the removed line (%d chars) fits the view", len(long))
	}
	e.Event(x.host, port.ScrollEvent{Pos: port.Point{X: e.textLeft() + 20, Y: 20}, Delta: port.Point{X: 5000}, Precise: true})
	x.frame()
	if e.scrollX <= 0 {
		t.Fatalf("scrolled right over a removed line %d chars wide: scrollX = %v, want > 0 (its tail cannot be read)", len(long), e.scrollX)
	}
}
