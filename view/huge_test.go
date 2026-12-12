package view

import (
	"math"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// At 5 million lines the document is 105 million px tall, where a float32
// resolves 8 px. Everything painted must still land on exact device pixels
// and every line must be exactly one line height from the next: the view
// paints from distances to the scroll anchor, never from document y.
func TestFiveMillionLinesLandOnDevicePixels(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a 5,000,000-line buffer")
	}
	const n = 5_000_000
	x := newHarness(t, strings.Repeat("ab\n", n))
	onPixel := func(what string, v float32) {
		t.Helper()
		if d := float64(v) * 2; d != math.Round(d) { // the harness draws at scale 2
			t.Errorf("%s at %v logical px: not a device pixel", what, v)
		}
	}
	check := func(what string, wantTop int, wantDy float32) {
		t.Helper()
		c := x.frame()
		if x.ed.TopLine() != wantTop {
			t.Fatalf("%s: top line %d, want %d", what, x.ed.TopLine(), wantTop)
		}
		if got := x.ed.lineTop(wantTop); got != -wantDy {
			t.Errorf("%s: first line's top at %v, want %v", what, got, -wantDy)
		}
		var ys []float32
		for _, g := range c.glyphs {
			if g.text == "ab" {
				ys = append(ys, g.origin.Y)
				onPixel(what+": baseline", g.origin.Y)
			}
		}
		if len(ys) < 10 {
			t.Fatalf("%s: %d text lines drawn", what, len(ys))
		}
		for i := 1; i < len(ys); i++ {
			if ys[i]-ys[i-1] != 21 {
				t.Fatalf("%s: lines %d and %d are %v px apart, want 21", what, i-1, i, ys[i]-ys[i-1])
			}
		}
		for _, f := range c.fills {
			if f.r.Min.X >= 780 { // the scrollbar lane (thumb, caret tick): proportional, not text
				continue
			}
			if f.c == x.ed.Theme.You || f.c == x.ed.Theme.Tints.Selection || f.c == x.ed.Theme.Tints.SelectedRow {
				onPixel(what+": fill top", f.r.Min.Y)
				onPixel(what+": fill bottom", f.r.Max.Y)
			}
		}
	}
	// near the end, at an offset that is not a whole pixel
	x.ed.Event(x.host, port.ScrollEvent{Delta: port.Point{Y: 1e9}})
	x.ed.Event(x.host, port.ScrollEvent{Delta: port.Point{Y: -1000*21 + 7.25}})
	check("scrolled near the end", n-1000, 7.5) // 7.25 snaps to the device pixel at 7.5
	if got, want := x.ed.ScrollY(), float64(n-1000)*21+7.25; got != want {
		t.Errorf("scroll y %v, want %v", got, want)
	}
	// half a logical pixel is exactly one device pixel
	x.ed.Event(x.host, port.ScrollEvent{Delta: port.Point{Y: 0.5}})
	check("half a pixel further", n-1000, 8) // 7.75 snaps to 8
	// a click lands on the line under it, and its caret is drawn there
	x.click(n-995, 1.2, 1, 0)
	if p := x.ed.pt(x.ed.Selections().Main().Head); p.Line != n-995 || p.Col != 1 {
		t.Errorf("click landed on line %d col %d, want line %d col 1", p.Line, p.Col, n-995)
	}
	c := x.frame()
	found := false
	for _, f := range c.fills {
		if f.c == x.ed.Theme.You && f.r.Min.X < 780 {
			found = true
			if want := x.ed.lineTop(n - 995); f.r.Min.Y != want || f.r.Max.Y != want+21 {
				t.Errorf("caret from %v to %v, want the line box %v to %v", f.r.Min.Y, f.r.Max.Y, want, want+21)
			}
		}
	}
	if !found {
		t.Error("caret not drawn")
	}
	// the caret moves through the end of the file and back into view
	x.do("cursor.docEnd")
	x.frame()
	check("caret at the end", x.ed.TopLine(), x.ed.anchor.dy)
	if l := x.ed.pt(x.ed.Selections().Main().Head).Line; l != n || x.ed.TopLine() > l || x.ed.TopLine() < l-20 {
		t.Errorf("caret on line %d, view at line %d", l, x.ed.TopLine())
	}
	// an agent edit far above still leaves the view exactly where it was
	top, y0 := x.ed.TopLine(), x.ed.lineTop(x.ed.TopLine())
	x.ed.AgentReplace(0, 0, "one\ntwo\nthree\n")
	x.frame()
	if x.ed.TopLine() != top+3 || x.ed.lineTop(top+3) != y0 {
		t.Errorf("after an insert at the top: line %d at %v, want line %d at %v", x.ed.TopLine(), x.ed.lineTop(x.ed.TopLine()), top+3, y0)
	}
}
