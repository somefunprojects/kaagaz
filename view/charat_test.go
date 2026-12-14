package view

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
)

// ligShaper is fakeShaper with "->" shaped as one ligature cluster two
// cells wide.
type ligShaper struct{ fakeShaper }

func (s ligShaper) ShapeLine(text string, runs []port.FontRun) *port.ShapedLine {
	l := s.fakeShaper.ShapeLine(text, runs)
	for i := 0; i+1 < len(l.Clusters); i++ {
		c := l.Clusters[i]
		if text[c.Byte:c.Byte+c.Len] == "-" && text[l.Clusters[i+1].Byte] == '>' {
			l.Clusters[i].Len, l.Clusters[i].Adv = 2, c.Adv+l.Clusters[i+1].Adv
			l.Clusters = append(l.Clusters[:i+1], l.Clusters[i+2:]...)
		}
	}
	return l
}

// charAtRig is an editor framed at w×h with shaper sh.
func charAtRig(t *testing.T, text string, w float32, wrap bool, sh port.Shaper) *harness {
	t.Helper()
	x := &harness{t: t, host: &nopHost{}} // a fresh editor: its shapes are sh's
	x.doc = NewDocument(text, buffer.Options{})
	x.ed = NewEditor(x.doc, port.FontSpec{Family: "Mono", Size: 14})
	x.ed.Wrap = wrap
	for range 2 {
		x.ed.Frame(x.host, port.FrameInfo{Now: time.Now(), Size: port.Point{X: w, Y: testH}, Scale: 2}, &recCanvas{}, sh)
	}
	return x
}

// charPt is the view point frac of a cell into the cluster at byte off (its
// row, as a caret before it shows), at the row's vertical middle.
func (x *harness) charPt(off int, frac float32) port.Point {
	line, row, cx := x.ed.caretPos(off)
	m := x.ed.lineMetrics(line)
	return port.Point{X: x.ed.viewXLine(line, cx) + frac*testCW, Y: x.ed.rowTop(line, row) + m.rowH/2}
}

func wantChar(t *testing.T, x *harness, p port.Point, from, to int) {
	t.Helper()
	a, b, ok := x.ed.CharAt(p)
	if !ok || a != from || b != to {
		t.Fatalf("CharAt(%v) = [%d, %d) %v, want [%d, %d) (%q)", p, a, b, ok, from, to, x.ed.text.Slice(from, to).String())
	}
}

func wantNoChar(t *testing.T, x *harness, p port.Point, where string) {
	t.Helper()
	if a, b, ok := x.ed.CharAt(p); ok {
		t.Fatalf("%s: CharAt(%v) = [%d, %d) %q, want no character", where, p, a, b, x.ed.text.Slice(a, b).String())
	}
}

// CharAt answers the character whose glyph box holds the point, both halves
// of it, and nothing where no glyph is; it moves nothing.
func TestCharAtGlyphBoxes(t *testing.T) {
	const src = "ab\t日x->y\n\nlast\n"
	x := charAtRig(t, src, testW, false, ligShaper{fakeShaper{W: testCW}})
	sel := x.ed.Selections().Main()
	for _, c := range []struct {
		name     string
		off      int
		frac     float32
		from, to int
	}{
		{"left half", 1, 0.2, 1, 2},
		{"right half of the last character before a tab", 1, 0.9, 1, 2},
		{"a tab's cell, well into it", 2, 1.5, 2, 3},
		{"a wide cluster's right half", 3, 1.8, 3, 6},
		{"a ligature's second cell", strings.Index(src, "->"), 1.5, strings.Index(src, "->"), strings.Index(src, "->") + 2},
		{"the line's last character, right half", strings.Index(src, "y"), 0.9, strings.Index(src, "y"), strings.Index(src, "y") + 1},
	} {
		t.Run(c.name, func(t *testing.T) { wantChar(t, x, x.charPt(c.off, c.frac), c.from, c.to) })
	}
	y := strings.Index(src, "y")
	wantNoChar(t, x, x.charPt(y, 1.01), "just right of the line's end")
	wantNoChar(t, x, x.charPt(y, 40), "far right of the line's end")
	wantNoChar(t, x, x.charPt(strings.Index(src, "\n\n")+1, 0.5), "an empty line")
	wantNoChar(t, x, port.Point{X: x.ed.contentLeft() - 2, Y: x.charPt(0, 0).Y}, "left of the text")
	wantNoChar(t, x, port.Point{X: x.charPt(0, 0.5).X, Y: -1}, "above the first row")
	last := strings.Index(src, "last")
	below := x.charPt(last, 0.5)
	below.Y += 3 * x.ed.lineH
	wantNoChar(t, x, below, "below the last row")
	// exactly on the boundary between two rows: the lower row's
	top := port.Point{X: x.charPt(last, 0.5).X, Y: x.ed.lineTop(2)}
	wantChar(t, x, top, last, last+1)
	top.Y -= 0.5
	wantNoChar(t, x, top, "just above the boundary (the empty line)")
	if x.ed.Selections().Main() != sel {
		t.Fatal("CharAt moved the caret")
	}
	before := newHarness(t, src)
	before.ed.shaper = nil
	if _, _, ok := before.ed.CharAt(port.Point{X: 50, Y: 5}); ok {
		t.Fatal("CharAt before a layout")
	}
}

// Soft wrap: the blank right of an upper row's end and a continuation row's
// indent are no character; the last character of an upper row, both halves,
// is; with wrap off the same line's characters answer as one row.
func TestCharAtWrappedRows(t *testing.T) {
	src := "\t\tfoo + " + strings.Repeat("w", 70) + "\n"
	x := charAtRig(t, src, 400, true, fakeShaper{W: testCW})
	l := x.ed.ln(0)
	if l.rows() < 2 {
		t.Fatalf("premise: one row (wrapW %v)", x.ed.wrapW)
	}
	r0, r1 := l.row(0), l.row(1)
	lastOn0 := r0.c1() - 1
	for _, f := range []float32{0.1, 0.9} {
		_, _, cx := x.ed.caretPos(lastOn0)
		p := port.Point{X: x.ed.viewXLine(0, cx) + f*testCW, Y: x.ed.rowTop(0, 0) + x.ed.lineH/2}
		wantChar(t, x, p, lastOn0, lastOn0+1)
	}
	right := port.Point{X: x.ed.viewXLine(0, r0.caretX(r0.c1())) + 2*testCW, Y: x.ed.rowTop(0, 0) + x.ed.lineH/2}
	wantNoChar(t, x, right, "right of the upper row's end")
	first1 := x.charPt(r1.c0(), 0.5)
	wantChar(t, x, first1, r1.c0(), r1.c0()+1)
	if x.ed.viewXLine(0, r1.caretX(r1.c0())) <= x.ed.contentLeft()+testCW {
		t.Fatal("premise: the continuation row is not indented")
	}
	indent := port.Point{X: x.ed.contentLeft() + testCW/2, Y: first1.Y}
	wantNoChar(t, x, indent, "the continuation row's indent")

	x.ed.Wrap = false
	for range 2 {
		x.ed.Frame(x.host, port.FrameInfo{Now: time.Now(), Size: port.Point{X: 400, Y: testH}, Scale: 2}, &recCanvas{}, fakeShaper{W: testCW})
	}
	foo := strings.Index(src, "foo")
	wantChar(t, x, x.charPt(foo+2, 0.9), foo+2, foo+3)
	wantChar(t, x, x.charPt(1, 0.5), 1, 2) // the second tab
}

// The fold count right of a folded line is no character; the rows under
// the fold answer the lines painted there.
func TestCharAtFold(t *testing.T) {
	x := newSticky(t, stickySrc())
	x.goTo(x.ed.text.LineStart(lnF))
	x.frame()
	if !x.ed.Fold() {
		t.Fatal("Fold did nothing")
	}
	x.frame()
	end := x.ed.text.LineEnd(lnF)
	_, _, cx := x.ed.caretPos(end)
	y := x.ed.lineTop(lnF) + x.ed.lineH/2
	for _, dx := range []float32{testCW / 2, 3 * testCW, 8 * testCW} {
		wantNoChar(t, x, port.Point{X: x.ed.viewXLine(lnF, cx) + dx, Y: y}, "right of the folded line (its count)")
	}
	for k := float32(1); k <= 3; k++ { // the rows under the fold: the lines painted there
		under := port.Point{X: x.ed.contentLeft() + testCW/2, Y: y + k*x.ed.lineH}
		off, _ := x.ed.OffsetAt(under)
		ln := x.ed.pt(off).Line
		from, _, ok := x.ed.CharAt(under)
		if empty := x.ed.text.LineStart(ln) == x.ed.text.LineEnd(ln); ln <= lnF+1 || ok == empty || ok && x.ed.pt(from).Line != ln {
			t.Fatalf("row %v under the fold: caret line %d, CharAt [%d) ok %v", k, ln, from, ok)
		}
	}
}
