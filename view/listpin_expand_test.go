package view

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
)

type pinExpandCanvas struct {
	recCanvas
	clips    []port.Rect
	xfs      []port.Affine
	inCtl    string
	controls []string
	minCtlY  float32
	hasCtlY  bool
}

func (c *pinExpandCanvas) clipRect() port.Rect {
	if len(c.clips) == 0 {
		return port.R(-1e6, -1e6, 1e6, 1e6)
	}
	return c.clips[len(c.clips)-1]
}

func (c *pinExpandCanvas) xf() port.Affine {
	if len(c.xfs) == 0 {
		return port.Identity
	}
	return c.xfs[len(c.xfs)-1]
}

func (c *pinExpandCanvas) PushClip(r port.Rect) {
	a, b := c.xf().Apply(r.Min), c.xf().Apply(r.Max)
	mr := port.R(min(a.X, b.X), min(a.Y, b.Y), max(a.X, b.X), max(a.Y, b.Y))
	cur := c.clipRect()
	inter := port.R(max(cur.Min.X, mr.Min.X), max(cur.Min.Y, mr.Min.Y), min(cur.Max.X, mr.Max.X), min(cur.Max.Y, mr.Max.Y))
	c.clips = append(c.clips, inter)
	c.xfs = append(c.xfs, c.xf())
	c.recCanvas.PushClip(r)
}

func (c *pinExpandCanvas) PushTransform(a port.Affine) {
	c.clips = append(c.clips, c.clipRect())
	c.xfs = append(c.xfs, c.xf().Mul(a))
	c.recCanvas.PushTransform(a)
}

func (c *pinExpandCanvas) Pop() {
	if n := len(c.clips); n > 0 {
		c.clips, c.xfs = c.clips[:n-1], c.xfs[:n-1]
	}
	c.recCanvas.Pop()
}

func (c *pinExpandCanvas) BeginControl(name string, _ port.Color) {
	c.inCtl = name
	c.controls = append(c.controls, name)
}

func (c *pinExpandCanvas) EndControl() { c.inCtl = "" }

func (c *pinExpandCanvas) FillPath(poly []port.Point, col port.Color) {
	if c.inCtl == "expand:above" && len(poly) > 0 {
		clip := c.clipRect()
		for _, p := range poly {
			gp := c.xf().Apply(p)
			y := max(clip.Min.Y, min(clip.Max.Y, gp.Y))
			if !c.hasCtlY || y < c.minCtlY {
				c.minCtlY, c.hasCtlY = y, true
			}
		}
	}
	c.recCanvas.FillPath(poly, col)
}

// A pinned header and the expand control ▲ on an excerpt's first row must
// never claim the same pixels: ▲ under a pin is neither drawn nor clickable,
// and when the first row straddles the pin's foot any part under the pin
// remains the pin's.
func TestPinSuppressesExpandAboveUnderPin(t *testing.T) {
	doc := NewDocument(strings.Repeat("line of code in review\n", 50), buffer.Options{})
	t.Cleanup(doc.Close)
	first, last := 10, 39
	snap := &gutterPinSnap{
		items: []Item{
			headItem(1, HeadFile, HeadCell{Role: CellPath, Text: "a.go"}),
			{ID: 2, Card: 2, Kind: Header, Head: &HeadRow{Kind: HeadItem, Cells: []HeadCell{{Role: CellPlace, Text: "func A"}}}},
			{
				ID: 3, Card: 2, Kind: TextWindow, EstLines: last - first + 1,
				Text: &TextItem{
					Doc: doc,
					Window: func(*buffer.Snapshot) (Window, bool) {
						return Window{First: first, Last: last}, true
					},
					More: func(s *buffer.Snapshot) (int, int) {
						return first, max(0, s.Text().LineCount()-1-last)
					},
				},
			},
		},
		heads: []int{0, 0, 0},
		cards: []int{-1, 1, 1},
	}
	l := NewList(snap, port.FontSpec{Family: "mono", Size: 12})
	defer l.Close()
	expanded := 0
	l.OnExpand = func(_ port.Host, _ ItemID, above bool) {
		expanded++
		if above {
			first = max(0, first-3)
			l.Rewindow()
		}
	}

	h := &nopHost{}
	l.Event(h, port.FocusEvent{Focused: true})
	var canvas *pinExpandCanvas
	frame := func() {
		for range 4 {
			h.invalidations = 0
			canvas = &pinExpandCanvas{}
			l.Frame(h, port.FrameInfo{Size: port.Point{X: 300, Y: 400}, Scale: 1}, canvas, fakeShaper{W: 8})
			if h.invalidations == 0 {
				break
			}
		}
	}
	frame()

	l.ScrollToItem(3)
	frame()
	ed := l.EditorOf(3)
	hasAbove := func() bool {
		for _, name := range canvas.controls {
			if name == "expand:above" {
				return true
			}
		}
		return false
	}
	if _, ok := l.ExpandControl(3, true); !ok {
		t.Fatal("premise: ExpandControl(3, true) should exist before scrolling under pin")
	}
	if !hasAbove() {
		t.Fatal("premise: expand:above not drawn before scrolling under pin")
	}

	// 1. Scroll 2px so the file and card headers pin and the first row sits
	// slightly (< half) under the pin: ▲ is still below the pin, but pixels
	// under the pin are neither drawn nor clickable as ▲.
	l.Event(h, port.ScrollEvent{Delta: port.Point{Y: 2}})
	frame()
	pinBot := l.pinBottom()
	if pinBot <= 0 {
		t.Fatal("premise: pins should be painted after scrolling past file head")
	}
	if pt, ok := l.ExpandControl(3, true); !ok || pt.Y < pinBot {
		t.Fatalf("ExpandControl(3, true) = (%v, %v), want ok with Y >= pinBot (%v)", pt, ok, pinBot)
	}
	if canvas.hasCtlY && canvas.minCtlY < pinBot {
		t.Errorf("expand:above drew at Y=%v under pinBottom=%v", canvas.minCtlY, pinBot)
	}
	underPin := port.Point{X: ed.commentW() / 4, Y: pinBot - 2}
	l.Event(h, port.PointerEvent{Kind: port.PointerMove, Pos: underPin})
	if _, hot := l.ExpandHot(); hot {
		t.Errorf("ExpandHot() = true at %v under pinBottom=%v", underPin, pinBot)
	}
	l.Event(h, port.PointerEvent{Kind: port.PointerPress, Pos: underPin, Clicks: 1, Button: port.ButtonPrimary})
	l.Event(h, port.PointerEvent{Kind: port.PointerRelease, Pos: underPin, Button: port.ButtonPrimary})
	if expanded != 0 {
		t.Errorf("clicking under pin at %v fired OnExpand (%d times)", underPin, expanded)
	}

	// 2. Scroll so the first row is more than half under the pin (leaving a
	// small sliver below pinBot), then wholly under the pin: ▲ must not be
	// drawn or clickable anywhere (even on the sliver).
	for _, dy := range []float32{ed.lineH * 0.75, ed.lineH * 1.5} {
		l.ScrollToItem(3)
		frame()
		l.Event(h, port.ScrollEvent{Delta: port.Point{Y: dy}})
		frame()
		pinBot = l.pinBottom()
		if pinBot <= 0 {
			t.Fatalf("premise: pins should be painted after scrolling %.2fpx", dy)
		}
		if hasAbove() {
			t.Errorf("after scrolling %.2fpx: expand:above was drawn while first row is under pinBottom=%v", dy, pinBot)
		}
		if pt, ok := l.ExpandControl(3, true); ok {
			t.Errorf("ExpandControl(3, true) = (%v, true) while first row is under pinBottom=%v", pt, pinBot)
		}
		sliver := port.Point{X: ed.commentW() / 4, Y: pinBot + 2}
		l.Event(h, port.PointerEvent{Kind: port.PointerMove, Pos: sliver})
		if _, hot := l.ExpandHot(); hot {
			t.Errorf("ExpandHot() = true on sliver %v below pinBottom=%v", sliver, pinBot)
		}
		l.Event(h, port.PointerEvent{Kind: port.PointerPress, Pos: sliver, Clicks: 1, Button: port.ButtonPrimary})
		l.Event(h, port.PointerEvent{Kind: port.PointerRelease, Pos: sliver, Button: port.ButtonPrimary})
		if expanded != 0 {
			t.Errorf("clicking sliver %v fired OnExpand (%d times)", sliver, expanded)
		}
	}
}
