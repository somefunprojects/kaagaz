package mbuf

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// TestZZRev2R110ListSelectedDeleteUndoHighlighted: in a multibuffer excerpt,
// select a word, Backspace, one cmd-Z: the restored word (which gets its
// selection back) shows the undo highlight, not only the selection colour,
// and the highlight sits on exactly the restored bytes.
func TestZZRev2R110ListSelectedDeleteUndoHighlighted(t *testing.T) {
	v := windowUndoView(t, 20)
	id := v.item("f1")
	v.l.FocusItem(v.sf, id)
	v.frame()
	at := v.d.docs["f1"].Buf.Snapshot().Text().LineStart(2) // "f1 line 3"
	ed := v.l.EditorOf(id)
	ed.SelectRange(v.sf, at+3, at+7) // "line"
	v.frame()
	v.sf.Send(port.Stroke{Key: port.KeyBackspace})
	v.frame()
	if strings.Contains(v.sf.Dump(), "f1 line 3") {
		t.Fatalf("setup: word not deleted:\n%s", v.sf.Dump())
	}
	v.sf.Send(key(false))
	v.frame()
	if !strings.Contains(v.text("f1"), "f1 line 3\n") {
		t.Fatal("one press did not undo")
	}
	g := v.sf.Grid()
	r := rowOf(g, "f1 line 3")
	if r < 0 {
		t.Fatalf("restored line not on screen:\n%s", v.sf.Dump())
	}
	hl := v.l.Theme.Tints.UndoTarget
	var got string
	for c := 0; c < g.Cols; c++ {
		if g.At(r, c).BG == hl {
			got += g.At(r, c).Text
		}
	}
	if got != "line" {
		t.Fatalf("restored word highlight %q, want \"line\" (selection restored over it?):\n%s", got, v.sf.Dump())
	}
}
