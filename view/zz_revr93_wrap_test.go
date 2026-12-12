package view

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

// R93 attack: wrapped, a long line whose rows run past the bottom of the
// view: bytes on its rows painted whole are seen; a range reaching one
// row below the bottom is not.
func TestZZRevR93WrappedRowsPastBottom(t *testing.T) {
	var b strings.Builder
	for i := range 8 {
		fmt.Fprintf(&b, "line %d\n", i)
	}
	long := strings.Repeat("abcdefgh ", 200)
	b.WriteString(long + "\nafter\n")
	x := newWrapHarness(t, b.String(), 300, 12*21+statusH)
	e := x.ed
	x.frame()
	x.frame()
	ln := 8
	s := e.text.LineStart(ln)
	_, pls := e.PaintedRows()
	var pl *PaintedLine
	for i := range pls {
		if pls[i].Line == ln {
			pl = &pls[i]
		}
	}
	if pl == nil || pl.R0 > pl.R1 {
		t.Fatalf("setup: the long line has no whole row painted: %+v", pls)
	}
	if pl.SeenTo >= len(long) {
		t.Fatalf("setup: the long line was all painted (to %d of %d)", pl.SeenTo, len(long))
	}
	if !e.SeenAsIs(s, s+pl.SeenTo, true) {
		t.Errorf("control: the bytes painted on the line's whole rows [0, %d) are not seen", pl.SeenTo)
	}
	if e.SeenAsIs(s, s+pl.SeenTo+1, true) {
		t.Errorf("one byte past the last whole row painted (byte %d) counts as seen", pl.SeenTo)
	}
	if e.SeenAsIs(s+pl.SeenTo-2, s+len(long), true) {
		t.Error("the tail of the line below the view counts as seen")
	}
}

// R93 attack: wrapped, inside func F, a long line whose first row is at
// the top of the view, under the sticky band: bytes of that row are never
// seen; bytes of its rows below the band are.
func TestZZRevR93WrappedRowUnderBand(t *testing.T) {
	var b strings.Builder
	b.WriteString("package p\n\nfunc F(a int) int {\n")
	for i := range 10 {
		fmt.Fprintf(&b, "\tx%d := %d\n", i, i)
	}
	long := "\t// " + strings.Repeat("wordy ", 120)
	b.WriteString(long + "\n")
	for i := range 40 {
		fmt.Fprintf(&b, "\ty%d := %d\n", i, i)
	}
	b.WriteString("\treturn a\n}\n")
	x := newHarness(t, b.String())
	x.doc.Path = "p.go"
	e := x.ed
	e.Sticky = true
	e.Wrap = true
	frame := func() {
		e.Frame(x.host, port.FrameInfo{Now: time.Now(), Size: port.Point{X: e.textLeft() + 300, Y: testH}, Scale: 2}, &recCanvas{}, fakeShaper{W: testCW})
	}
	frame()
	frame()
	ln := 13
	s := e.text.LineStart(ln)
	e.PutBack(s+len(long)-3, ln)
	frame()
	frame()
	if e.TopLine() != ln || e.stickyLine() < 0 {
		t.Skipf("setup: top line %d, band line %d", e.TopLine(), e.stickyLine())
	}
	if e.SeenAsIs(s, s+4, true) {
		t.Errorf("the first bytes of the row under the sticky band count as seen (band line %d)", e.stickyLine())
	}
	_, pls := e.PaintedRows()
	for _, pl := range pls {
		if pl.Line == ln {
			if pl.SeenFrom == 0 {
				t.Errorf("the painted record says the line was seen from byte 0, under the band (R0 %d)", pl.R0)
			}
			if !e.SeenAsIs(s+pl.SeenFrom, s+pl.SeenFrom+3, true) {
				t.Errorf("control: bytes %d..%d, on a row below the band, are not seen", pl.SeenFrom, pl.SeenFrom+3)
			}
			return
		}
	}
	t.Error("control: the line has no painted record")
}
