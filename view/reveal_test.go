package view

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
)

// One reveal rule for every jump (tf-reveal; view/DECISIONS.md). These try
// to make each promise false: a jump's target off screen ends wholly in
// view and in the middle (as near as the file's ends allow); one already
// wholly on screen scrolls nothing; a jump before the layout lands by the
// layout painted; a person's scroll before the frame wins.

func jumpText(n int, f func(i int) string) (string, []int) {
	var b strings.Builder
	offs := make([]int, n)
	for i := range n {
		offs[i] = b.Len()
		b.WriteString(f(i))
		if i < n-1 {
			b.WriteByte('\n')
		}
	}
	return b.String(), offs
}

func plainLine(i int) string { return fmt.Sprintf("line %d", i+1) }

// landed checks the row of off after a jump: wholly in view; centred
// unless the view was not to move (stay) or the file's top clamps it.
func landed(t *testing.T, ed *Editor, what string, off int, stay bool, before float64) {
	t.Helper()
	top, bot, H, ok := ed.RowInView(off)
	if !ok {
		t.Fatalf("%s: no frame", what)
	}
	if top < -0.5 || bot > H+0.5 {
		t.Fatalf("%s: target row at %.1f..%.1f of a view %.1f high: not wholly in view", what, top, bot, H)
	}
	y := ed.ScrollY()
	if stay {
		if y != before {
			t.Fatalf("%s: target was wholly in view, but the view scrolled %.1f -> %.1f", what, before, y)
		}
		return
	}
	mid := (top + bot) / 2
	if d := math.Abs(float64(mid - H/2)); d > float64(bot-top)/2+0.5 {
		if y == 0 && mid < H/2 {
			return // the file's top: as near the middle as it allows
		}
		t.Fatalf("%s: target row's middle at %.1f, the view's at %.1f (scroll %.1f -> %.1f): not centred", what, mid, H/2, before, y)
	}
}

func jumpTo(t *testing.T, x *harness, what string, off int, stay bool) {
	t.Helper()
	before := x.ed.ScrollY()
	x.ed.Jump(x.host, off, off)
	x.frame()
	if h := x.ed.Selections().Main().Head; h != off {
		t.Fatalf("%s: caret at %d, jumped to %d", what, h, off)
	}
	landed(t, x.ed, what, off, stay, before)
}

func TestJumpRuleEachCase(t *testing.T) {
	text, offs := jumpText(1000, plainLine)
	x := newHarness(t, text)
	jumpTo(t, x, "on screen (line 5)", offs[4], true)
	jumpTo(t, x, "off screen below (line 500)", offs[499], false)
	jumpTo(t, x, "on screen after a jump (line 503)", offs[502], true)
	jumpTo(t, x, "off screen above (line 100)", offs[99], false)
	jumpTo(t, x, "line 1", offs[0], false)
	if x.ed.ScrollY() != 0 {
		t.Fatalf("line 1: scroll %.1f, want 0", x.ed.ScrollY())
	}
	jumpTo(t, x, "last line", offs[999], false)
	jumpTo(t, x, "line 1 from the end", offs[0], false)
}

// A row cut by the bottom edge counts as off screen: the jump brings it
// wholly into view, in the middle. So does one cut by the top.
func TestJumpRuleRowCutByAnEdge(t *testing.T) {
	text, offs := jumpText(200, plainLine)
	x := newHarness(t, text)
	x.ed.placeAnchor(offs[50], 10) // line 51 at the top, 10 px of it above the view
	x.frame()
	top, bot, vh, _ := x.ed.RowInView(offs[70])
	if top >= vh || bot <= vh {
		t.Fatalf("setup: line 71 at %.1f..%.1f, view %.1f: not cut by the bottom edge", top, bot, vh)
	}
	jumpTo(t, x, "row cut by the bottom edge", offs[70], false)
	x.ed.placeAnchor(offs[50], 10)
	x.frame()
	if top, _, _, _ := x.ed.RowInView(offs[50]); top >= 0 {
		t.Fatalf("setup: line 51 at %.1f, not cut by the top edge", top)
	}
	jumpTo(t, x, "row cut by the top edge", offs[50], false)
}

func TestJumpRuleShortFile(t *testing.T) {
	text, offs := jumpText(5, plainLine)
	x := newHarness(t, text)
	for i := range offs {
		jumpTo(t, x, fmt.Sprintf("short file, line %d", i+1), offs[i], true)
	}
}

// Find next through matches: those on one screen scroll nothing; the one
// off it is centred; back to one on that screen, nothing.
func TestJumpRuleFindNextRepeatedly(t *testing.T) {
	text, offs := jumpText(1000, func(i int) string {
		if i == 2 || i == 6 || i == 12 || i == 400 || i == 405 {
			return "x := match here"
		}
		return plainLine(i)
	})
	x := newHarness(t, text)
	for _, l := range []int{2, 6, 12} {
		before := x.ed.ScrollY()
		x.ed.Jump(x.host, offs[l]+5, offs[l]+10)
		x.frame()
		landed(t, x.ed, fmt.Sprintf("match on line %d", l+1), offs[l]+5, true, before)
	}
	before := x.ed.ScrollY()
	x.ed.Jump(x.host, offs[400]+5, offs[400]+10)
	x.frame()
	landed(t, x.ed, "match on line 401", offs[400]+5, false, before)
	before = x.ed.ScrollY()
	x.ed.Jump(x.host, offs[405]+5, offs[405]+10)
	x.frame()
	landed(t, x.ed, "match on line 406", offs[405]+5, true, before)
}

// Long lines wrapped at a narrow width: the middle is the middle of the
// rows painted, a target in the middle of a wrapped line included.
func TestJumpRuleWrappedNarrow(t *testing.T) {
	text, offs := jumpText(600, func(i int) string {
		return strings.Repeat(fmt.Sprintf("w%d ", i), 5+i%40)
	})
	x := newWrapHarness(t, text, 160, 300)
	for _, c := range []struct {
		line, col int
	}{{300, 40}, {20, 0}, {599, 60}, {0, 10}, {450, 100}} {
		off := offs[c.line] + min(c.col, len(strings.Repeat(fmt.Sprintf("w%d ", c.line), 5+c.line%40))-1)
		before := x.ed.ScrollY()
		top, bot, H, _ := x.ed.RowInView(off)
		stay := top >= 0 && bot <= H
		x.ed.Jump(x.host, off, off)
		x.frame()
		landed(t, x.ed, fmt.Sprintf("wrapped line %d col %d", c.line+1, c.col), off, stay, before)
		x.check(fmt.Sprintf("after the jump to line %d", c.line+1))
	}
}

// A file of 200,000 lines, jump to the end and back.
func TestJumpRuleHugeFile(t *testing.T) {
	loadbudget.Watch(t)
	text, offs := jumpText(200_000, plainLine)
	x := newHarness(t, text)
	t0 := time.Now()
	jumpTo(t, x, "line 200000", offs[199_999], false)
	jumpTo(t, x, "line 100000", offs[99_999], false)
	jumpTo(t, x, "line 1", offs[0], false)
	if d := time.Since(t0); d > loadbudget.Budget(2*time.Second) {
		t.Fatalf("three jumps in a 200,000-line file took %v", d)
	}
}

// Non-ASCII text, wrapped: clusters, wide and combining characters.
func TestJumpRuleNonASCII(t *testing.T) {
	text, offs := jumpText(400, func(i int) string {
		return strings.Repeat("héllo wörld 日本語 é 🎉 ", 1+i%4)
	})
	x := newWrapHarness(t, text, 200, 300)
	off := offs[250] + len("héllo wörld 日本語")
	jumpTo(t, x.harness, "non-ASCII line 251", off, false)
	x.check("non-ASCII jump")
}

// A jump into a file not laid out yet (no frame, soft wrap on): the first
// frame centres it by the rows it paints.
func newUnframed(t *testing.T, text string, wrap bool) *harness {
	x := &harness{t: t, host: &nopHost{}, now: time.Unix(1_700_000_000, 0)}
	x.doc = NewDocument(text, buffer.Options{Now: func() time.Time { return x.now }})
	x.ed = NewEditor(x.doc, port.FontSpec{Family: "Mono", Size: 14})
	x.ed.Wrap = wrap
	return x
}

func TestJumpRuleBeforeTheFirstFrame(t *testing.T) {
	text, offs := jumpText(800, func(i int) string {
		return strings.Repeat(fmt.Sprintf("long%d ", i), 30+i%50)
	})
	x := newUnframed(t, text, true)
	off := offs[500] + 40
	x.ed.Jump(x.host, off, off)
	x.frame()
	landed(t, x.ed, "jump before the first frame, wrapped", off, false, 0)
	x.frame()
	landed(t, x.ed, "second frame", off, true, x.ed.ScrollY())
}

// The person scrolls after a jump, before the frame that would show it:
// his scroll wins. Before the first frame too.
func TestJumpRulePersonScrollWins(t *testing.T) {
	text, offs := jumpText(1000, plainLine)
	x := newUnframed(t, text, true)
	x.ed.Jump(x.host, offs[600], offs[600])
	x.ed.Event(x.host, port.ScrollEvent{Delta: port.Point{Y: 63}})
	x.frame()
	if y := x.ed.ScrollY(); math.Abs(y-63) > 0.5 {
		t.Fatalf("before the first frame: jump, then a wheel of 63 px; scroll %.1f, want 63 (his scroll)", y)
	}
	if h := x.ed.Selections().Main().Head; h != offs[600] {
		t.Fatalf("the caret left the place jumped to: %d", h)
	}

	y := newHarness(t, text)
	y.ed.Jump(y.host, offs[700], offs[700])
	y.ed.Event(y.host, port.ScrollEvent{Delta: port.Point{Y: 42}})
	y.frame()
	if s := y.ed.ScrollY(); math.Abs(s-42) > 0.5 {
		t.Fatalf("laid out: jump, then a wheel of 42 px before the frame; scroll %.1f, want 42", s)
	}
	// the next jump is honoured again
	jumpTo(t, y, "the next jump", offs[300], false)
}

// The agent inserts lines above the target between the jump and the frame:
// the caret goes with its text, and the frame centres it where it is now.
func TestJumpRuleAgentEditAboveBeforeFrame(t *testing.T) {
	text, offs := jumpText(1000, plainLine)
	x := newHarness(t, text)
	x.ed.Jump(x.host, offs[500], offs[500])
	ins := strings.Repeat("agent line\n", 120)
	z2Agent(t, x, 0, 0, ins)
	x.frame()
	want := offs[500] + len(ins)
	if h := x.ed.Selections().Main().Head; h != want {
		t.Fatalf("caret at %d after the agent's insert, want %d", h, want)
	}
	landed(t, x.ed, "after an agent edit above", want, false, 0)
}

// RevealOffset (find while typing) follows the same rule; the caret stays.
func TestJumpRuleRevealOffset(t *testing.T) {
	text, offs := jumpText(1000, plainLine)
	x := newHarness(t, text)
	before := x.ed.ScrollY()
	x.ed.RevealOffset(x.host, offs[8])
	x.frame()
	landed(t, x.ed, "reveal on screen", offs[8], true, before)
	x.ed.RevealOffset(x.host, offs[700])
	x.frame()
	landed(t, x.ed, "reveal off screen", offs[700], false, before)
	if h := x.ed.Selections().Main().Head; h != 0 {
		t.Fatalf("RevealOffset moved the caret to %d", h)
	}
}

// Not a jump: arrows past the bottom scroll as little as the keys do, and
// a SelectRange (a click's caret) on a row cut by the edge is not centred.
func TestJumpRuleOrdinaryMovesStayMinimal(t *testing.T) {
	text, offs := jumpText(1000, plainLine)
	x := newHarness(t, text)
	for range 25 {
		x.do("cursor.lineDown")
	}
	x.frame()
	top, bot, H, _ := x.ed.RowInView(x.ed.Selections().Main().Head)
	if bot > H+0.5 || top < -0.5 {
		t.Fatalf("arrows: caret row %.1f..%.1f out of a view %.1f", top, bot, H)
	}
	if mid := (top + bot) / 2; math.Abs(float64(mid-H/2)) < float64(bot-top) {
		t.Fatalf("arrows down past the bottom centred the caret (%.1f of %.1f): arrows are not a jump", mid, H)
	}
	x.ed.placeAnchor(offs[50], 10)
	x.frame()
	before := x.ed.ScrollY()
	x.ed.SelectRange(x.host, offs[70], offs[70])
	x.frame()
	top, bot, H, _ = x.ed.RowInView(offs[70])
	if bot > H+0.5 {
		t.Fatalf("SelectRange: row cut by the edge left cut")
	}
	if mid := (top + bot) / 2; math.Abs(float64(mid-H/2)) < float64(bot-top) {
		t.Fatalf("SelectRange (a click) centred its row: scroll %.1f -> %.1f", before, x.ed.ScrollY())
	}
}

// A range taller than the view: the caret's row (its end) is the target,
// centred (JumpClip); a whole-line range (to at the next line's start) is
// centred as one line.
func TestJumpRuleRanges(t *testing.T) {
	text, offs := jumpText(1000, plainLine)
	x := newHarness(t, text)
	x.ed.Jump(x.host, offs[300], offs[600])
	x.frame()
	landed(t, x.ed, "a range taller than the view: its caret", offs[600], false, 0)
	if top, _, _, _ := x.ed.RowInView(offs[300]); top >= 0 {
		t.Fatalf("a range taller than the view: its start at %.1f, in view: no scroll was needed?", top)
	}
	x.ed.Jump(x.host, offs[800], offs[801])
	x.frame()
	top, bot, H, _ := x.ed.RowInView(offs[800])
	if mid := (top + bot) / 2; math.Abs(float64(mid-H/2)) > float64(bot-top)/2+0.5 {
		t.Fatalf("whole line 801: middle at %.1f, view's %.1f", mid, H/2)
	}
}

// A diagonal trackpad swipe after a jump, before its frame: it moved the
// view up or down, so his scroll wins; a purely sideways one does not take
// the jump back (zz_revrev). Through the List too.
func TestJumpRuleDiagonalWheel(t *testing.T) {
	text, offs := jumpText(1000, func(i int) string { return strings.Repeat("y", 200) + plainLine(i) })
	x := newHarness(t, text)
	x.ed.Jump(x.host, offs[700], offs[700])
	x.ed.Event(x.host, port.ScrollEvent{Delta: port.Point{X: 30, Y: 42}})
	x.frame()
	if s := x.ed.ScrollY(); math.Abs(s-42) > 0.5 {
		t.Fatalf("jump, then a diagonal swipe (30, 42) before the frame: scroll %.1f, want 42 (his)", s)
	}
}
