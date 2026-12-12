package view

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/port"
)

var samples = []string{
	"", "a", "hello world", "\tfunc main() {", "a\tb\t\tc", "héllo wörld", "日本語 text",
	"x := \"str\" // comment", "é combining", "👍🏽 emoji",
}

// Invariant: hit-test at a caret's x returns that caret position.
func TestHitTestCaretRoundTrip(t *testing.T) {
	sh := fakeShaper{W: 8}
	for _, s := range samples {
		l := sh.ShapeLine(s, nil)
		stops := []int{0}
		for _, c := range l.Clusters {
			stops = append(stops, int(c.Byte+c.Len))
		}
		for _, b := range stops {
			x := CaretX(l.Clusters, l.Width, b)
			if got := HitTest(l.Clusters, x, len(s)); got != b {
				t.Errorf("%q: HitTest(CaretX(%d)=%v) = %d", s, b, x, got)
			}
		}
	}
}

// Same invariant on a hand-built bidi line: LTR "ab", RTL "CD" (shown DC), LTR "e".
func TestHitTestBidi(t *testing.T) {
	cl := []port.Cluster{
		{Byte: 0, Len: 1, X: 0, Adv: 10},
		{Byte: 1, Len: 1, X: 10, Adv: 10},
		{Byte: 2, Len: 1, X: 30, Adv: 10, RTL: true}, // C drawn on the right
		{Byte: 3, Len: 1, X: 20, Adv: 10, RTL: true}, // D drawn on the left
		{Byte: 4, Len: 1, X: 40, Adv: 10},
	}
	for b := 0; b <= 4; b++ { // 5 is the trailing edge
		x := CaretX(cl, 50, b)
		if got := HitTest(cl, x+0.01, 5); got != b && b != 2 && b != 4 {
			t.Errorf("bidi b=%d x=%v got %d", b, x, got)
		}
	}
	// clicks in the left half of D (visual x 20..25) are AFTER D in logical order
	if got := HitTest(cl, 21, 5); got != 4 {
		t.Errorf("left half of RTL D: got %d want 4", got)
	}
	if got := HitTest(cl, 29, 5); got != 3 {
		t.Errorf("right half of RTL D: got %d want 3", got)
	}
}

func TestHitTestBeyondEnds(t *testing.T) {
	l := fakeShaper{W: 8}.ShapeLine("abc", nil)
	if got := HitTest(l.Clusters, -50, 3); got != 0 {
		t.Errorf("left of line: %d", got)
	}
	if got := HitTest(l.Clusters, 500, 3); got != 3 {
		t.Errorf("right of line: %d", got)
	}
	if got := HitTest(l.Clusters, 11, 3); got != 1 { // left half of 'b'
		t.Errorf("left half: %d", got)
	}
	if got := HitTest(l.Clusters, 13, 3); got != 2 { // right half of 'b'
		t.Errorf("right half: %d", got)
	}
}

// Tabs are clusters that reach the next tab stop measured in px, so columns
// line up whatever the widths of the glyphs before them.
func TestTabStops(t *testing.T) {
	sh := fakeShaper{W: 8}
	c := NewShapeCache()
	f := port.FontSpec{Size: 14}
	xOf := func(s string, col int) float32 { return c.Layout(sh, s, f, 32).CaretX(col) }
	for _, tc := range []struct {
		s    string
		col  int
		want float32
	}{
		{"a\tb", 2, 32}, {"\tb", 1, 32}, {"\t\tb", 2, 64}, {"abcd\tb", 5, 64}, {"abc\tb", 4, 32},
		{"日本\t|", 7, 64}, // two wide glyphs fill 32 px exactly: the tab goes a full stop
		{"日\t|", 4, 32}, {"a\tb\tc", 4, 64},
	} {
		if got := xOf(tc.s, tc.col); got != tc.want {
			t.Errorf("%q col %d at x=%v, want %v", tc.s, tc.col, got, tc.want)
		}
	}
	for _, s := range samples {
		l := c.Layout(sh, s, f, 32)
		next := 0
		for _, cl := range l.Clusters {
			if int(cl.Byte) != next {
				t.Fatalf("%q: clusters do not tile: %+v", s, l.Clusters)
			}
			next = int(cl.Byte + cl.Len)
			if got := l.Hit(l.CaretX(int(cl.Byte)) + 0.1); got != int(cl.Byte) {
				t.Errorf("%q: Hit(CaretX(%d)) = %d", s, cl.Byte, got)
			}
		}
		if next != len(s) {
			t.Fatalf("%q: clusters end at %d", s, next)
		}
		// a click in the right half of a tab lands after it
		for _, cl := range l.Clusters {
			if s[cl.Byte] == '\t' {
				if got := l.Hit(cl.X + cl.Adv*0.75); got != int(cl.Byte)+1 {
					t.Errorf("%q: click late in tab at %d gave %d", s, cl.Byte, got)
				}
			}
		}
	}
}

func TestSplitSegments(t *testing.T) {
	long := strings.Repeat("the quick brown fox jumps over the lazy dog ", 100)
	noSpace := strings.Repeat("x", 3000)
	cjk := strings.Repeat("日本語", 1000)
	for _, s := range []string{"", "a", "\t", "a\tb\t", long, noSpace, cjk, long + "\t" + noSpace} {
		segs := splitSegments(s, nil)
		next := 0
		for _, sg := range segs {
			if sg.from != next || sg.to <= sg.from {
				t.Fatalf("segments do not tile %q...: %+v", s[:min(len(s), 10)], sg)
			}
			next = sg.to
			if sg.to-sg.from > segMax+4 {
				t.Errorf("segment of %d bytes", sg.to-sg.from)
			}
			if !utf8.ValidString(s[sg.from:sg.to]) {
				t.Errorf("segment cuts a rune")
			}
		}
		if next != len(s) {
			t.Fatalf("segments end at %d of %d", next, len(s))
		}
	}
	// an edit in the middle leaves the text of all but a couple of segments alone
	texts := func(s string) map[string]int {
		m := map[string]int{}
		for _, sg := range splitSegments(s, nil) {
			m[s[sg.from:sg.to]]++
		}
		return m
	}
	varied := ""
	for i := 0; len(varied) < 5000; i++ {
		varied += fmt.Sprintf("word%d and%d ", i, i*7)
	}
	before := texts(varied)
	after := texts(varied[:2500] + "Z" + varied[2500:])
	changed := 0
	for k := range after {
		if before[k] == 0 {
			changed++
		}
	}
	if changed > 2 {
		t.Errorf("one inserted byte changed %d of %d segments", changed, len(after))
	}
}

// countShaper counts the bytes it is asked to shape.
type countShaper struct {
	fakeShaper
	bytes *int
}

func (c countShaper) ShapeLine(s string, r []port.FontRun) *port.ShapedLine {
	*c.bytes += len(s)
	return c.fakeShaper.ShapeLine(s, r)
}

func TestViewportMaths(t *testing.T) {
	h := Uniform{N: 1000, H: 20}
	f, l := VisibleRange(h, 105, 400, 0)
	if f != 5 || l != 25 {
		t.Errorf("visible %d..%d", f, l)
	}
	f, l = VisibleRange(h, 0, 400, 40)
	if f != 0 || l != 22 {
		t.Errorf("overscan %d..%d", f, l)
	}
	if ClampScroll(h, -5) != 0 || ClampScroll(h, 1e9) != MaxScroll(h) {
		t.Error("clamp")
	}
	if y := Reveal(h, 0, 400, 50, 60); y != 50*20+20+60-400 {
		t.Errorf("reveal down %v", y)
	}
	if y := Reveal(h, 2000, 400, 50, 60); y != 50*20-60 {
		t.Errorf("reveal up %v", y)
	}
	if y := Reveal(h, 900, 400, 50, 60); y != 900 {
		t.Errorf("reveal noop %v", y)
	}
	// millions of lines: O(1) maths, no overflow surprises at float32 precision
	big := Uniform{N: 5_000_000, H: 20}
	if l := big.LineAt(big.Top(4_999_999)); l != 4_999_999 {
		t.Errorf("big LineAt = %d", l)
	}
}

func TestShapeCacheGenerations(t *testing.T) {
	c := NewShapeCache()
	sh := fakeShaper{W: 8}
	f := port.FontSpec{Size: 14}
	c.Get(sh, "a", f)
	c.EndFrame()
	c.Get(sh, "a", f) // used again: survives
	if c.Misses != 0 {
		t.Error("expected hit from previous generation")
	}
	c.EndFrame()
	c.EndFrame() // unused for a whole frame: dropped
	c.Get(sh, "a", f)
	if c.Misses != 1 {
		t.Error("expected eviction after an unused frame")
	}
}
