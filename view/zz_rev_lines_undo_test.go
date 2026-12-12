package view

import (
	"testing"

	"github.com/somefunprojects/kaagaz/text/selection"
)

// One cmd-Z after a line command on a selection taller than the view gives
// back the selection the person had (the promise: one press, one step,
// restored exactly), not a caret.
func TestZZRevLinesTallBlockUndoRestoresSelection(t *testing.T) {
	for _, cmd := range []string{"edit.copyLineUp", "edit.copyLineDown", "edit.moveLineUp", "edit.moveLineDown", "edit.duplicate"} {
		src := lines(300, "l")
		x := lineHarness(t, "", src)
		x.frame()
		tx := x.doc.Buf.Snapshot().Text()
		want := selection.Range{Anchor: tx.LineStart(100), Head: tx.LineStart(220)}
		x.setSel(0, want)
		x.frame()
		x.do(cmd)
		x.frame()
		x.do("edit.undo")
		if x.text() != src {
			t.Errorf("%s: one undo did not give the text back", cmd)
			continue
		}
		if got := x.ed.Selections().Main(); got != want || len(x.ed.Selections().Ranges()) != 1 {
			t.Errorf("%s on a 120-line selection, undone: the selection is %+v (%d ranges), want %+v", cmd, got, len(x.ed.Selections().Ranges()), want)
		}
	}
}
