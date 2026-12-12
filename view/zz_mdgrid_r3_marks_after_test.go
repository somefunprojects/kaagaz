package view

import (
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/selection"
	"github.com/somefunprojects/kaagaz/view/decor"
)

// Review r3 (mdtable-grid, 2026-12-10), small (open question 2; fails the same
// way on editor). gridShown calls e.Marks(e.snap, a, z+1) where z is
// LineEnd(t.last) (so z+1 is LineStart(t.last+1)) and hides the grid if any
// mark is returned, without checking mark bounds. ui/codeview.go's marksOf
// treats [from, to] inclusively (at > to || max(b, at) < from), so a comment
// on the line immediately following a table (e.g. a heading with no blank line
// between) hides the in-place grid and leaves bare source with no dim line.
func TestZZMdgridR3CommentAfterTableKeepsGrid(t *testing.T) {
	src := "| A | B |\n|---|---|\n| 1 | 2 |\n# Heading\n"
	r := newProse1bRig(t, src, 600, 800)
	cStart := r.ed.text.LineStart(3) // line immediately after the table (== z+1)
	cEnd := r.ed.text.LineEnd(3)
	r.ed.Marks = func(_ *buffer.Snapshot, from, to int) []decor.Mark {
		if cStart > to || cEnd < from {
			return nil
		}
		return []decor.Mark{{From: cStart, To: cEnd, ID: "c1"}}
	}
	r.ed.setSel(0, selection.Caret(r.ed.text.Len()))
	r.settle()
	pl, _ := painted(r, 2)
	_, hasNote := noteBox(r)
	if !pl.Grid && !hasGridBox(r.ed) && !hasNote {
		t.Fatal("comment on the line immediately after a table hid the in-place grid, leaving bare source with no dim line")
	}
}
