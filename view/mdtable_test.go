package view

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/selection"
	"github.com/somefunprojects/kaagaz/view/decor"
)

// lines: 0 para, 1 blank, 2 header, 3 delimiter, 4-5 rows, 6 blank, 7 after
const gridSrc = "para\n\n| Area | Decision | Note |\n|---|---|---|\n| Toolkit | Gio's low layers behind our port | 00 |\n| `a|b` | c\\|d |\n\nafter\n"

func gridRig(t *testing.T, src string) *prose1bRig {
	t.Helper()
	r := newProse1bRig(t, src, 600, 800)
	r.settle()
	return r
}

func painted(r *prose1bRig, line int) (PaintedLine, bool) {
	_, pls := r.ed.PaintedRows()
	for _, pl := range pls {
		if pl.Line == line {
			return pl, true
		}
	}
	return PaintedLine{}, false
}

func TestGridShowsUntilCaretEnters(t *testing.T) {
	r := gridRig(t, gridSrc)
	e := r.ed
	for i := 2; i <= 5; i++ {
		if e.gridShown(i) == nil {
			t.Fatalf("line %d: no grid with the caret outside the table", i)
		}
		pl, ok := painted(r, i)
		if !ok || pl.R0 <= pl.R1 || pl.SeenFrom != pl.SeenTo || pl.SeenMore != nil {
			t.Fatalf("line %d drawn as grid but reports whole rows or seen bytes: %+v", i, pl)
		}
	}
	// arrow down from the line above enters the first source line
	e.setSel(0, selection.Caret(e.text.LineStart(1)))
	r.settle()
	r.runCmd("cursor.lineDown", Args{})
	r.settle()
	if p := e.pt(e.rs[0].Head); p.Line != 2 {
		t.Fatalf("down from the line above the table: line %d, want the header (2)", p.Line)
	}
	if e.gridShown(2) != nil || e.gridShown(5) != nil {
		t.Fatal("the caret is in the table: it should show its source")
	}
	if pl, _ := painted(r, 2); pl.R0 > pl.R1 {
		t.Fatal("the source line is not painted whole")
	}
	// leaving flips back
	e.setSel(0, selection.Caret(e.text.LineStart(7)))
	r.settle()
	if e.gridShown(3) == nil {
		t.Fatal("caret left the table: the grid should show again")
	}
	// a jump to a hit inside the table (find's current match) shows the source
	at := strings.Index(gridSrc, "Gio")
	e.Jump(r.host, at, at+3)
	r.settle()
	if e.gridShown(4) != nil {
		t.Fatal("a current find hit inside the table should show its source")
	}
}

func TestGridPressPutsCaretInSource(t *testing.T) {
	r := gridRig(t, gridSrc)
	e := r.ed
	_, pls := e.PaintedRows()
	var row4 PaintedLine
	for _, pl := range pls {
		if pl.Line == 4 {
			row4 = pl
		}
	}
	t4 := e.gridShown(4)
	x := e.contentLeft() + t4.b.boxX[1] + 20 // inside the second column
	firstLine, firstY := pls[0].Line, pls[0].Y
	e.Event(r.host, port.PointerEvent{Kind: port.PointerPress, Pos: port.Point{X: x, Y: row4.Y + 2}, Clicks: 1})
	e.Event(r.host, port.PointerEvent{Kind: port.PointerRelease, Pos: port.Point{X: x, Y: row4.Y + 2}})
	r.settle()
	if want := e.text.LineStart(4) + strings.Index(e.line(4), "Gio"); e.rs[0].Head != want {
		t.Fatalf("press on the second cell of row 4: caret %d, want %d (the cell's text in the source)", e.rs[0].Head, want)
	}
	if e.gridShown(4) != nil {
		t.Fatal("after a press the table should show its source")
	}
	// the view does not jump: the first painted line is where it was
	_, pls = e.PaintedRows()
	if pls[0].Line != firstLine || pls[0].Y != firstY {
		t.Fatalf("view moved on the flip: first line %d at %v, was %d at %v", pls[0].Line, pls[0].Y, firstLine, firstY)
	}
}

// the view's top stays on its byte when a table above it, half off-screen,
// flips between grid and source
func TestGridFlipKeepsScroll(t *testing.T) {
	src := strings.Repeat("filler\n", 30) + strings.Replace(gridSrc, "after\n", strings.Repeat("after\n", 40), 1)
	r := newProse1bRig(t, src, 600, 300)
	r.settle()
	e := r.ed
	// scroll so the view's top is inside the table's long row (line 34)
	for range 200 {
		_, pls := e.PaintedRows()
		if len(pls) > 0 && pls[0].Line >= 34 {
			break
		}
		e.Event(r.host, port.ScrollEvent{Delta: port.Point{Y: 4}, Precise: true})
		r.settle()
	}
	off, dy := e.anchorOff, e.anchor.dy
	e.setSel(0, selection.Caret(e.text.LineStart(38))) // the caret stays below: only the table flips
	e.setSel(0, selection.Caret(e.text.LineStart(34)+3))
	r.settle()
	if e.gridShown(34) != nil {
		t.Fatal("premise: the caret is in the table")
	}
	if e.anchorOff != off || e.anchor.dy != dy {
		t.Fatalf("scroll moved on a flip: anchor %d/%v, was %d/%v", e.anchorOff, e.anchor.dy, off, dy)
	}
}

func TestGridSeveralCaretsAndSelection(t *testing.T) {
	r := gridRig(t, gridSrc)
	e := r.ed
	e.setSel(0, selection.Caret(0), selection.Caret(e.text.LineStart(7)))
	r.settle()
	if e.gridShown(4) == nil {
		t.Fatal("two carets, both outside: the grid should show")
	}
	e.setSel(0, selection.Caret(0), selection.Caret(e.text.LineStart(4)+3))
	r.settle()
	if e.gridShown(4) != nil {
		t.Fatal("one of two carets in the table: the source should show")
	}
	// a selection from above across the table, its head below: the source
	// shows, with the selection drawn on it
	e.setSel(0, selection.Range{Anchor: 2, Head: e.text.LineStart(7) + 2})
	c := r.settle()
	if e.gridShown(4) != nil {
		t.Fatal("a selection across the table: the source should show")
	}
	pl, _ := painted(r, 4)
	drawn := false
	for _, f := range c.fills {
		drawn = drawn || f.col == e.Theme.Tints.Selection && f.r.Min.Y >= pl.Y && f.r.Min.Y < pl.Y+pl.RowH*float32(pl.Rows)
	}
	if !drawn {
		t.Fatal("the selection is not drawn on the table's source")
	}
	r.runCmd("clipboard.copy", Args{})
	if want := gridSrc[2 : e.text.LineStart(7)+2]; r.host.clip != want {
		t.Fatalf("copy %q, want the source bytes", r.host.clip)
	}
}

func TestGridCommentBoxInsideTable(t *testing.T) {
	r := newProse1bRig(t, gridSrc, 600, 800)
	e := r.ed
	at := strings.Index(gridSrc, "Toolkit")
	e.Boxes = func(*buffer.Snapshot, float32) []Box {
		return []Box{{Key: "c1", At: at, Height: 40}}
	}
	r.settle()
	if e.gridShown(4) == nil {
		t.Fatal("premise: grid shown")
	}
	top, bot, line, ok := e.boxSpan("c1")
	if !ok || line != 4 || bot-top != ToUnits(40) {
		t.Fatalf("comment box on a grid line: ok %v line %d", ok, line)
	}
	if r4 := e.heights().Top(5); r4 < bot {
		t.Fatalf("the box overlaps the next line")
	}
}

func TestGridLimitsAndNoTables(t *testing.T) {
	r := gridRig(t, "plain\ntext\n")
	if r.ed.grid.tabs == nil {
		t.Fatal("a text without tables is walked again every frame")
	}
	var b strings.Builder
	b.WriteString("| a | b |\n|---|---|\n")
	for range 300 {
		b.WriteString("| x | y |\n")
	}
	if gridRig(t, b.String()).ed.gridShown(5) != nil {
		t.Fatal("a 300-row table shows a grid")
	}
	r = gridRig(t, gridSrc)
	r.ed.Prose = false
	r.settle()
	if r.ed.gridShown(4) != nil {
		t.Fatal("raw markdown shows a grid")
	}
}

// inline code in a cell follows the code font
func TestGridCodeFontChange(t *testing.T) {
	r := gridRig(t, "| `code` | b |\n|---|---|\n| x | y |\n\nafter\n")
	e := r.ed
	e.setSel(0, selection.Caret(e.text.Len()))
	r.settle()
	th := e.Theme
	th.Code.Family = "JetBrains Mono"
	e.SetTheme(th)
	clear(r.shaper.seen)
	r.settle()
	for _, f := range r.shaper.seen["code"] {
		if f.Family == "JetBrains Mono" {
			return
		}
	}
	t.Fatal("the grid's inline code kept the old code font")
}

// a table with a line that wraps keeps its source and gets a boxed grid,
// with its caption, from the first frame
func TestGridBoxForWideTable(t *testing.T) {
	src := "| Area | Decision |\n|---|---|\n| Toolkit | " + strings.Repeat("words that wrap ", 12) + "|\n\nafter\n"
	r := newProse1bRig(t, src, 600, 800)
	c := r.frame()
	if r.ed.gridShown(2) != nil {
		t.Fatal("a table with a wrapping line should keep its source")
	}
	if len(r.ed.boxes) != 1 || r.ed.boxes[0].Key != "mdgrid:0" {
		t.Fatalf("boxes %v, want the table's grid box on the first frame", r.ed.boxes)
	}
	c = r.settle()
	caption := false
	for _, g := range c.glyphs {
		caption = caption || g.text == "read-only view of the table above"
	}
	if !caption {
		t.Fatal("the box has no caption")
	}
}

// a find hit or a comment on a table's bytes shows its source
func TestGridFindHitAndCommentShowSource(t *testing.T) {
	r := gridRig(t, gridSrc)
	e := r.ed
	at := strings.Index(gridSrc, "Gio")
	e.Decor = func(_ *buffer.Snapshot, from, to int) []decor.Span {
		return []decor.Span{{From: at, To: at + 3, Bg: e.Theme.Tints.Selection}}
	}
	r.settle()
	if e.gridShown(4) != nil {
		t.Fatal("a find hit in the table: the source should show")
	}
	e.Decor = func(_ *buffer.Snapshot, from, to int) []decor.Span {
		return []decor.Span{{From: at, To: at + 3, Tick: decor.TickChange}} // a lane tick only: draws nothing on the text
	}
	r.settle()
	if e.gridShown(4) == nil {
		t.Fatal("a tick-only span should not hide the grid")
	}
	e.Marks = func(_ *buffer.Snapshot, from, to int) []decor.Mark {
		if from <= at && at < to {
			return []decor.Mark{{From: at, To: at + 3}}
		}
		return nil
	}
	r.settle()
	if e.gridShown(4) != nil {
		t.Fatal("a comment in the table: the source should show")
	}
}
