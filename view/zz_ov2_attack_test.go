package view

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// Reviewer attacks on md-table-oneview (review round 2).

func ov2Press(r *prose1bRig, p port.Point) {
	r.ed.Event(r.host, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1})
}

// A press on a grid cell, a frame (the source now shows), then a 1-px
// jitter before release. A click must stay a caret: with a frame between
// press and drag (every real event loop) the drag reads SOURCE x under the
// grid column x, and sweeps a selection.
func TestZZOv2ClickJitterAfterFrame(t *testing.T) {
	r := gridRig(t, gridSrc)
	e := r.ed
	pl, _ := painted(r, 4)
	t4 := e.gridShown(4)
	if t4 == nil {
		t.Fatal("premise: grid shown on line 4")
	}
	x := e.contentLeft() + t4.b.boxX[1] + 20
	ov2Press(r, port.Point{X: x, Y: pl.Y + 2})
	r.frame() // the source shows now
	e.Event(r.host, port.PointerEvent{Kind: port.PointerDrag, Pos: port.Point{X: x + 1, Y: pl.Y + 2}})
	e.Event(r.host, port.PointerEvent{Kind: port.PointerRelease, Pos: port.Point{X: x + 1, Y: pl.Y + 2}})
	r.settle()
	if s := e.rs[0]; !s.Empty() {
		t.Fatalf("a click with 1 px of jitter selected %q (source x under the grid column)", e.Text()[s.From():s.To()])
	}
}

// Narrowing the pane until one table line wraps flips the grid to source +
// Box; the scroll anchor (a byte below the table... and inside it) stays.
func TestZZOv2WidthFlipKeepsAnchor(t *testing.T) {
	src := strings.Repeat("filler\n", 30) + "| Area | Decision |\n|---|---|\n| Toolkit | Gio's low layers behind our port here |\n| b | c |\n\n" + strings.Repeat("after\n", 40)
	r := newProse1bRig(t, src, 700, 300)
	r.settle()
	e := r.ed
	for range 300 {
		_, pls := e.PaintedRows()
		if len(pls) > 0 && pls[0].Line >= 33 {
			break
		}
		e.Event(r.host, port.ScrollEvent{Delta: port.Point{Y: 4}, Precise: true})
		r.settle()
	}
	if e.gridShown(33) == nil {
		t.Fatal("premise: grid shown at 700")
	}
	off := e.anchorOff
	r.size.X = 330
	r.settle()
	if e.gridShown(33) != nil {
		t.Fatal("premise: at 330 a line wraps, the table shows its source")
	}
	if e.anchorOff != off {
		t.Fatalf("width flip moved the anchor byte %d -> %d", off, e.anchorOff)
	}
}

// Typing in a cell until its line wraps: the table gains a Box under it, but
// the caret's line stays where it was on screen.
func TestZZOv2TypeUntilWrapCaretStays(t *testing.T) {
	r := gridRig(t, gridSrc)
	e := r.ed
	at := strings.Index(gridSrc, "Toolkit") + len("Toolkit")
	e.setSel(0, selection.Caret(at))
	r.settle()
	pl, _ := painted(r, 4)
	y0 := pl.Y
	n := 0
	for range 60 {
		n++
		r.runCmd("edit.insert", Args{Text: " w"})
		r.settle()
		if b := e.gridTabAt(4); b != nil && b.b.boxed {
			break
		}
	}
	if b := e.gridTabAt(4); b == nil || !b.b.boxed {
		t.Fatal("premise: the line wraps and the table is boxed")
	}
	pl, _ = painted(r, 4)
	if pl.Y != y0 {
		t.Fatalf("caret line moved on screen %v -> %v", y0, pl.Y)
	}
	if e.rs[0].Head != at+2*n {
		t.Fatalf("caret %d, want %d", e.rs[0].Head, at+2*n)
	}
}

// An agent edits a cell of a table no caret is in: the grid follows at once.
func TestZZOv2AgentEditInGrid(t *testing.T) {
	r := gridRig(t, gridSrc)
	e := r.ed
	at := strings.Index(gridSrc, "Toolkit")
	snap := r.doc.Buf.Snapshot()
	cs, _ := change.New(snap.Text().Len(), change.Replace{Start: at, End: at + len("Toolkit"), Text: "Agentkit"})
	if _, err := r.doc.Buf.Apply(buffer.Tx{Actor: Agent, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	c := r.settle()
	if e.gridShown(4) == nil {
		t.Fatal("after an agent edit, the grid should still show")
	}
	found := false
	for _, g := range c.glyphs {
		found = found || strings.Contains(g.text, "Agentkit")
	}
	if !found {
		t.Fatal("grid did not draw the agent's new cell text")
	}
}

// Undo of an edit in a cell, made with the caret outside: the caret goes
// back into the table and the source shows.
func TestZZOv2UndoAcrossFlip(t *testing.T) {
	r := gridRig(t, gridSrc)
	e := r.ed
	at := strings.Index(gridSrc, "Toolkit") + len("Toolkit")
	e.setSel(0, selection.Caret(at))
	r.runCmd("edit.insert", Args{Text: "X"})
	e.setSel(0, selection.Caret(e.text.LineStart(7)))
	r.settle()
	if e.gridShown(4) == nil {
		t.Fatal("premise: grid shown")
	}
	r.runCmd("edit.undo", Args{})
	r.settle()
	if e.Text() != gridSrc {
		t.Fatalf("undo text %q", e.Text())
	}
	if e.gridShown(4) != nil {
		t.Fatal("undo put the caret in the table but the grid still shows")
	}
}

// A selection from above into the table (head inside): source shows and the
// selection is drawn on the table lines.
func TestZZOv2SelectionIntoTable(t *testing.T) {
	r := gridRig(t, gridSrc)
	e := r.ed
	e.setSel(0, selection.Range{Anchor: 1, Head: e.text.LineStart(4) + 4})
	c := r.settle()
	if e.gridShown(3) != nil {
		t.Fatal("head in the table: source should show")
	}
	pl, _ := painted(r, 3)
	for _, f := range c.fills {
		if f.col == e.Theme.Tints.Selection && f.r.Min.Y >= pl.Y && f.r.Min.Y < pl.Y+pl.RowH {
			return
		}
	}
	t.Fatal("no selection painted on the delimiter line")
}

// A press on an empty cell lands between its pipes.
func TestZZOv2EmptyCellPress(t *testing.T) {
	src := "| a | b | c |\n|---|---|---|\n| x |  | z |\n\nafter\n"
	r := gridRig(t, src)
	e := r.ed
	e.setSel(0, selection.Caret(e.text.Len()))
	r.settle()
	tb := e.gridShown(2)
	if tb == nil {
		t.Fatal("premise: grid")
	}
	pl, _ := painted(r, 2)
	x := e.contentLeft() + (tb.b.boxX[1]+tb.b.boxX[2])/2
	ov2Press(r, port.Point{X: x, Y: pl.Y + 2})
	e.Event(r.host, port.PointerEvent{Kind: port.PointerRelease, Pos: port.Point{X: x, Y: pl.Y + 2}})
	ls := e.text.LineStart(2)
	h := e.rs[0].Head - ls
	if h <= 4 || h > 7 {
		t.Fatalf("press on the empty cell: caret at col %d of %q, want inside the second cell", h, e.line(2))
	}
}

// A cell with an escaped \| draws its text as one cell, and its row has the
// header's column count; the cell shows the pipe without its backslash
// (t3/table-cells, front 2026-12-11).
func TestZZOv2EscapedPipeOneCell(t *testing.T) {
	src := "| a | b |\n|---|---|\n| c\\|d | e |\n\nafter\n"
	r := gridRig(t, src)
	r.ed.setSel(0, selection.Caret(r.ed.text.Len()))
	r.settle()
	tb := r.ed.gridShown(2)
	if tb == nil {
		t.Fatal("premise: grid")
	}
	if n := len(tb.b.rows[1]); n != 2 {
		t.Fatalf("row has %d cells, want 2", n)
	}
	if got := tb.b.rows[1][0].text; got != "c|d" {
		t.Fatalf("cell text %q", got)
	}
}

// R102: an idle frame over a 250-row narrow table shapes nothing and lays
// out no grid.
func TestZZOv2BigTableIdleFrame(t *testing.T) {
	var b strings.Builder
	b.WriteString("| a | b |\n|---|---|\n")
	for i := range 250 {
		fmt.Fprintf(&b, "| x%d | y |\n", i)
	}
	b.WriteString("\nafter\n")
	r := gridRig(t, b.String())
	e := r.ed
	e.setSel(0, selection.Caret(e.text.Len()))
	r.settle()
	if e.gridShown(5) == nil {
		t.Fatal("premise: 250-row table shows a grid")
	}
	r.settle()
	clear(r.shaper.seen)
	e.grid.shaped = 0
	r.frame()
	for k := range r.shaper.seen {
		if strings.Contains(k, "fps") {
			delete(r.shaper.seen, k) // the perf line
		}
	}
	if e.grid.shaped != 0 || len(r.shaper.seen) != 0 {
		t.Fatalf("idle frame laid out %d grid cells, shaped %v", e.grid.shaped, r.shaper.seen)
	}
	// typing below the table re-lays out none of it
	e.setSel(0, selection.Caret(e.text.Len()))
	r.runCmd("edit.insert", Args{Text: "z"})
	e.grid.shaped = 0
	r.frame()
	if e.grid.shaped != 0 {
		t.Fatalf("an edit outside the table laid out %d grid cells", e.grid.shaped)
	}
}

// Several carets, one entering the table by keys: source shows.
func TestZZOv2SeveralCaretsLineDown(t *testing.T) {
	r := gridRig(t, gridSrc)
	e := r.ed
	e.setSel(0, selection.Caret(e.text.LineStart(1)), selection.Caret(e.text.LineStart(7)))
	r.settle()
	r.runCmd("cursor.lineDown", Args{})
	r.settle()
	if e.gridShown(2) != nil {
		t.Fatal("a caret moved into the header: source should show")
	}
}
