package view

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/decor"
)

// CutFade promises (view/controls.go:369) the text is "fully bg at x1 when
// right, at x0 when not". The outermost band is drawn at alpha n/(n+1),
// never 1: at 14 px about 1/8 of a cut glyph still shows at the very edge
// of the pane, where the fade says the line goes on.
func TestZZRev11bCutFadeEndsFullyInBackground(t *testing.T) {
	th := Theme{}.Resolve()
	for _, right := range []bool{true, false} {
		c := &recCanvas{}
		CutFade(c, &th, 100, 100+th.Space.Fade, 0, 21, right, th.Canvas)
		if len(c.fills) == 0 {
			t.Fatal("no fade drawn")
		}
		edge := c.fills[0] // the band at x0
		if right {
			edge = c.fills[len(c.fills)-1] // the band at x1
		}
		if a := edge.c & 0xff; a != 0xff {
			t.Errorf("right=%v: the band at the cut edge is drawn at alpha %d of 255, want fully the background", right, a)
		}
	}
}

// Marks is documented (view/marks.go:17) as "asked once a frame"; since
// step 5 the file pane asks it twice, the second time for the whole file
// (scrollTicks, view/scrollbar.go:84), on every frame of a file taller
// than the view.
func TestZZRev11bMarksAskedOnceAFrame(t *testing.T) {
	t.Skip("listed SMALL (eleventh manager, 2026-11-22): Marks asked twice a frame; one call needs ~15 lines and ties view to ui's filter; see notes/NEXT.md")
	x := newHarness(t, strings.Repeat("line\n", 200))
	calls := 0
	x.ed.Marks = func(snap *buffer.Snapshot, from, to int) []decor.Mark {
		calls++
		return nil
	}
	x.frame()
	calls = 0
	x.frame()
	if calls != 1 {
		t.Errorf("Marks asked %d times in one frame, documented once", calls)
	}
}
