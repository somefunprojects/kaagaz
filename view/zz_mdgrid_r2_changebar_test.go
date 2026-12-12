package view

import (
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/selection"
	"github.com/somefunprojects/kaagaz/view/decor"
)

// Review r2 (mdtable-grid, 2026-12-10), open question 2. The promise: in
// prose mode every recognised top-level table within the caps is shown as a
// table, or gets a dim line saying why; never bare source with nothing said.
// gridShown keeps the source of an in-place table while any Decor with a
// line background or bar meets it, and a file tab's Decor carries the git
// change marks (ui/changemarks.go: LineBg and Bar) for every edited line.
// So any table edited since the last commit shows bare source at rest, no
// grid, no box, no dim line, for as long as the change is uncommitted. The
// caret is far away; nothing is selected. (Fails the same way on editor:
// gridShown's Decor rule is from the grid's round 2.)
func TestZZMdgridR2ChangeBarTableNotBare(t *testing.T) {
	src := "x\n\n| A | B |\n|---|---|\n| a | b |\n\nafter\n"
	r := newProse1bRig(t, src, 600, 800)
	r.ed.Decor = func(snap *buffer.Snapshot, from, to int) []decor.Span {
		a := snap.Text().LineStart(4) // the body row was edited
		return []decor.Span{{From: a, To: a + 9, LineBg: 0x10, Bar: 0x20, Tick: decor.TickChange}}
	}
	r.ed.setSel(0, selection.Caret(0))
	r.settle()
	if gridOf(r, 2) == nil {
		t.Fatal("premise: the table has a grid")
	}
	pl, _ := painted(r, 4)
	if pl.Grid {
		return
	}
	for _, b := range r.ed.boxes {
		if b.At >= r.ed.text.LineStart(2) && b.At <= r.ed.text.LineStart(5) {
			return // a box or a dim line under the table
		}
	}
	t.Fatal("a table with a change bar shows bare source at rest: no grid and no dim line")
}
