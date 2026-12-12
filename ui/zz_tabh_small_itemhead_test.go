package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

type tabhClipCanvas struct {
	state sizeState
	stack []sizeState
	runs  []sizeRun
}

func (c *tabhClipCanvas) Fill(port.Rect, port.Color)        {}
func (c *tabhClipCanvas) FillPath([]port.Point, port.Color) {}
func (c *tabhClipCanvas) PushClip(r port.Rect) {
	c.stack = append(c.stack, c.state)
	r = offset(r, c.state.off)
	c.state.clip = port.R(
		max(c.state.clip.Min.X, r.Min.X),
		max(c.state.clip.Min.Y, r.Min.Y),
		min(c.state.clip.Max.X, r.Max.X),
		min(c.state.clip.Max.Y, r.Max.Y),
	)
}
func (c *tabhClipCanvas) PushTransform(a port.Affine) {
	c.stack = append(c.stack, c.state)
	c.state.off.X += a.C
	c.state.off.Y += a.F
}
func (c *tabhClipCanvas) Pop() {
	c.state, c.stack = c.stack[len(c.stack)-1], c.stack[:len(c.stack)-1]
}
func (c *tabhClipCanvas) Glyphs(l *port.ShapedLine, from, to int, o port.Point, _ port.Color) {
	f, ok := l.Glyphs.(port.FontSpec)
	if !ok {
		return
	}
	x0, x1, found := float32(0), float32(0), false
	for _, k := range l.Clusters {
		a, z := int(k.Byte), int(k.Byte+k.Len)
		if a < from || a >= to || strings.TrimSpace(l.Text[a:z]) == "" {
			continue
		}
		if !found {
			x0, found = k.X, true
		}
		x1 = k.X + k.Adv
	}
	if !found {
		return
	}
	x, y := o.X+c.state.off.X, o.Y+c.state.off.Y
	c.runs = append(c.runs, sizeRun{
		text: l.Text[from:to],
		font: f,
		clip: c.state.clip,
		ink:  port.R(x+x0, y-0.93*f.Size, x+x1, y+0.22*f.Size),
	})
}

// A host that sets Space.ItemHead = 16 (with default 13 px code / 12 px tab
// label) gets a 16 px strip whose label text and close sign collide with the
// active tab's Space.Bar (3 px) bottom underline because paintStrip centers
// labels in r.Dy() instead of r.Dy()-th.Space.Bar.
func TestZZTabhSmallItemHeadCollidesWithUnderline(t *testing.T) {
	w := emptyWorkspace(t, map[string]string{"a.go": "package a\n", "b.go": "package a\n"}, nil)
	r := newSizeRig(t, w)
	if err := w.Open(r.h, "a.go", nil); err != nil {
		t.Fatal(err)
	}
	r.settle()
	if err := w.Open(r.h, "b.go", nil); err != nil {
		t.Fatal(err)
	}
	r.settle()

	th := view.DefaultTheme(true)
	th.Code.Size = 13
	th.Space.ItemHead = 16
	r.scale = 1
	w.SetTheme(th)
	r.settle()

	rc := &tabhClipCanvas{state: sizeState{clip: port.R(0, 0, r.size.X, r.size.Y)}}
	w.Frame(r.h, port.FrameInfo{Now: time.Now(), Size: r.size, Scale: 1}, rc, sizeShaper{})
	tr := w.lay.strips[paneLeft].tabs
	if tr.Dy() != 16 {
		t.Fatalf("strip height = %v, want 16", tr.Dy())
	}
	barTop := tr.Max.Y - w.th.Space.Bar
	var checked int
	for _, run := range rc.runs {
		mid := port.Point{X: (run.clip.Min.X + run.clip.Max.X) / 2, Y: (run.clip.Min.Y + run.clip.Max.Y) / 2}
		if !in(tr, mid) {
			continue
		}
		checked++
		if run.ink.Max.Y > barTop {
			t.Errorf("%q ink bottom %.2f overlaps active tab underline [%.2f, %.2f)", run.text, run.ink.Max.Y, barTop, tr.Max.Y)
		}
	}
	if checked < 4 {
		t.Fatalf("expected tab names and close signs in strip, got %d runs", checked)
	}
}
