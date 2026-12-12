package mbuf

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// windowUndoView is a multibuffer over f0..f2 (excerpts of lines 3..5),
// the person's edit "AAA " typed in f1's excerpt and on the screen.
func windowUndoView(t *testing.T, rows int) *revView {
	t.Helper()
	texts := map[string]string{}
	var es []Entry
	var files []string
	for i := range 3 {
		f := fmt.Sprintf("f%d", i)
		var b strings.Builder
		for j := 1; j <= 40; j++ {
			fmt.Fprintf(&b, "%s line %d\n", f, j)
		}
		texts[f], files = b.String(), append(files, f)
		es = append(es, code("c"+f, f, 2, 4))
	}
	v := &revView{t: t, d: newDisk(texts), now: time.Unix(1_000_000, 0), files: files}
	v.m = New(v.d)
	t.Cleanup(v.m.Close)
	v.m.Set(es)
	v.l = view.NewList(v.m, font)
	t.Cleanup(v.l.Close)
	v.l.ViewUndo = true
	v.sf = textsurface.New(v.l, textsurface.Options{Cols: 80, Rows: rows})
	v.sf.Send(port.FocusEvent{Focused: true})
	v.m.Rebuild()
	v.frame()
	v.frame()
	v.typeAt("f1", 3, "AAA ")
	if !strings.Contains(v.sf.Dump(), "AAA f1") {
		t.Fatalf("setup: the edit is not on the screen:\n%s", v.sf.Dump())
	}
	return v
}

// R110: in a multibuffer List, cmd-Z undoes on the first press (even when
// the target excerpt is off-screen or folded), scrolls to it, highlights what
// changed, and clears the highlight on the next non-undo event.
func TestR110ListOnePressUndoScrollsAndHighlights(t *testing.T) {
	v := windowUndoView(t, 20)
	v.l.FocusItem(v.sf, v.item("f0"))
	v.frame()
	v.sf.Send(key(false))
	v.frame()
	if strings.Contains(v.text("f1"), "AAA ") {
		t.Fatal("first cmd-Z did not undo AAA in f1")
	}
	if v.l.UndoPending() {
		t.Fatal("R110: UndoPending must be false")
	}
	if id, _ := v.l.Focused(); id != v.item("f1") {
		t.Fatalf("focus did not move to f1 (got %v, want %v)", id, v.item("f1"))
	}
	// First cmd-shift-Z redoes immediately and highlights the restored "AAA ".
	v.sf.Send(key(true))
	v.frame()
	if !strings.Contains(v.text("f1"), "AAA ") {
		t.Fatal("first cmd-shift-Z did not redo AAA in f1")
	}
	hl := v.l.Theme.Tints.UndoTarget
	g := v.sf.Grid()
	r := rowOf(g, "AAA f1")
	if r < 0 {
		t.Fatalf("redo did not show AAA f1:\n%s", v.sf.Dump())
	}
	found := false
	for col := 0; col < g.Cols; col++ {
		if g.At(r, col).BG == hl {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("redone text 'AAA ' was not highlighted:\n%s", v.sf.Dump())
	}
	// Next non-undo event clears the highlight.
	v.sf.Send(port.Stroke{Key: port.KeyRight})
	v.frame()
	g = v.sf.Grid()
	for row := 0; row < g.Rows; row++ {
		for col := 0; col < g.Cols; col++ {
			if g.At(row, col).BG == hl {
				t.Fatalf("arrow key did not clear post-undo highlight:\n%s", v.sf.Dump())
			}
		}
	}
}

// R110: folding an excerpt that holds the newest edit still lets cmd-Z unfold
// and undo it on the first press.
func TestR110ListOnePressUndoUnfoldsFoldedExcerpt(t *testing.T) {
	v, h0, c1 := newFoldedUndoView(t)
	v.typeAt("f0", 2, "AAA ")
	if !v.m.FoldHead(h0) {
		t.Fatal("setup: FoldHead failed")
	}
	v.l.FocusItem(v.sf, c1)
	v.frame()
	if !v.m.Folded("cf0") {
		t.Fatal("setup: cf0 not folded")
	}
	v.sf.Send(key(false))
	v.frame()
	if v.m.Folded("cf0") {
		t.Fatal("first cmd-Z did not unfold f0")
	}
	if strings.Contains(v.text("f0"), "AAA ") {
		t.Fatal("first cmd-Z did not undo AAA in folded f0")
	}
}
