package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

// The file head's box (the owner's ask): the items' box in place of the
// "mark file" button, pressing the same bulk mark (ActMarkFile, R55).

// fileBoxOf is the box of the file head the review shows first.
func (r *foldRig) fileBox() view.MarkState {
	r.t.Helper()
	snap := r.w.ReviewComposite()
	for i := 0; i < snap.Len(); i++ {
		if h := snap.Item(i).Head; h != nil && h.Kind == view.HeadFile {
			if h.Cells[0].Role != view.CellMark || h.Cells[0].Action != reviewcomp.ActMarkFile {
				r.t.Fatalf("the file head's first cell is not its box: %+v", h.Cells)
			}
			return h.Cells[0].Mark
		}
	}
	r.t.Fatal("no file head")
	return 0
}

// pressFileBox presses the file's box where the last frame painted it.
func (r *foldRig) pressFileBox() {
	r.t.Helper()
	p, ok := r.w.CodeActionPoint(1, reviewcomp.ActMarkFile)
	if !ok {
		r.t.Fatal("no file box painted")
	}
	r.s.driver().Click(p, 1)
	r.frames()
}

// TestFileBoxTicksWithTheLastItem: some items ticked by hand is an open
// box; the last one ticked (the key, as ever) ticks it; un-ticking one
// opens it.
func TestFileBoxTicksWithTheLastItem(t *testing.T) {
	r := threeItems(t, -1)
	if r.fileBox() != view.MarkOpen {
		t.Fatal("nothing ticked: the file's box is not open")
	}
	r.mark(0, 1)
	if r.fileBox() != view.MarkOpen {
		t.Fatal("two of three ticked: the file's box is not open")
	}
	r.caret(2, false)
	if !r.w.Run(r.s.h, CmdMarkReviewed) {
		t.Fatal("the mark key was not taken")
	}
	r.frames()
	r.want(2, reviewdoc.Reviewed, true)
	if r.fileBox() != view.MarkDone {
		t.Fatalf("the last item ticked by the key: the file's box is %v, not done", r.fileBox())
	}
	r.mark(1) // takes its tick back
	r.want(1, reviewdoc.Unreviewed, false)
	if r.fileBox() != view.MarkOpen {
		t.Fatal("an item un-ticked: the file's box is still done")
	}
}

// TestFileBoxPressIsTheBulkMark: a press on the box ticks what the button
// ticked, saying so as it did; pressed with every item ticked it ticks
// nothing and says "0 ticked" (the command's meaning today, unchanged).
func TestFileBoxPressIsTheBulkMark(t *testing.T) {
	r := threeItems(t, -1)
	r.mark(0)
	r.pressFileBox()
	if !strings.Contains(r.w.Message(), ": 2 ticked") {
		t.Fatalf("the press said %q, want 2 ticked", r.w.Message())
	}
	for i := range 3 {
		r.want(i, reviewdoc.Reviewed, true)
	}
	if r.fileBox() != view.MarkDone {
		t.Fatal("the file ticked: its box is not done")
	}
	r.pressFileBox()
	if !strings.Contains(r.w.Message(), ": 0 ticked") {
		t.Fatalf("pressed with all ticked, it said %q, want 0 ticked", r.w.Message())
	}
	for i := range 3 {
		r.want(i, reviewdoc.Reviewed, true)
	}
	if r.fileBox() != view.MarkDone {
		t.Fatal("pressed again: the file's box is not done")
	}
}

// TestFileBoxSkipsUnsaved: a press with an item of unsaved edits ticks the
// others and says it skipped it (R115); that item is not ticked, nor is the
// file's box.
func TestFileBoxSkipsUnsaved(t *testing.T) {
	r := threeItems(t, -1)
	w, s := r.w, r.s
	if err := w.CodeGoTo(s.h, "// Point is"); err != nil {
		t.Fatal(err)
	}
	s.frame()
	s.driver().Type("/*unsaved*/ ")
	s.frame()
	if !w.ReviewComposite().Drifted(r.content(1)) {
		t.Fatal("premise: item 1 did not drift after unsaved edit")
	}
	r.pressFileBox()
	if !strings.Contains(w.Message(), "2 ticked, 1 unsaved skipped") {
		t.Fatalf("the press said %q", w.Message())
	}
	if r.fileBox() != view.MarkOpen {
		t.Fatal("an item unsaved and not ticked: the file's box is done")
	}
}
