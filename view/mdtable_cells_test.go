package view

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/selection"
	"github.com/somefunprojects/kaagaz/view/mdstyle"
)

// In both grid forms a cell shows inline code without its backticks and an
// escaped pipe as a pipe (the markup the inline parser marks is dropped);
// the source keeps every byte.

func cellsOf(t *testing.T, b *gridBox, row int) []string {
	t.Helper()
	if b == nil || row >= len(b.rows) {
		t.Fatalf("no grid row %d", row)
	}
	var out []string
	for _, cl := range b.rows[row] {
		out = append(out, cl.text)
	}
	return out
}

// noBacktickDrawn: no glyphs at or below y (the grid's) hold a backtick.
// overRig is a prose rig at 600 x 800 with the caret at the text's end,
// settled.
func overRig(t *testing.T, src string) *prose1bRig {
	t.Helper()
	r := newProse1bRig(t, src, 600, 800)
	r.ed.setSel(0, selection.Caret(r.ed.text.Len()))
	r.settle()
	return r
}

func noBacktickDrawn(t *testing.T, c *colorCanvas, y float32) {
	t.Helper()
	for _, g := range c.glyphs {
		if g.origin.Y >= y && strings.Contains(g.text[g.from:g.to], "`") {
			t.Fatalf("the grid drew markup %q", g.text)
		}
	}
}

func TestGridCellsDropMarkup(t *testing.T) {
	src := "| `a` and `bb` | `x\\|y` |\n|---|---|\n| c\\|d | e\\\\ and **f** |\n\nafter\n"
	r := gridRig(t, src)
	e := r.ed
	e.setSel(0, selection.Caret(e.text.Len()))
	c := r.settle()
	t0 := e.gridShown(0)
	if t0 == nil {
		t.Fatal("premise: the grid shows in place")
	}
	if got, want := cellsOf(t, t0.b, 0), []string{"a and bb", "x|y"}; strings.Join(got, "¦") != strings.Join(want, "¦") {
		t.Fatalf("header cells %q, want %q", got, want)
	}
	if got, want := cellsOf(t, t0.b, 1), []string{"c|d", "e\\ and f"}; strings.Join(got, "¦") != strings.Join(want, "¦") {
		t.Fatalf("row cells %q, want %q", got, want)
	}
	if cl := t0.b.rows[0][1]; len(cl.ll.Runs) == 0 || cl.ll.Runs[0].Style != StyleCode {
		t.Fatal("an escaped pipe in code: the cell is not code")
	}
	noBacktickDrawn(t, c, 0) // the whole table is the grid
	// the source is untouched
	if e.line(0) != "| `a` and `bb` | `x\\|y` |" {
		t.Fatalf("source changed: %q", e.line(0))
	}
	// spans of a stripped cell are contiguous and cover its text
	for _, row := range t0.b.rows {
		for _, cl := range row {
			at := 0
			for _, run := range cl.ll.Runs {
				if run.Base+run.From != at {
					t.Fatalf("cell %q: runs leave a gap at %d", cl.text, at)
				}
				at = run.Base + run.To
			}
			if at != len(cl.text) {
				t.Fatalf("cell %q: runs end at %d", cl.text, at)
			}
		}
	}
}

// gridText on its own: offsets of two code spans, a link, and an escaped
// pipe in code.
func TestGridTextSpans(t *testing.T) {
	src := "| `ab` x `c` | [l](http://u) | `p\\|q` |\n|---|---|---|\n| 1 | 2 | 3 |\n"
	r := gridRig(t, src)
	e := r.ed
	s := e.line(0)
	cs := gridCells(s, 3)
	type want struct {
		text  string
		spans []mdstyle.Span
	}
	for c, w := range []want{
		{"ab x c", []mdstyle.Span{{From: 0, To: 2, Style: mdstyle.Code}, {From: 2, To: 5, Face: mdstyle.Bold}, {From: 5, To: 6, Style: mdstyle.Code}}},
		{"l", []mdstyle.Span{{From: 0, To: 1, Style: mdstyle.Link, Face: mdstyle.Bold}}},
		{"p|q", []mdstyle.Span{{From: 0, To: 3, Style: mdstyle.Code}}},
	} {
		text, spans := e.gridText(0, s, cs[c][1], cs[c][2], true, true)
		if text != w.text {
			t.Fatalf("cell %d: %q, want %q", c, text, w.text)
		}
		if len(spans) != len(w.spans) {
			t.Fatalf("cell %d spans %+v, want %+v", c, spans, w.spans)
		}
		for k := range spans {
			if spans[k] != w.spans[k] {
				t.Fatalf("cell %d spans %+v, want %+v", c, spans, w.spans)
			}
		}
	}
}

// The boxed form (a line that wraps) drops the same markup.
func TestGridBoxCellsDropMarkup(t *testing.T) {
	// eight columns of short words: its grid is taller than its lines, so a box
	src := "| `k` |" + strings.Repeat(" h |", 7) + "\n" + strings.Repeat("|---", 8) + "|\n| `a\\|b` |" +
		strings.Repeat(" one two three four five six |", 7) + "\n\nafter\n"
	r := newProse1bRig(t, src, 600, 800)
	r.ed.setSel(0, selection.Caret(r.ed.text.Len()))
	c := r.settle()
	b := gridOf(r, 0)
	if b == nil || !b.boxed {
		t.Fatal("premise: boxed grid")
	}
	if got := cellsOf(t, b, 0)[0]; got != "k" {
		t.Fatalf("boxed header cell %q, want k", got)
	}
	if got := cellsOf(t, b, 1)[0]; got != "a|b" {
		t.Fatalf("boxed cell %q, want a|b", got)
	}
	y := float32(-1)
	for _, g := range c.glyphs {
		if g.text == "read-only view of the table above" {
			y = g.origin.Y
		}
	}
	if y < 0 {
		t.Fatal("premise: the box's caption is drawn")
	}
	noBacktickDrawn(t, c, y)
}

// A press on a cell whose text starts with a code span puts the caret at the
// cell's text in the source (the backtick), as before.
func TestGridPressOnStrippedCell(t *testing.T) {
	src := "para\n\n| A | B |\n|---|---|\n| x | `code` y |\n\nafter\n"
	r := gridRig(t, src)
	e := r.ed
	tb := e.gridShown(4)
	if tb == nil {
		t.Fatal("premise: grid shown")
	}
	pl, _ := painted(r, 4)
	x := e.contentLeft() + tb.b.boxX[1] + 6
	e.Event(r.host, port.PointerEvent{Kind: port.PointerPress, Pos: port.Point{X: x, Y: pl.Y + 2}, Clicks: 1})
	e.Event(r.host, port.PointerEvent{Kind: port.PointerRelease, Pos: port.Point{X: x, Y: pl.Y + 2}})
	r.settle()
	if want := e.text.LineStart(4) + strings.Index(e.line(4), "`code"); e.rs[0].Head != want {
		t.Fatalf("caret %d, want %d (the cell's first byte in the source)", e.rs[0].Head, want)
	}
}
