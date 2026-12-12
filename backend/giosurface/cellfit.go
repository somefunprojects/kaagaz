package giosurface

import (
	"math"
	"unicode"
	"unicode/utf8"

	"gioui.org/text"
	"golang.org/x/image/math/fixed"
	"golang.org/x/text/width"

	"github.com/somefunprojects/kaagaz/port"
)

// Code text is drawn on a grid of cells, one cell the advance of a space in
// the code face (the primary face: the family the FontSpec names, a host's
// face under R47(4) as much as Go Mono). A glyph drawn from any other face
// (Go Mono under a host face, a fallback file, the emoji face) is fitted to
// that grid as it is shaped (renderer.fitCluster):
//
//   - it advances by whole cells, decided per grapheme (UAX #29): two for
//     a grapheme with a rune of East Asian width Wide or Fullwidth and for
//     an emoji, one for any other (cellsOf). A later cluster of a grapheme
//     (a combining mark drawn by another face than its base) takes no cell
//     and is drawn over the grapheme's (attachCluster), so "e" + U+20DD
//     and "中" + U+0301 keep the columns after them;
//   - box drawing and block elements (U+2500..U+259F) are scaled so that
//     their advance is the cell exactly, from the cell's left edge, so a
//     run of them joins, and their face's box-drawing line (its U+2500's
//     centre) is put on the code face's;
//   - any other glyph keeps its size relative to the em (both faces are
//     shaped at the same pixels per em) unless its ink is wider than its
//     cells or taller than the code face's ascent plus descent: then it is
//     scaled down to fit. It is centred in its cells. A symbol (Unicode
//     category S: arrows, geometric shapes, dingbats, emoji) is centred
//     vertically on the code face's box-drawing line, so "──▶" meets; any
//     other glyph (a letter of another script) keeps its baseline.
//
// The primary face's own arrows and geometric shapes (U+2190..U+21FF,
// U+25A0..U+25FF, the supplemental arrows) are moved vertically onto its
// box-drawing line too: a face may sit its triangle lower than its line
// (DejaVu Sans Mono, Fyne's monospace face, by 2 device px at 26 px per
// em), and "──▶" should read as one stroke whichever face draws the arrow.
//
// A glyph is scaled by rewriting the pixels per em Gio packs into its id
// (text/shaper.go, newGlyphID; faceIndex reads the same layout), so its
// outline (Shaper.Shape) or bitmap (Shaper.Bitmaps, from Bounds) is drawn
// smaller; moved by its X (both draw relative to it) and, vertically, by
// Offset.Y for an outline and Bounds for a bitmap (the two read them with
// opposite signs). Right-to-left clusters are left as shaped.

// cellFit is a code face's grid, in device px (renderer.cellOf).
type cellFit struct {
	face      int           // index in the shaper's collection of the primary face
	cell      fixed.Int26_6 // one cell: a space's advance in the family
	asc, desc fixed.Int26_6 // the primary face's ascent and descent, both positive
	axis      fixed.Int26_6 // height above the baseline of the box-drawing line (U+2500's centre)
}

// isCode reports whether f is code text: its family is monospaced
// (renderer.monospaced, as the primary chain decides).
func (s *renderer) isCode(f port.FontSpec) bool {
	if f.Family == "" {
		return false
	}
	fam := s.family(f.Family)
	s.chain(fam)
	return s.monoFam[fam]
}

// cellOf is f's grid, nil when f is not code text. Cached per FontSpec
// (cleared with the shaper and on a new scale).
func (s *renderer) cellOf(f port.FontSpec) *cellFit {
	if !s.isCode(f) {
		return nil
	}
	if c, ok := s.cells[f]; ok {
		return c
	}
	var c *cellFit
	p := s.params(f, "")
	h, okH := s.firstGlyph(p, "H")
	if cell := s.spaceAdvance(f); okH && cell > 0 {
		c = &cellFit{face: faceIndex(h.ID), cell: cell, asc: h.Ascent, desc: h.Descent}
		c.axis = -h.Bounds.Min.Y / 2 // half the cap height, when the chain has no U+2500
		if b, ok := s.firstGlyph(p, "─"); ok && b.Bounds.Max.Y > b.Bounds.Min.Y {
			c.axis = -(b.Bounds.Min.Y + b.Bounds.Max.Y) / 2
		}
	}
	s.cells[f] = c
	return c
}

// firstGlyph shapes str with p and returns its first glyph.
func (s *renderer) firstGlyph(p text.Parameters, str string) (text.Glyph, bool) {
	s.sh.LayoutString(p, str)
	g, ok := s.sh.NextGlyph()
	for _, more := s.sh.NextGlyph(); more; _, more = s.sh.NextGlyph() {
	}
	return g, ok
}

// cellsOf is the number of cells the grapheme str takes: two when it is
// an emoji or has a Wide or Fullwidth rune, else one.
func cellsOf(str string, emoji bool) int {
	if emoji {
		return 2
	}
	for _, r := range str {
		switch width.LookupRune(r).Kind() {
		case width.EastAsianWide, width.EastAsianFullwidth:
			return 2
		}
	}
	return 1
}

func boxRune(r rune) bool { return r >= 0x2500 && r <= 0x259F }

// axisRune reports whether r is an arrow or a geometric shape: drawn on
// the box-drawing line whichever face draws it.
func axisRune(r rune) bool {
	return r >= 0x2190 && r <= 0x21FF || r >= 0x25A0 && r <= 0x25FF ||
		r >= 0x27F0 && r <= 0x27FF || r >= 0x2900 && r <= 0x297F || r >= 0x2B00 && r <= 0x2BFF
}

func firstRune(str string) rune {
	for _, r := range str {
		return r
	}
	return 0
}

// faceAxis is the height above the baseline of face idx's box-drawing
// line, as a fraction of its em: its U+2500's centre, else half its cap
// height, else ok false (a face Gio found itself, not in our collection).
func (s *renderer) faceAxis(idx int) (float64, bool) {
	if a, ok := s.axes[idx]; ok {
		return a, !math.IsNaN(a)
	}
	a := math.NaN()
	if idx < len(s.faceList) {
		face := s.faceList[idx].Face.Face()
		upem := float64(face.Upem())
		if gid, ok := face.Cmap.Lookup(0x2500); ok && upem > 0 {
			if e, ok := face.GlyphExtents(gid); ok && e.Height != 0 {
				a = float64(e.YBearing+e.Height/2) / upem
			}
		}
		if math.IsNaN(a) && upem > 0 {
			if gid, ok := face.Cmap.Lookup('H'); ok {
				if e, ok := face.GlyphExtents(gid); ok {
					a = float64(e.YBearing) / 2 / upem
				}
			}
		}
	}
	s.axes[idx] = a
	return a, !math.IsNaN(a)
}

func f64(v fixed.Int26_6) float64 { return float64(v) / 64 }
func fix(v float64) fixed.Int26_6 { return fixed.Int26_6(math.Round(v * 64)) }

// fitCluster fits the glyphs gs of one left-to-right cluster, the runes
// str, to fit's grid (see the top of this file). Its cells are those of
// the grapheme text g it starts (str and the rest of its last grapheme):
// cells are decided by grapheme (UAX #29), not by cluster, as a combining
// mark drawn by another face than its base is a cluster of its own
// (attachCluster). start and adv are the cluster's extent as shaped. It
// returns the cluster's new advance, and false when it left the cluster as
// shaped.
func (s *renderer) fitCluster(gs []text.Glyph, str, g string, fit *cellFit, emoji bool, start, adv fixed.Int26_6) (fixed.Int26_6, bool) {
	if len(gs) == 0 || str == "" {
		return 0, false
	}
	r0 := firstRune(str)
	ppem, idx := glyphPpem(gs[0].ID), faceIndex(gs[0].ID)
	ix0, iy0, ix1, iy1 := inkBox(gs, start)
	ink := ix1 > ix0
	axis := f64(fit.axis)
	if idx == fit.face {
		// the code face's own glyph: on its cell already; an arrow or a
		// shape moves onto the box-drawing line
		if len(gs) != 1 || !ink || !axisRune(r0) || utf8.RuneCountInString(str) != 1 {
			return 0, false
		}
		up := axis + (iy0+iy1)/2
		if math.Abs(up) < 1.0/64 {
			return 0, false
		}
		moveGlyph(&gs[0], 1, gs[0].X, up, false)
		return adv, true
	}
	w := f64(fit.cell) * float64(cellsOf(g, emoji))
	k, x, up := 1.0, 0.0, 0.0 // scale, left of the glyphs' origin from start, raise
	switch {
	case !ink:
	case boxRune(r0) && len(gs) == 1:
		if adv > 0 {
			k = w / f64(adv)
		}
		k = quantise(ppem, k)
		if fa, ok := s.faceAxis(idx); ok {
			up = axis - fa*f64(ppem)*k
		} else {
			up = axis + (iy0+iy1)/2*k
		}
	default:
		k = min(1, w/(ix1-ix0), f64(fit.asc+fit.desc)/(iy1-iy0))
		k = quantise(ppem, k)
		x = (w-(ix1-ix0)*k)/2 - ix0*k
		if unicode.IsSymbol(r0) || emoji {
			up = axis + (iy0+iy1)/2*k
		}
	}
	bitmap := emoji || idx < len(s.names) && s.names[idx].Family == emojiFamily
	for i := range gs {
		moveGlyph(&gs[i], k, start+fix(x+f64(gs[i].X-start)*k), up, bitmap)
	}
	last := &gs[len(gs)-1]
	last.Advance = start + fix(w) - last.X
	return fix(w), true
}

// attachCluster fits the glyphs gs of a left-to-right cluster that
// continues a grapheme (a combining mark from another face than its base,
// shaped apart from it) to the cells the grapheme has so far, lo to hi: it
// takes no cell of its own, and its ink is centred over those cells,
// scaled down when it is wider than they are or taller than the code
// face's ascent plus descent. Its vertical place is the face's own (a mark
// sits above, below or around its base). start is the cluster's left as
// shaped. Each glyph's advance ends at hi, so the line's pen stays there.
func (s *renderer) attachCluster(gs []text.Glyph, fit *cellFit, emoji bool, start, lo, hi fixed.Int26_6) {
	if len(gs) == 0 {
		return
	}
	ix0, iy0, ix1, iy1 := inkBox(gs, start)
	k, x := 1.0, 0.0
	if ix1 > ix0 {
		w := f64(hi - lo)
		k = min(1, w/(ix1-ix0), f64(fit.asc+fit.desc)/(iy1-iy0))
		k = quantise(glyphPpem(gs[0].ID), k)
		x = (w-(ix1-ix0)*k)/2 - ix0*k
	}
	idx := faceIndex(gs[0].ID)
	bitmap := emoji || idx < len(s.names) && s.names[idx].Family == emojiFamily
	for i := range gs {
		moveGlyph(&gs[i], k, lo+fix(x+f64(gs[i].X-start)*k), 0, bitmap)
		gs[i].Advance = hi - gs[i].X
	}
}

// inkBox is the union of the ink of gs, relative to start and the baseline
// (y down); empty (min > max) when they have none.
func inkBox(gs []text.Glyph, start fixed.Int26_6) (x0, y0, x1, y1 float64) {
	x0, y0, x1, y1 = math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, g := range gs {
		if g.Bounds.Max.X <= g.Bounds.Min.X || g.Bounds.Max.Y <= g.Bounds.Min.Y {
			continue
		}
		dx := f64(g.X - start)
		x0, x1 = min(x0, dx+f64(g.Bounds.Min.X)), max(x1, dx+f64(g.Bounds.Max.X))
		y0, y1 = min(y0, f64(g.Bounds.Min.Y)), max(y1, f64(g.Bounds.Max.Y))
	}
	return
}

// quantise rounds k so that ppem*k is a whole 26.6 value (what a glyph id
// can hold), so the geometry computed with k is what is drawn.
func quantise(ppem fixed.Int26_6, k float64) float64 {
	if ppem <= 0 || k == 1 {
		return k
	}
	p := math.Max(1, math.Min(0xFFFF, math.Round(float64(ppem)*k)))
	return p / float64(ppem)
}

// moveGlyph scales g by k (its pixels per em, so its outline or bitmap,
// its Bounds, Offset and Advance), puts its dot at x and raises it by up
// px. A bitmap is raised through Bounds, an outline through Offset.Y
// (Shaper.Bitmaps and Shaper.Shape read them with opposite signs).
func moveGlyph(g *text.Glyph, k float64, x fixed.Int26_6, up float64, bitmap bool) {
	if k != 1 {
		ppem := glyphPpem(g.ID)
		np := fixed.Int26_6(math.Round(float64(ppem) * k))
		g.ID = text.GlyphID(uint64(g.ID)&^(0xFFFF<<32) | uint64(np)<<32)
		sc := func(v fixed.Int26_6) fixed.Int26_6 { return fix(f64(v) * k) }
		g.Bounds.Min.X, g.Bounds.Min.Y = sc(g.Bounds.Min.X), sc(g.Bounds.Min.Y)
		g.Bounds.Max.X, g.Bounds.Max.Y = sc(g.Bounds.Max.X), sc(g.Bounds.Max.Y)
		g.Offset.X, g.Offset.Y = sc(g.Offset.X), sc(g.Offset.Y)
		g.Advance = sc(g.Advance)
	}
	g.X = x
	u := fix(up)
	g.Bounds.Min.Y -= u
	g.Bounds.Max.Y -= u
	if !bitmap {
		g.Offset.Y += u
	}
}

// glyphPpem is the pixels per em Gio packs into a glyph id (text/shaper.go,
// newGlyphID, Gio v0.10.3: face 16 bits, ppem 16, glyph 32).
func glyphPpem(id text.GlyphID) fixed.Int26_6 { return fixed.Int26_6(uint64(id) >> 32 & 0xFFFF) }
