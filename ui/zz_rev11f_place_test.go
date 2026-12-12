package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

// rev11fCanvas records where each string was painted, in the window.
type rev11fCanvas struct {
	testCanvas
	at    port.Affine
	stack []port.Affine
	ink   []rev11fInk
}

type rev11fInk struct {
	text string
	p    port.Point
}

func (c *rev11fCanvas) PushClip(r port.Rect) {
	c.stack = append(c.stack, c.at)
	c.testCanvas.PushClip(r)
}

func (c *rev11fCanvas) PushTransform(a port.Affine) {
	c.stack = append(c.stack, c.at)
	c.at = c.at.Mul(a)
	c.testCanvas.PushTransform(a)
}

func (c *rev11fCanvas) Pop() {
	c.at, c.stack = c.stack[len(c.stack)-1], c.stack[:len(c.stack)-1]
	c.testCanvas.Pop()
}

func (c *rev11fCanvas) Glyphs(l *port.ShapedLine, from, to int, p port.Point, _ port.Color) {
	a := c.at
	c.ink = append(c.ink, rev11fInk{l.Text[from:to], port.Point{X: a.A*p.X + a.B*p.Y + a.C, Y: a.D*p.X + a.E*p.Y + a.F}})
}

// rev11fTitleY is the baseline at which a frame painted item i's title in
// the review pane.
func rev11fTitleY(r *foldRig, i int) (float32, bool) {
	r.t.Helper()
	snap, title := r.w.ReviewComposite(), ""
	for _, c := range snap.Item(headIndex(snap, r.head(i))).Head.Cells {
		if c.Role != view.CellMark && c.Text != "" {
			title = c.Text
			break
		}
	}
	c := &rev11fCanvas{at: port.Affine{A: 1, E: 1}}
	r.w.Frame(r.s.h, port.FrameInfo{Now: time.Now(), Size: r.s.size, Scale: 2}, c, testShaper{W: 8})
	in := r.w.reviewRect()
	var rowY float32
	var rowText strings.Builder
	haveRow := false
	for _, k := range c.ink {
		if k.p.X < in.Min.X || k.p.Y < in.Min.Y || k.p.Y >= in.Max.Y {
			continue
		}
		if k.text == title {
			return k.p.Y, true
		}
		if !haveRow || k.p.Y != rowY {
			if haveRow && strings.Contains(rowText.String(), title) {
				return rowY, true
			}
			rowY = k.p.Y
			rowText.Reset()
			haveRow = true
		}
		rowText.WriteString(k.text)
	}
	if haveRow && strings.Contains(rowText.String(), title) {
		return rowY, true
	}
	return 0, false
}

func rev11fPointerOn(r *foldRig, i int) {
	r.t.Helper()
	rc, ok := r.w.ReviewList().ItemRect(r.head(i))
	if !ok {
		r.t.Fatalf("premise: head %d is not on screen", i)
	}
	r.w.Event(r.s.h, port.PointerEvent{Kind: port.PointerMove, Pos: reviewPoint(r.w, port.Point{X: 60, Y: rc.Min.Y + 2})})
	r.frames()
}

// BIG. With the caret on the head it landed on, a key changes that item's
// fold and the pointer rests below: the head, and all above it, jumps. The
// hold knows the caret's item and not the head the caret is on.
func TestZZRev11fHeadWithTheCaretMovesWhenThePointerRestsBelow(t *testing.T) {
	land := func(t *testing.T) *foldRig {
		r := threeItems(t, -1)
		r.caret(1, false)
		ids := r.w.ReviewComposite().Texts(r.content(0))
		r.w.ReviewList().ScrollToItem(ids[len(ids)-1])
		r.frames()
		r.s.driver().Press("ctrl-alt-E")
		r.frames()
		r.want(1, reviewdoc.Reviewed, true)
		return r
	}
	still := func(t *testing.T, r *foldRig, act func()) {
		t.Helper()
		rev11fPointerOn(r, 2)
		y, ok := rev11fTitleY(r, 1)
		if !ok {
			t.Fatal("premise: the head is not painted")
		}
		act()
		r.frames()
		if got, ok := rev11fTitleY(r, 1); !ok || got != y {
			t.Fatalf("the head the caret is on moved from %v to %v (painted %v)", y, got, ok)
		}
	}
	t.Run("cmd-E takes the mark back", func(t *testing.T) {
		r := land(t)
		still(t, r, func() { r.s.driver().Press("ctrl-alt-E") })
		r.want(1, reviewdoc.Unreviewed, false)
	})
	t.Run("cmd-E marks it again", func(t *testing.T) {
		r := land(t)
		r.s.driver().Press("ctrl-alt-E")
		r.frames()
		still(t, r, func() { r.s.driver().Press("ctrl-alt-E") })
		r.want(1, reviewdoc.Reviewed, true)
	})
	t.Run("cmd-R folds it", func(t *testing.T) {
		r := land(t)
		r.w.Run(r.s.h, CmdFoldItem) // opened from its head
		r.frames()
		still(t, r, r.reload)
		r.want(1, reviewdoc.Reviewed, true)
	})
}
