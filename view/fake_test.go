package view

import (
	"time"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/port"
)

// fakeShaper: monospace, every rune is one cluster of width W (2W for
// runes >= U+1100 to exercise non-uniform advances). Headless stand-in for
// the backend so view logic is testable without a window.
type fakeShaper struct{ W float32 }

func (f fakeShaper) FontMetrics(port.FontSpec) port.Metrics {
	return port.Metrics{Ascent: 10, Descent: 3}
}

func (f fakeShaper) ShapeLine(s string, _ []port.FontRun) *port.ShapedLine {
	l := &port.ShapedLine{Text: s, Metrics: f.FontMetrics(port.FontSpec{})}
	x := float32(0)
	for i, r := range s {
		w := f.W
		if r >= 0x1100 {
			w *= 2
		}
		l.Clusters = append(l.Clusters, port.Cluster{Byte: int32(i), Len: int32(utf8.RuneLen(r)), X: x, Adv: w})
		x += w
	}
	l.Width = x
	return l
}

type glyphCall struct {
	text     string
	from, to int
	origin   port.Point
}

type fillCall struct {
	r port.Rect
	c port.Color
}

type recCanvas struct {
	glyphs []glyphCall
	fills  []fillCall
	depth  int
}

func (c *recCanvas) Fill(r port.Rect, col port.Color)  { c.fills = append(c.fills, fillCall{r, col}) }
func (c *recCanvas) FillPath([]port.Point, port.Color) {}
func (c *recCanvas) Glyphs(l *port.ShapedLine, from, to int, o port.Point, _ port.Color) {
	c.glyphs = append(c.glyphs, glyphCall{l.Text, from, to, o})
}
func (c *recCanvas) PushClip(port.Rect)        { c.depth++ }
func (c *recCanvas) PushTransform(port.Affine) { c.depth++ }
func (c *recCanvas) Pop()                      { c.depth-- }

type nopHost struct {
	invalidations int
	clip          string
	paste         int
}

func (h *nopHost) Invalidate()             { h.invalidations++ }
func (h *nopHost) InvalidateAt(time.Time)  {}
func (h *nopHost) WriteClipboard(s string) { h.clip = s }
func (h *nopHost) RequestPaste()           { h.paste++ }
func (h *nopHost) SetCursor(port.Cursor)   {}
func (h *nopHost) RequestFocus()           {}
