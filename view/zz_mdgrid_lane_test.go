package view

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// Review (mdtable-grid, 2026-12-10): a press on the scrollbar's lane at the
// dim line's row is the scrollbar's, as at any text row. On editor that row
// was a text row and the lane had it; the boxed grid already gives the lane
// back (InLane, scrollbar.go: "mdgrid:" only). The "mdnote:" box is painted
// the full width, so the scrollbar has a dead strip one row tall at every
// table in a list or quote, too large or too wide.
func TestZZMdgridNoteLeavesTheLane(t *testing.T) {
	src := "- item\n\n  | a | b |\n  |---|---|\n  | x | y |\n\nafter\n" + strings.Repeat("filler line\n", 80)
	r := newProse1bRig(t, src, 600, 400)
	r.ed.setSel(0, selection.Caret(0))
	r.settle()
	key := ""
	for _, b := range r.ed.boxes {
		if strings.HasPrefix(b.Key, "mdnote:") {
			key = b.Key
		}
	}
	rect, ok := r.ed.BoxRect(key)
	if key == "" || !ok {
		t.Fatal("premise: a dim line painted under the list's table")
	}
	if !r.ed.hasLane() {
		t.Fatal("premise: the rig has a scrollbar lane")
	}
	x := r.size.X - 2
	if !r.ed.InLane(port.Point{X: x, Y: rect.Max.Y + r.ed.lineH/2}) {
		t.Fatal("premise: the lane at the text row under the dim line is the scrollbar's")
	}
	if !r.ed.InLane(port.Point{X: x, Y: (rect.Min.Y + rect.Max.Y) / 2}) {
		t.Fatal("a press on the scrollbar lane at the dim line's row is taken by the dim line")
	}
}
