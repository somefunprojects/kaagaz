package giosurface

// Review 3, long lines, real shaper: the caret x of a long line against the
// layout of the whole line.
//
// The written promise (view/DECISIONS.md, "Review 2" C):
//
//	"Caret x against the whole line, stated tolerance: equal to shaping the
//	whole line within 0.75 px [...] for a caret whose text to the left is
//	plain ASCII, or was laid out, or is at most 32 KB of other text"

import (
	"math/rand"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/rivo/uniseg"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// zzr3Compare lays line out in the editor (a long line: by pieces) and
// whole, as a short line is laid out (view.ShapeCache.LayoutPlain), and
// compares the caret x of sampled grapheme boundaries of the first limit
// bytes.
func zzr3Compare(t *testing.T, line string, limit int) (bad, total int, worst float32, worstAt int) {
	t.Helper()
	o, ed := newOff(t, line+"\n")
	o.Frame(time.Now())
	charW := o.r.ShapeLine("0", []port.FontRun{{Len: 1, Font: testFont}}).Width
	whole := view.NewShapeCache().LayoutPlain(o.r, line, testFont, float32(ed.TabWidth)*charW)
	ed.SetSelection(0, 0)
	g0, _ := ed.CaretGeom()
	g := uniseg.NewGraphemes(line[:limit])
	runes := 0
	r := rand.New(rand.NewSource(1))
	for g.Next() {
		a, b := g.Positions()
		if r.Intn(9) == 0 {
			ed.SetSelection(runes, runes)
			cg, _ := ed.CaretGeom()
			got, want := cg.X-g0.X, whole.CaretX(a)
			d := got - want
			if d < 0 {
				d = -d
			}
			total++
			if d > 0.75 {
				bad++
			}
			if d > worst {
				worst, worstAt = d, a
			}
		}
		runes += utf8.RuneCountInString(line[a:b])
	}
	return
}

// A run of flags is not Arabic, not a tab, not a ligature of a proportional
// font: nothing declares it degraded. An arithmetic cut (view/cuts.go:436-441,
// "failing any, the first character boundary") falls between the two
// regional indicators of a flag when an odd number of them stands before
// it in the run. The halves are shaped apart: two boxed letters are drawn
// where the flag was (scratch: view-review3/long/r3-flags-at-first-cut.png),
// and every caret right of the first cut, all of it laid out, is half a
// flag (10.5 px) from where shaping the whole line puts it.
func TestZZReview3LongFlagRunCaretX(t *testing.T) {
	line := "🇳x" + strings.Repeat("🇳🇱", 1500)
	bad, total, worst, at := zzr3Compare(t, line, len(line))
	if bad > 0 {
		t.Errorf("flags: %d of %d sampled caret stops are more than 0.75 px from where the whole line's layout puts them; worst %.2f px at column %d", bad, total, worst, at)
	}
}
