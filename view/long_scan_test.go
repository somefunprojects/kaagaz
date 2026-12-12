package view

import (
	"fmt"
	"math"
	"math/rand"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

// Review 3, finding 3.

// A line scanned by several goroutines has the cuts and the counts one scan
// from its start gives, whatever the number of goroutines and wherever the
// stretches meet.
func TestScanLineInStretchesEqualsOneScan(t *testing.T) {
	size := 5 << 20
	if testing.Short() {
		size = 2<<20 + 12345
	}
	kinds := map[string]func(r *rand.Rand, n int) string{}
	for _, name := range []string{"prose", "one word repeated", "no blanks", "CJK", "every kind of cluster", "blanks and marks", "Devanagari without blanks"} {
		kinds[name] = longTexts[name]
	}
	kinds["flags in runs"] = clusterTexts["flags in runs"]
	kinds["joiners and conjuncts"] = clusterTexts["joiners and conjuncts"]
	for name, mk := range kinds {
		r := rand.New(rand.NewSource(11))
		x := newHarness(t, "first\n"+strings.ReplaceAll(mk(r, size), "\n", " ")+"\nlast\n")
		e := x.ed
		ls := e.text.LineStart(1)
		n := e.text.LineEnd(1) - ls
		want, wantEnd := scanLine(e.text, ls, n, e.est(), 1)
		for _, workers := range []int{2, 3, 5} {
			got, gotEnd := scanLine(e.text, ls, n, e.est(), workers)
			what := fmt.Sprintf("%s, %d goroutines", name, workers)
			if len(got) != len(want) {
				t.Fatalf("%s: %d cuts, one scan finds %d", what, len(got), len(want))
			}
			same := func(a, b cutMark) bool {
				return a.pos == b.pos && a.cols == b.cols && a.odd == b.odd && math.Abs(a.est-b.est) <= 1e-6*(1+math.Abs(b.est))
			}
			for i := range got {
				if !same(got[i], want[i]) {
					t.Fatalf("%s: cut %d is %+v, one scan has %+v", what, i, got[i], want[i])
				}
			}
			if !same(gotEnd, wantEnd) {
				t.Fatalf("%s: the line counts %+v, one scan counts %+v", what, gotEnd, wantEnd)
			}
		}
	}
}

// The per-line caches do not grow with the lines that were looked at.
func TestLineCachesAreBounded(t *testing.T) {
	var sb strings.Builder
	long := strings.Repeat("lorem ipsum dolor sit amet 0123456789 ", 5000/38)
	for i := 0; i < 3000; i++ {
		if i%10 == 0 {
			sb.WriteString(long)
		}
		fmt.Fprintf(&sb, "line %d\n", i)
	}
	x := newHarness(t, sb.String())
	e := x.ed
	for e.sel.Main().Head < e.text.Len()-10 {
		x.do("cursor.pageDown")
		x.frame()
		if len(e.lines) > maxLineTexts || len(e.long) > maxLongLines {
			t.Fatalf("%d line texts and %d long-line layouts are kept; the bounds are %d and %d", len(e.lines), len(e.long), maxLineTexts, maxLongLines)
		}
	}
	// and the ones in view are among those kept: a frame builds none again
	x.frame()
	before := e.scanned
	x.frame()
	if e.scanned != before {
		t.Errorf("an idle frame read %d bytes of long lines again", e.scanned-before)
	}
	if e.rebuilds != 0 || e.unsettled != 0 {
		t.Errorf("rebuilds %d, unsettled frames %d", e.rebuilds, e.unsettled)
	}
}

// A screen that shows more long lines than the bound keeps the layouts of
// all of them: none is scanned again from one frame to the next.
func TestMoreLongLinesInViewThanTheBound(t *testing.T) {
	long := strings.Repeat("lorem ipsum dolor sit amet 0123456789 ", 5000/38)
	x := newHarness(t, strings.Repeat(long+"\n", 400))
	e := x.ed
	e.Wrap = false
	tall := func() {
		e.Frame(x.host, port.FrameInfo{Now: time.Now(), Size: port.Point{X: testW, Y: 21 * 150}, Scale: 2}, &recCanvas{}, fakeShaper{W: testCW})
	}
	for i := 0; i < 3; i++ {
		tall()
		x.do("cursor.pageDown")
	}
	tall()
	if len(e.long) <= maxLongLines {
		t.Fatalf("%d long-line layouts kept with more than a hundred long lines in view", len(e.long))
	}
	before := e.scanned
	tall()
	if e.scanned != before {
		t.Errorf("an idle frame read %d bytes of long lines again", e.scanned-before)
	}
	// and when the screen is small again, the bound holds from the next line looked at on
	x.do("cursor.docEnd")
	x.frame()
	x.do("cursor.docStart")
	x.frame()
	if len(e.long) > maxLongLines+20 {
		t.Errorf("%d long-line layouts kept after a small frame elsewhere; the bound is %d and the lines in view", len(e.long), maxLongLines)
	}
}
