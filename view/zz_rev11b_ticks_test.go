package view

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// laneFills are the fills of colour col in the lane of a w px wide view.
func zzRev11bLane(c *recCanvas, w, lane float32, col port.Color) []port.Rect {
	var out []port.Rect
	for _, f := range c.fills {
		if f.r.Min.X >= w-lane && f.c == col {
			out = append(out, f.r)
		}
	}
	return out
}

// With soft wrap on, the caret's tick marks the top of the caret's LINE,
// not of the caret's row. In a file whose bulk is one long wrapped line
// (a minified file, a long log line, a long paragraph in a doc), the caret
// at the end of that line is in view near the bottom of the file, the
// thumb sits at the bottom of the lane, and the caret's tick sits at the
// very top: the lane says the caret is far above the view while the
// caret is on screen. Cause: scrollTicks uses hs.Top(line), view/scrollbar.go:94.
func TestZZRev11bCaretTickOnWrappedLineIsAtLineTop(t *testing.T) {
	long := strings.Repeat("word ", 4000) // ~20000 bytes: hundreds of rows at 400 px
	x := newWrapHarness(t, long+"\nend\n", 400, 20*21+statusH)
	at := len(long) // the end of the long line
	x.ed.SelectRange(x.host, at, at)
	c := x.frame()
	e := x.ed
	if !e.sel.Main().Empty() {
		t.Fatal("no caret")
	}
	lane := e.Theme.Space.Lane
	pills := zzRev11bLane(c, x.w, lane, e.Theme.Tints.Pill)
	if len(pills) == 0 {
		t.Fatal("no thumb drawn")
	}
	thumb := pills[0]
	for _, r := range pills {
		thumb.Min.Y, thumb.Max.Y = min(thumb.Min.Y, r.Min.Y), max(thumb.Max.Y, r.Max.Y)
	}
	ticks := zzRev11bLane(c, x.w, lane, e.Theme.You)
	if len(ticks) == 0 {
		t.Fatal("no caret tick drawn")
	}
	tick := ticks[len(ticks)-1]
	// the caret is in view, so its tick lies on (or right beside) the thumb
	if tick.Max.Y < thumb.Min.Y-lane || tick.Min.Y > thumb.Max.Y+lane {
		t.Errorf("caret in view, thumb at y %v-%v, but the caret's tick at y %v-%v: the lane says the caret is elsewhere",
			thumb.Min.Y, thumb.Max.Y, tick.Min.Y, tick.Max.Y)
	}
}
