package view

// R123: one setting (tabOpts.TabMarks, a pointer every view of ui shares)
// draws every tab or none. Switching it is paint only: the layout, the
// painted rows, every caret position and every hit are the same on and off.

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/selection"
)

// tabMarkOps splits a frame into its tab marks (guides and glyphs) and
// every other op.
func tabMarkOps(th Theme, c *recCanvas) (marks int, rest []any) {
	for _, f := range c.fills {
		if f.c == th.IndentGuide && f.r.Max.X-f.r.Min.X == 1 {
			marks++
			continue
		}
		rest = append(rest, f)
	}
	for _, g := range c.glyphs {
		if g.text == tabGlyph {
			marks++
			continue
		}
		rest = append(rest, g)
	}
	return marks, rest
}

func TestTabMarksLayoutSameOnAndOff(t *testing.T) {
	// a guide, a glyph mid-line, and a line long enough to wrap with tabs
	// on its continuation rows
	text := "\tx := 1\t// one\n    \ty := x\n" + "aaaaaaaaa\tbb\tcc dd ee ff\tgg hh ii\tjj\n"
	x := newWrapHarness(t, text, 56+8+16*8, 400)
	on := false
	x.ed.TabMarks = &on
	type look struct {
		rows   []PaintedLine
		top    int
		carets [][3]float64
		hits   []selection.Range
		ops    []any
		marks  int
	}
	see := func() look {
		var l look
		x.setSel(0, selection.Caret(3))
		c := x.frame()
		l.marks, l.ops = tabMarkOps(x.ed.Theme, c)
		_, rows := x.ed.PaintedRows()
		l.rows = slices.Clone(rows)
		l.top = x.ed.TopLine()
		for off := 0; off <= len(text); off++ {
			x.setSel(0, selection.Caret(off))
			ln, r, cell := x.caret()
			l.carets = append(l.carets, [3]float64{float64(ln), float64(r), cell})
		}
		for _, cell := range []float32{0.5, 2.5, 6.5, 9.5, 12.5} {
			for row := range 2 {
				x.clickRow(2, row, cell)
				x.frame()
				l.hits = append(l.hits, x.ed.sel.Main())
			}
		}
		return l
	}
	if n := x.ed.tree.Line(2).Rows; n < 2 {
		t.Fatalf("line 2 takes %d rows: it must wrap for the test to see a continuation row", n)
	}
	off := see()
	on = true // as ui's toggle does: the value the views point at
	got := see()
	on = false
	again := see()
	if off.marks != 0 || again.marks != 0 {
		t.Errorf("off: %d and %d tab marks drawn, want none", off.marks, again.marks)
	}
	if got.marks < 6 {
		t.Errorf("on: %d tab marks drawn, want one for each of the 6 tabs at least", got.marks)
	}
	for _, v := range []look{got, again} {
		if !reflect.DeepEqual(v.rows, off.rows) {
			t.Errorf("PaintedRows differ on and off:\n%+v\n%+v", v.rows, off.rows)
		}
		if v.top != off.top {
			t.Errorf("top line %d, off %d", v.top, off.top)
		}
		if !slices.Equal(v.carets, off.carets) {
			t.Errorf("caret positions differ on and off:\n%v\n%v", v.carets, off.carets)
		}
		if !slices.Equal(v.hits, off.hits) {
			t.Errorf("hits differ on and off: %v, %v", v.hits, off.hits)
		}
		if !reflect.DeepEqual(v.ops, off.ops) {
			t.Errorf("ops other than tab marks differ on and off (%d, %d)", len(v.ops), len(off.ops))
		}
	}
}

// bandMarks is the x of every tab mark a frame drew in the top row (the
// sticky band when one is pinned): guides as "g", glyphs as "→".
func bandMarks(x *harness, c *recCanvas) []string {
	var out []string
	for _, f := range c.fills {
		if f.c == x.ed.Theme.IndentGuide && f.r.Max.X-f.r.Min.X == 1 && f.r.Min.Y >= 0 && f.r.Max.Y <= x.ed.lineH+0.5 {
			out = append(out, fmt.Sprintf("g%.1f", f.r.Min.X))
		}
	}
	for _, g := range c.glyphs {
		if g.text == tabGlyph && g.origin.Y >= 0 && g.origin.Y <= x.ed.lineH+0.5 {
			out = append(out, fmt.Sprintf("→%.1f", g.origin.X))
		}
	}
	slices.Sort(out)
	return out
}

// The sticky band draws a pinned line's tabs as the line draws them
// unpinned at the top (same marks, same x) when on, and none when off.
func TestTabMarksStickyBand(t *testing.T) {
	var b strings.Builder
	b.WriteString("package p\n\nvar (\n\tcfg = struct {\t// inline tab\n")
	for i := range 30 {
		fmt.Fprintf(&b, "\t\tf%d int\n", i)
	}
	b.WriteString("\t}{}\n)\n")
	x := newSticky(t, b.String())
	on := false
	x.ed.TabMarks = &on
	c := x.top(10, 0)
	x.wantBand(3)
	if m := bandMarks(x, c); len(m) != 0 {
		t.Errorf("off: the band drew tab marks %v", m)
	}
	on = true
	pinned := bandMarks(x, x.top(10, 0))
	x.wantBand(3)
	unpinned := bandMarks(x, x.top(3, 0)) // line 3 the top row, whole: no band
	if len(pinned) != 2 || !slices.Equal(pinned, unpinned) {
		t.Errorf("on: the band drew %v, the line unpinned at the top %v; want the same guide and arrow", pinned, unpinned)
	}
}
