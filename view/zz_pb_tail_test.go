package view

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/decor"
)

type clipRecCanvas struct {
	recCanvas
	clips []port.Rect
	drawn []struct {
		text string
		clip port.Rect
		x    float32
	}
}

func (c *clipRecCanvas) PushClip(r port.Rect) {
	c.clips = append(c.clips, r)
	c.recCanvas.PushClip(r)
}

func (c *clipRecCanvas) Pop() {
	if len(c.clips) > 0 {
		c.clips = c.clips[:len(c.clips)-1]
	}
	c.recCanvas.Pop()
}

func (c *clipRecCanvas) Glyphs(l *port.ShapedLine, from, to int, o port.Point, col port.Color) {
	var cur port.Rect
	if len(c.clips) > 0 {
		cur = c.clips[len(c.clips)-1]
	}
	c.drawn = append(c.drawn, struct {
		text string
		clip port.Rect
		x    float32
	}{text: l.Text[from:to], clip: cur, x: o.X})
	c.recCanvas.Glyphs(l, from, to, o, col)
}

func TestZZPBTailClipLongLineDragSelectAndCopy(t *testing.T) {
	// 1. Very long line: Tail must not expand maxLineW, wrap, or add rows, and must be skipped/clipped at W.
	longLine := "prefix " + strings.Repeat("abcdefghij", 30) + " end\nnext line\n"
	x := newHarness(t, longLine)
	x.frame()
	maxWBefore := x.ed.maxLineW
	rowsBefore := x.ed.heights().Total()

	blameText := "A. Author, 3 days ago · long line commit"
	x.ed.Decor = func(snap *buffer.Snapshot, from, to int) []decor.Span {
		le := snap.Text().LineEnd(0)
		return []decor.Span{{From: le, To: le, Tail: blameText}}
	}
	cc := &clipRecCanvas{}
	x.ed.Frame(x.host, port.FrameInfo{Size: port.Point{X: testW, Y: testH}, Scale: 2, Now: x.now}, cc, fakeShaper{W: testCW})
	if x.ed.maxLineW != maxWBefore {
		t.Fatalf("Tail changed maxLineW: before=%v after=%v", maxWBefore, x.ed.maxLineW)
	}
	if x.ed.heights().Total() != rowsBefore {
		t.Fatalf("Tail added row(s): before=%v after=%v", rowsBefore, x.ed.heights().Total())
	}
	for _, d := range cc.drawn {
		if d.text == blameText {
			t.Fatalf("Tail painted past viewport right edge W=%v at x=%v", testW, d.x)
		}
	}

	// Scroll right so line 0's end is just inside W: Tail draws inside active clip [gw, W].
	x.ed.scrollX = x.ed.ln(0).width() - float64(testW-x.ed.contentLeft()) + 40
	cc2 := &clipRecCanvas{}
	x.ed.Frame(x.host, port.FrameInfo{Size: port.Point{X: testW, Y: testH}, Scale: 2, Now: x.now}, cc2, fakeShaper{W: testCW})
	sawClipped := false
	for _, d := range cc2.drawn {
		if d.text == blameText {
			sawClipped = true
			if d.clip.Max.X > float32(testW) || d.x >= float32(testW) {
				t.Fatalf("Tail not clipped to text area W=%v: clip=%v x=%v", testW, d.clip, d.x)
			}
		}
	}
	if !sawClipped {
		t.Fatal("expected Tail to paint (clipped) when line end is near right edge")
	}

	// 2. Drag selection starting mid-line and ending well past Tail stops at line end; copy excludes Tail.
	x2 := newHarness(t, "hello world\nsecond line\n")
	var tailX float32
	x2.ed.Decor = func(snap *buffer.Snapshot, from, to int) []decor.Span {
		le := snap.Text().LineEnd(0)
		return []decor.Span{{From: le, To: le, Tail: blameText}}
	}
	c := x2.frame()
	for _, g := range c.glyphs {
		if g.text[g.from:g.to] == blameText {
			tailX = g.origin.X
			break
		}
	}
	if tailX <= 0 {
		t.Fatal("Tail did not paint on short line")
	}
	y := x2.ed.lineTop(0) + 4
	x2.ed.Event(x2.host, port.PointerEvent{Kind: port.PointerPress, Pos: port.Point{X: x2.ed.contentLeft() + 24, Y: y}, Clicks: 1})
	x2.ed.Event(x2.host, port.PointerEvent{Kind: port.PointerDrag, Pos: port.Point{X: tailX + 80, Y: y}})
	x2.release()
	sel := x2.ed.Selections().Main()
	if sel.To() != x2.ed.text.LineEnd(0) {
		t.Fatalf("drag onto Tail reached offset %d, want line end %d", sel.To(), x2.ed.text.LineEnd(0))
	}
	if _, err := x2.ed.Exec(x2.host, "clipboard.copy", Args{}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(x2.host.clip, blameText) || x2.host.clip == "" {
		t.Fatalf("copied clipboard = %q", x2.host.clip)
	}
}
