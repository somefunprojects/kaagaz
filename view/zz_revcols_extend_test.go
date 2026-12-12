package view

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

// Review of tf-cols (rev-tf-cols): attacks on what makes a jump's
// selection "his" (setSel clears hostSel) and on the reveal geometry.

// viewCols is how many fake cells the text area shows across.
func viewCols(e *Editor) int { return int(float64(e.size.X-e.textLeft()) / testCW) }

// everyByteSeenOnce reports, frame by frame, the columns painted: the
// test keeps the union of [scrollX, scrollX+textW] over the frames it ran.
type colsSeen struct{ lo, hi float64 }

func (c *colsSeen) add(e *Editor) {
	w := float64(e.size.X - e.textLeft())
	if c.hi == 0 && c.lo == 0 {
		c.lo, c.hi = e.scrollX, e.scrollX+w
		return
	}
	c.lo, c.hi = min(c.lo, e.scrollX), max(c.hi, e.scrollX+w)
}

// BIG: a jump to a range wider than the view shows its start; one
// shift-right makes the selection his (setSel clears hostSel), and cmd-K
// then quotes hundreds of columns that were never on the screen.
func TestZZRevColsShiftExtendWideJump(t *testing.T) {
	text, at := tfLong("beta")
	x := newHarness(t, text)
	e := x.ed
	x.frame()
	w := 3 * viewCols(e) // three screens wide
	e.Jump(x.host, at, at+w)
	x.frame()
	if e.SeenAsIs(at, at+w, true) {
		t.Fatal("setup: the wide jump counts as seen at once")
	}
	w0 := float64(e.size.X - e.textLeft())
	frames := [][2]float64{{e.scrollX, e.scrollX + w0}}
	x.key(port.KeyRight, port.ModShift)
	x.frame()
	frames = append(frames, [2]float64{e.scrollX, e.scrollX + w0})
	a, b := e.Selection()
	from, to := min(a, b), max(a, b)
	_, _, mid := e.caretPos(at + w/2)
	for _, f := range frames {
		if mid >= f[0] && mid <= f[1] {
			t.Skipf("the middle was painted after all (%v)", frames)
		}
	}
	seen := colsSeen{frames[0][0], frames[1][1]}
	if e.SeenAsIs(from, to, true) {
		t.Errorf("after one shift-right the wide jump selection counts as seen (hostSel %v): cmd-K would quote columns %v..%v never painted (painted %v..%v)",
			e.HostSel(), from, to, seen.lo, seen.hi)
	}
}

// Same with shift-End from a jump's caret far left of a long line: not a
// finding by itself (his own selection, R84), kept as a contrast: the
// difference above is that the unseen text was put there by the jump.

// SMALL/BIG: undo restores a jump's wide selection as his.
func TestZZRevColsUndoRestoresWideJumpAsHis(t *testing.T) {
	text, at := tfLong("beta")
	x := newHarness(t, text)
	e := x.ed
	x.frame()
	w := 3 * viewCols(e)
	e.Jump(x.host, at, at+w)
	x.frame()
	x.pause(5 * time.Second)
	x.typ("z") // typed over a selection he never saw whole
	x.frame()
	x.pause(5 * time.Second)
	x.do("edit.undo")
	x.frame()
	a, b := e.Selection()
	from, to := min(a, b), max(a, b)
	if to-from != w {
		t.Skipf("undo restored %d..%d, not the selection", from, to)
	}
	if e.SeenAsIs(from, to, true) {
		t.Errorf("undo restored the jump's %d-column selection as his: cmd-K quotes it though it was never all on the screen (scrollX %v, view %d cols)", w, e.scrollX, viewCols(e))
	}
}

// BIG (R60a loop): a jump selection over two lines whose parts each fit
// the view but whose union across does not (from far right on line one to
// a line start). SelectionFits says it fits, so the key says "press
// again", and no frame ever paints it whole.
func TestZZRevColsMultiLineUnionTooWide(t *testing.T) {
	x := newHarness(t, "")
	e := x.ed
	cols := viewCols(e)
	line0 := strings.Repeat("a", 2*cols)
	text := line0 + "\n" + strings.Repeat("b", 2*cols) + "\nlast\n"
	x = newHarness(t, text)
	e = x.ed
	x.frame()
	from := 2*cols - 10 // ten columns before line one's end
	to := len(line0) + 1 + 10
	e.Jump(x.host, from, to)
	for range 4 { // press again, and again
		x.frame()
		if e.SeenAsIs(from, to, true) {
			return
		}
		e.UncoverCaret(x.host)
	}
	if e.SelectionFits(from, to) {
		t.Errorf("never painted whole in 4 frames (scrollX %v), yet SelectionFits says it fits: the key says \"press again\" forever (R60a)", e.scrollX)
	}
}

// BIG/SMALL: a backward jump (head before anchor) that fits the view is not
// shown whole: the reveal measures mainX-fromX, 0 when the head is the
// start, so only the start is revealed and the anchor end can stay off the
// right side.
func TestZZRevColsBackwardJumpFits(t *testing.T) {
	text := strings.Repeat("c", 400) + "\nnext\n"
	x := newHarness(t, text)
	e := x.ed
	x.frame()
	cols := viewCols(e)
	head := cols - 20
	anchor := head + 40 // 40 columns, the view is ~95
	e.Jump(x.host, anchor, head)
	x.frame()
	x.frame()
	if !e.SeenAsIs(head, anchor, true) {
		t.Errorf("a backward jump of 40 columns in a %d-column view is not shown whole (scrollX %v): the key refuses, press again loops", cols, e.scrollX)
	}
}

// HELD check: a host's selection that fits, revealed only at its caret
// (its start off the left side), becomes seen once the person scrolls
// sideways to see all of it.
func TestZZRevColsHostSelScrolledIntoViewBySide(t *testing.T) {
	text := strings.Repeat("d", 400) + "\nnext\n"
	x := newHarness(t, text)
	e := x.ed
	x.frame()
	cols := viewCols(e)
	to := 3 * cols
	from := to - (cols - 2)
	e.SelectRange(x.host, from, to)
	e.HostSelected()
	x.frame()
	if e.SeenAsIs(from, to, true) {
		t.Skipf("seen at once (scrollX %v)", e.scrollX)
	}
	for range 40 {
		e.Event(x.host, port.ScrollEvent{Delta: port.Point{X: -4}})
		x.frame()
		if e.SeenAsIs(from, to, true) {
			return
		}
	}
	t.Errorf("scrolled sideways across, never counted as seen (scrollX %v)", e.scrollX)
}
