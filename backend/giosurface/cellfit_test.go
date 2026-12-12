package giosurface

import (
	"fmt"
	"math"
	"os"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// cellCase is one code font a cell test runs in.
type cellCase struct {
	name string
	sys  bool
	host *port.FontFile
	font port.FontSpec
}

func cellCases(t *testing.T) []cellCase {
	code := port.FontSpec{Family: "Go Mono", Weight: 400, Size: 13}
	host := port.FontSpec{Family: "Host Mono", Weight: 400, Size: 13}
	cs := []cellCase{
		{"Go Mono, Go fonts only", false, nil, code},
		{"Go Mono, system fonts", true, nil, code},
		{"host face, system fonts", true, &hostMono, host},
	}
	// a host face from the system with box drawing and no U+25B6 or U+2713
	if b, err := os.ReadFile("/System/Library/Fonts/Monaco.ttf"); err == nil {
		mf := port.FontFile{Family: "Monaco host", Data: string(b)}
		cs = append(cs, cellCase{"Monaco as a host face", true, &mf, port.FontSpec{Family: "Monaco host", Weight: 400, Size: 13}})
	}
	return cs
}

func (c cellCase) renderer(t *testing.T) *renderer {
	s := newRenderer(c.sys)
	s.setScale(2)
	if c.host != nil {
		if err := s.LoadFont(*c.host); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

// inkOf is the ink box, in logical px relative to the line origin (y
// down), of the glyphs of l whose cluster starts at byte b.
func inkOf(l *port.ShapedLine, b int) (x0, y0, x1, y1 float64, ok bool) {
	gg := l.Glyphs.(*gioGlyphs)
	x0, y0, x1, y1 = math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for i, g := range gg.glyphs {
		if int(gg.byteOf[i]) != b || g.Bounds.Max.X <= g.Bounds.Min.X {
			continue
		}
		sc := float64(gg.scale)
		x0 = min(x0, f64(g.X+g.Bounds.Min.X)/sc)
		x1 = max(x1, f64(g.X+g.Bounds.Max.X)/sc)
		y0 = min(y0, f64(g.Bounds.Min.Y)/sc)
		y1 = max(y1, f64(g.Bounds.Max.Y)/sc)
		ok = true
	}
	return
}

// Every glyph of code text sits on the code face's grid, whichever face
// draws it (cellfit.go): clusters start on whole cells and advance by one
// cell, two for a wide rune or an emoji; a glyph's ink stays inside its
// cells and inside the code face's ascent and descent; box drawing reaches
// both edges of its cell; arrows, shapes and other symbols are centred on
// the code face's box-drawing line, so "──▶" meets. Measured on the shaped
// glyphs, no display.
func TestCodeGlyphsSitOnTheCell(t *testing.T) {
	lines := []string{"──▶", "→", "│├", "✓", "━┃╭╯", "a中b", "x😀y", "a ▶ b ✗"}
	for _, c := range cellCases(t) {
		s := c.renderer(t)
		f := c.font
		cell := float64(s.ShapeLine(" ", []port.FontRun{{Len: 1, Font: f}}).Width)
		m := s.FontMetrics(f)
		bar := s.ShapeLine("─", []port.FontRun{{Len: len("─"), Font: f}})
		_, by0, _, by1, _ := inkOf(bar, 0)
		axis := (by0 + by1) / 2
		primary := s.FaceAt(s.ShapeLine("H", []port.FontRun{{Len: 1, Font: f}}), 0)
		const tol = 0.5 // logical px: one device px at scale 2
		for _, str := range lines {
			l := s.ShapeLine(str, []port.FontRun{{Len: len(str), Font: f}})
			col := 0
			for _, cl := range l.Clusters {
				r, _ := utf8.DecodeRuneInString(str[cl.Byte:])
				n := cellsOf(str[cl.Byte:cl.Byte+cl.Len], r >= 0x1F000)
				where := fmt.Sprintf("%s: %q %U (%+v)", c.name, str, r, s.FaceAt(l, int(cl.Byte)))
				if d := math.Abs(float64(cl.X) - float64(col)*cell); d > 0.02 {
					t.Errorf("%s: starts at %.2f, column %d is at %.2f", where, cl.X, col, float64(col)*cell)
				}
				if d := math.Abs(float64(cl.Adv) - float64(n)*cell); d > 0.02 {
					t.Errorf("%s: advance %.2f, want %d cells of %.2f", where, cl.Adv, n, cell)
				}
				col += n
				x0, y0, x1, y1, ok := inkOf(l, int(cl.Byte))
				if face := s.FaceAt(l, int(cl.Byte)); !ok || missingGlyph(l, int(cl.Byte)) || face.Source == port.FaceUnknown {
					continue // no glyph for it here: a missing-glyph box
				} else if face == primary && !axisRune(r) {
					continue // the code face's own (an italic may overhang)
				}
				lo, hi := float64(cl.X), float64(cl.X)+float64(n)*cell
				if boxRune(r) {
					if (r == '─' || r == '━') && (x0 > lo+tol || x1 < hi-tol) {
						t.Errorf("%s: line ink %.2f..%.2f does not reach the cell's edges %.2f..%.2f", where, x0, x1, lo, hi)
					}
					continue
				}
				if x0 < lo-tol || x1 > hi+tol {
					t.Errorf("%s: ink %.2f..%.2f outside its cells %.2f..%.2f", where, x0, x1, lo, hi)
				}
				if y0 < -float64(m.Ascent)-tol || y1 > float64(m.Descent)+tol {
					t.Errorf("%s: ink rows %.2f..%.2f outside ascent %.2f, descent %.2f", where, y0, y1, m.Ascent, m.Descent)
				}
				if (axisRune(r) || unicode.IsSymbol(r) && r < 0x1F000) && math.Abs((y0+y1)/2-axis) > tol {
					t.Errorf("%s: centred at %.2f, the box-drawing line at %.2f", where, (y0+y1)/2, axis)
				}
			}
		}
	}
}

// missingGlyph reports whether the cluster at byte b is drawn with a face's
// missing-glyph box (glyph 0).
func missingGlyph(l *port.ShapedLine, b int) bool {
	gg := l.Glyphs.(*gioGlyphs)
	for i, g := range gg.glyphs {
		if int(gg.byteOf[i]) == b && uint32(g.ID) == 0 {
			return true
		}
	}
	return false
}

// Code text on macOS takes the symbols Menlo has from Menlo (cellFile),
// not from STIX Two Math, whose U+25B6 was 1.8 cells wide; interface text
// keeps the order it had.
func TestCodeSymbolsFromTheCellFile(t *testing.T) {
	a43Darwin(t)
	if _, err := os.Stat("/System/Library/Fonts/Menlo.ttc"); err != nil {
		t.Skip("no Menlo: ", err)
	}
	s := newRenderer(true)
	s.setScale(2)
	code := port.FontSpec{Family: "Go Mono", Weight: 400, Size: 13}
	ui := port.FontSpec{Family: "Go", Weight: 400, Size: 13}
	for _, str := range []string{"▶", "✓", "━", "╭"} {
		l := s.ShapeLine(str, []port.FontRun{{Len: len(str), Font: code}})
		if got := s.FaceAt(l, 0); got != (port.Face{Family: "Menlo", Source: port.FaceFallback}) {
			t.Errorf("%q in code text: drawn by %+v, want Menlo", str, got)
		}
		l = s.ShapeLine(str, []port.FontRun{{Len: len(str), Font: ui}})
		if got := s.FaceAt(l, 0); got.Family == "Menlo" {
			t.Errorf("%q in interface text: drawn by Menlo, the code text's choice", str)
		}
	}
}

// "──▶" in pixels: drawn offscreen (Gio's GPU renderer, no window), the
// line's stroke runs without a gap into the arrow, and the arrow's ink is
// centred on the stroke within one device pixel.
func TestOffscreenBoxLineMeetsArrow(t *testing.T) {
	ed := view.NewEditor(view.NewDocument("x\n──▶\n", buffer.Options{}), testFont)
	o, err := NewOffscreen(ed, OffscreenOptions{Width: offW, Height: offH, Scale: 2, SystemFonts: true})
	if err != nil {
		t.Skipf("no offscreen GPU target: %v", err)
	}
	t.Cleanup(o.Release)
	shoot(t, o)
	g0, _ := ed.CaretGeom()
	o.Send(port.KeyEvent{Key: port.KeyRight})
	shoot(t, o)
	g1, _ := ed.CaretGeom()
	o.Send(port.KeyEvent{Key: port.KeyLeft})
	img := shoot(t, o)
	x0, cell := float64(g0.X), float64(g1.X-g0.X)
	base := float64(g0.Baseline) + lineH // line 1, away from the caret's line
	top, bot := int((base-float64(g0.Ascent))*2), int((base+float64(g0.Descent))*2)
	bg := img.RGBAAt(offW*2-20, int(base*2))
	ink := func(x, y int) bool {
		c := img.RGBAAt(x, y)
		d := func(a, b uint8) int { return max(int(a)-int(b), int(b)-int(a)) }
		return d(c.R, bg.R)+d(c.G, bg.G)+d(c.B, bg.B) > 90
	}
	rows := func(xa, xb int) (lo, hi int) {
		lo, hi = 1<<30, -1
		for y := top; y <= bot; y++ {
			for x := xa; x <= xb; x++ {
				if ink(x, y) {
					lo, hi = min(lo, y), max(hi, y)
				}
			}
		}
		return
	}
	dev := func(v float64) int { return int(math.Round(v * 2)) }
	ll, lh := rows(dev(x0+0.5*cell), dev(x0+0.5*cell))
	al, ah := rows(dev(x0+2*cell)+1, dev(x0+3*cell)-1)
	if lh < 0 || ah < 0 {
		t.Fatalf("no ink: line rows %d..%d, arrow rows %d..%d", ll, lh, al, ah)
	}
	lc, ac := float64(ll+lh)/2, float64(al+ah)/2
	t.Logf("cell %.2f px; line rows %d..%d (centre %.1f), arrow rows %d..%d (centre %.1f)", cell, ll, lh, lc, al, ah, ac)
	if math.Abs(lc-ac) > 1 {
		t.Errorf("arrow centred at device row %.1f, the line at %.1f", ac, lc)
	}
	y := int(math.Round(lc))
	for x := dev(x0 + 0.3*cell); x <= dev(x0+2*cell)+3; x++ {
		if !ink(x, y) {
			t.Errorf("gap in the stroke at device x %d (line from %d, arrow cell from %d)", x, dev(x0), dev(x0+2*cell))
			break
		}
	}
}
