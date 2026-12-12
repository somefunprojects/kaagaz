package view

import (
	"testing"

	"github.com/somefunprojects/kaagaz/text/selection"
)

// Promise: grids are cached by table text and width/scale/face so an edit
// outside an untouched table does not re-shape its cells.
//
// gridTabAt clears grid.used every frame but only marks grid.used[key]=true
// inside lookupGrid, which is skipped while t.done==true. Two idle frames
// (e.g. caret blinks) sweep grid.boxes completely empty.
func TestZZNeonOneviewCacheEvictedOnIdleFrames(t *testing.T) {
	r := gridRig(t, gridSrc)
	e := r.ed
	if e.gridShown(4) == nil {
		t.Fatal("premise: grid shown")
	}
	// Two idle frames (e.g. caret blink ticks) with no edits.
	r.frame()
	r.frame()
	r.frame()

	// Edit line 0 (outside the table); the table's text and geometry did not change.
	e.setSel(0, selection.Caret(0))
	r.runCmd("edit.insert", Args{Text: "x"})
	r.frame()

	if e.grid.shaped > 0 {
		t.Fatalf("unrelated edit outside table re-shaped %d cells after idle frames evicted grid.boxes", e.grid.shaped)
	}
}
