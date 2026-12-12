// Throwaway design prototype (stream C, note 14). It draws mock screens through
// the editor's own port (port.Canvas, port.Shaper) on the offscreen Gio backend
// and writes PNGs. Nothing here is product code and nothing imports it.
package main

import (
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/somefunprojects/kaagaz/backend/giosurface"
	"github.com/somefunprojects/kaagaz/port"
)

type (
	Color = port.Color
	Rect  = port.Rect
	Point = port.Point
	Font  = port.FontSpec
)

// G is one frame's drawing context: the port's canvas and shaper, nothing else.
type G struct {
	c     port.Canvas
	s     port.Shaper
	W, H  float32
	cache map[shapeKey]*port.ShapedLine
}

type shapeKey struct {
	s string
	f Font
}

func (g *G) shape(s string, f Font) *port.ShapedLine {
	k := shapeKey{s, f}
	if l, ok := g.cache[k]; ok {
		return l
	}
	l := g.s.ShapeLine(s, []port.FontRun{{Len: len(s), Font: f}})
	g.cache[k] = l
	return l
}

// Tw is the advance width of s in f.
func (g *G) Tw(s string, f Font) float32 {
	if s == "" {
		return 0
	}
	return g.shape(s, f).Width
}

// T draws s with its left edge at x and its baseline at y; returns the x after it.
func (g *G) T(x, y float32, s string, f Font, c Color) float32 {
	if s == "" {
		return x
	}
	l := g.shape(s, f)
	g.c.Glyphs(l, 0, len(s), Point{X: x, Y: y}, c)
	return x + l.Width
}

// TR draws s right-aligned so that it ends at x.
func (g *G) TR(x, y float32, s string, f Font, c Color) float32 {
	w := g.Tw(s, f)
	g.T(x-w, y, s, f, c)
	return x - w
}

// TC draws s centred on x.
func (g *G) TC(x, y float32, s string, f Font, c Color) {
	g.T(x-g.Tw(s, f)/2, y, s, f, c)
}

// Span is a piece of a line in one colour (one font per line: see Spans).
type Span struct {
	S string
	C Color
}

// Spans draws coloured pieces shaped as ONE line in one font, so kerning and
// ligatures hold across colour changes (the port recolours without reshaping).
func (g *G) Spans(x, y float32, sp []Span, f Font) float32 {
	var b strings.Builder
	for _, s := range sp {
		b.WriteString(s.S)
	}
	if b.Len() == 0 {
		return x
	}
	l := g.shape(b.String(), f)
	off := 0
	for _, s := range sp {
		if s.S != "" {
			g.c.Glyphs(l, off, off+len(s.S), Point{X: x, Y: y}, s.C)
		}
		off += len(s.S)
	}
	return x + l.Width
}

// Trunc cuts s to fit w with an ellipsis at the end.
func (g *G) Trunc(s string, f Font, w float32) string {
	if g.Tw(s, f) <= w {
		return s
	}
	r := []rune(s)
	for len(r) > 0 {
		r = r[:len(r)-1]
		if t := strings.TrimRight(string(r), " ") + "…"; g.Tw(t, f) <= w {
			return t
		}
	}
	return "…"
}

// TruncHead cuts s at its start (paths: the file name is what matters).
func (g *G) TruncHead(s string, f Font, w float32) string {
	if g.Tw(s, f) <= w {
		return s
	}
	r := []rune(s)
	for len(r) > 0 {
		r = r[1:]
		if t := "…" + string(r); g.Tw(t, f) <= w {
			return t
		}
	}
	return "…"
}

// Wrap breaks s greedily at spaces to fit w.
func (g *G) Wrap(s string, f Font, w float32) []string {
	var out []string
	line := ""
	for _, word := range strings.Fields(s) {
		t := word
		if line != "" {
			t = line + " " + word
		}
		if line != "" && g.Tw(t, f) > w {
			out = append(out, line)
			line = word
		} else {
			line = t
		}
	}
	if line != "" {
		out = append(out, line)
	}
	return out
}

// Para draws wrapped text; lh is the line height; returns the y after the last line.
func (g *G) Para(x, y float32, s string, f Font, c Color, w, lh float32) float32 {
	for _, l := range g.Wrap(s, f, w) {
		g.T(x, y, l, f, c)
		y += lh
	}
	return y
}

// ---------------------------------------------------------------- shapes

func (g *G) Fill(x0, y0, x1, y1 float32, c Color) { g.c.Fill(port.R(x0, y0, x1, y1), c) }

func rrectPts(x0, y0, x1, y1, r float32) []Point {
	if m := (x1 - x0) / 2; r > m {
		r = m
	}
	if m := (y1 - y0) / 2; r > m {
		r = m
	}
	if r <= 0 {
		return []Point{P(x0, y0), P(x1, y0), P(x1, y1), P(x0, y1)}
	}
	const n = 8
	var p []Point
	arc := func(cx, cy float32, a0 float64) {
		for i := 0; i <= n; i++ {
			a := a0 + float64(i)/n*math.Pi/2
			p = append(p, P(cx+r*float32(math.Cos(a)), cy+r*float32(math.Sin(a))))
		}
	}
	arc(x1-r, y0+r, -math.Pi/2)
	arc(x1-r, y1-r, 0)
	arc(x0+r, y1-r, math.Pi/2)
	arc(x0+r, y0+r, math.Pi)
	return p
}

// RR fills a rounded rectangle.
func (g *G) RR(x0, y0, x1, y1, r float32, c Color) { g.c.FillPath(rrectPts(x0, y0, x1, y1, r), c) }

// Ring strokes a rounded rectangle with a line of width w drawn inside it.
// One polygon: outer contour, then the inner one reversed (non-zero winding).
func (g *G) Ring(x0, y0, x1, y1, r, w float32, c Color) {
	out := rrectPts(x0, y0, x1, y1, r)
	ri := r - w
	if ri < 0 {
		ri = 0
	}
	in := rrectPts(x0+w, y0+w, x1-w, y1-w, ri)
	p := append([]Point{}, out...)
	p = append(p, out[0], in[0])
	for i := len(in) - 1; i >= 0; i-- {
		p = append(p, in[i])
	}
	g.c.FillPath(p, c)
}

// Disc fills a circle.
func (g *G) Disc(cx, cy, r float32, c Color) {
	const n = 28
	p := make([]Point, n)
	for i := range p {
		a := float64(i) / n * 2 * math.Pi
		p[i] = P(cx+r*float32(math.Cos(a)), cy+r*float32(math.Sin(a)))
	}
	g.c.FillPath(p, c)
}

// Circle strokes a circle of line width w.
func (g *G) Circle(cx, cy, r, w float32, c Color) { g.Ring(cx-r, cy-r, cx+r, cy+r, r, w, c) }

// Line strokes a polyline with round joins and caps.
func (g *G) Line(w float32, c Color, pts ...Point) {
	for i := 0; i+1 < len(pts); i++ {
		a, b := pts[i], pts[i+1]
		dx, dy := b.X-a.X, b.Y-a.Y
		d := float32(math.Hypot(float64(dx), float64(dy)))
		if d == 0 {
			continue
		}
		nx, ny := -dy/d*w/2, dx/d*w/2
		g.c.FillPath([]Point{P(a.X+nx, a.Y+ny), P(b.X+nx, b.Y+ny), P(b.X-nx, b.Y-ny), P(a.X-nx, a.Y-ny)}, c)
	}
	if w >= 1.5 {
		for _, p := range pts {
			g.Disc(p.X, p.Y, w/2, c)
		}
	}
}

func (g *G) Clip(x0, y0, x1, y1 float32) { g.c.PushClip(port.R(x0, y0, x1, y1)) }
func (g *G) Pop()                        { g.c.Pop() }

// Shadow fakes a soft drop shadow with stacked translucent rounded rectangles
// (the port has no blur; eight fills are cheap).
func (g *G) Shadow(x0, y0, x1, y1, r float32, strength Color) {
	for i := 8; i >= 1; i-- {
		d := float32(i) * 2.5
		g.RR(x0-d, y0-d+6, x1+d, y1+d+10, r+d, strength)
	}
}

// ---------------------------------------------------------------- colour maths

func rgb(c Color) (r, gr, b float64) {
	return float64(c>>24&0xff) / 255, float64(c>>16&0xff) / 255, float64(c>>8&0xff) / 255
}

func lin(v float64) float64 {
	if v <= 0.03928 {
		return v / 12.92
	}
	return math.Pow((v+0.055)/1.055, 2.4)
}

func luminance(c Color) float64 {
	r, g, b := rgb(c)
	return 0.2126*lin(r) + 0.7152*lin(g) + 0.0722*lin(b)
}

// Contrast is the WCAG 2 contrast ratio of two opaque colours.
func Contrast(a, b Color) float64 {
	la, lb := luminance(a), luminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// Over composites a translucent colour over an opaque one (sRGB space, as the
// renderer does).
func Over(fg, bg Color) Color {
	a := float64(fg&0xff) / 255
	mix := func(sh uint) Color {
		f, b := float64(fg>>sh&0xff), float64(bg>>sh&0xff)
		return Color(math.Round(f*a+b*(1-a))) << sh
	}
	return mix(24) | mix(16) | mix(8) | 0xff
}

// A returns c with alpha a (0..1).
func A(c Color, a float64) Color { return c&^0xff | Color(math.Round(a*255)) }

// ---------------------------------------------------------------- rendering

type client struct {
	draw  func(g *G)
	cache map[shapeKey]*port.ShapedLine
}

func (c *client) Event(port.Host, port.Event)     {}
func (c *client) TextInput() port.TextInputClient { return nil }
func (c *client) Frame(_ port.Host, f port.FrameInfo, cv port.Canvas, s port.Shaper) {
	c.draw(&G{c: cv, s: s, W: f.Size.X, H: f.Size.Y, cache: c.cache})
}

// renderScale is device px per logical px (2 for every picture in note 14; the
// attack screens change it).
var renderScale float32 = 2

// Render draws one screen offscreen at 2x and returns the image.
func Render(w, h float32, draw func(g *G)) (*image.RGBA, error) {
	cl := &client{draw: draw, cache: map[shapeKey]*port.ShapedLine{}}
	o, err := giosurface.NewOffscreen(cl, giosurface.OffscreenOptions{Width: w, Height: h, Scale: renderScale, SystemFonts: true})
	if err != nil {
		return nil, err
	}
	defer o.Release()
	o.Frame(time.Unix(0, 0))
	img, _, err := o.Render()
	return img, err
}

func SavePNG(dir, name string, img image.Image) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		return err
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		return err
	}
	fmt.Println("wrote", filepath.Join(dir, name+".png"))
	return nil
}

// P is a point.
func P(x, y float32) Point { return Point{X: x, Y: y} }

// ParaRich is Para with `code` spans: words between backticks are set in the
// code face, one size down, so a name in a sentence looks like the name in the file.
func (g *G) ParaRich(x, y float32, s string, f, code Font, c, cc Color, w, lh float32) float32 {
	type word struct {
		s    string
		code bool
	}
	var ws []word
	in := false
	for i, part := range strings.Split(s, "`") {
		_ = i
		if in {
			ws = append(ws, word{part, true})
		} else {
			for _, p := range strings.Fields(part) {
				ws = append(ws, word{p, false})
			}
		}
		in = !in
	}
	sp := g.Tw(" ", f)
	cx := x
	for i, wd := range ws {
		ff, col := f, c
		if wd.code {
			ff, col = code, cc
		}
		ww := g.Tw(wd.s, ff)
		glue := sp
		// punctuation after a code span hugs it
		if i > 0 && ws[i-1].code && !wd.code && len(wd.s) > 0 && strings.ContainsRune(".,;:?!)’", []rune(wd.s)[0]) {
			glue = 0
		}
		if cx > x && cx+glue+ww > x+w {
			cx = x
			y += lh
		} else if cx > x {
			cx += glue
		}
		g.T(cx, y, wd.s, ff, col)
		cx += ww
	}
	return y + lh
}
