package textsurface

import (
	"github.com/rivo/uniseg"

	"github.com/somefunprojects/kaagaz/port"
)

// Shaper is the deterministic cell shaper: every grapheme cluster is one
// or two cells wide (East Asian wide and fullwidth characters and emoji
// take two, combining marks join the cluster before them), and a line is
// one cell tall. Equal input gives equal output on every machine, so a
// coordinate means the same everywhere.
//
// The font is not drawn, but it is not forgotten either. Its size counts
// in whole cells: a font about k times the base size (the size whose rows
// are one cell tall, CellH/1.5) has clusters k times as wide and lines k
// cells tall, so text asked for at three times its size takes the room it
// would take in a window; a size within half of the base's (11 to 20 px
// for 14) is the base. The face (family, weight, italic, size) goes with
// the shaped line to the grid, whose dump names faces that stand out
// (Palette.Families, Grid.Dump).
type Shaper struct {
	CellW, CellH float32
}

// maxScale bounds how many cells a cluster of a huge font takes.
const maxScale = 8

// baseSize is the font size whose lines are one cell tall (the editor's
// rows are its size times 1.5).
func baseSize(cellH float32) float32 { return cellH / 1.5 }

// scale is the whole number of cells per cell of the base size that a font
// of size takes: 1 within half of the base.
func scale(size, cellH float32) int {
	if size <= 0 || cellH <= 0 {
		return 1
	}
	k := int(size/baseSize(cellH) + 0.5)
	return max(1, min(maxScale, k))
}

// Metrics puts three quarters of the cell above the baseline. Ascent plus
// descent is the cell height, so a row box of one cell holds a line.
func (s Shaper) metrics() port.Metrics {
	a := float32(int(s.CellH*0.75 + 0.5))
	return port.Metrics{Ascent: a, Descent: s.CellH - a}
}

func (s Shaper) metricsOf(k int) port.Metrics {
	m := s.metrics()
	return port.Metrics{Ascent: m.Ascent * float32(k), Descent: m.Descent * float32(k)}
}

func (s Shaper) FontMetrics(f port.FontSpec) port.Metrics { return s.metricsOf(scale(f.Size, s.CellH)) }

// faces is what a line shaped here keeps in ShapedLine.Glyphs: its runs,
// for the grid to know the face of each cluster.
type faces []port.FontRun

// at is the face of the byte at off (the last run's past the runs' end).
func (fs faces) at(off int) port.FontSpec {
	end := 0
	for _, r := range fs {
		end += r.Len
		if off < end {
			return r.Font
		}
	}
	if len(fs) > 0 {
		return fs[len(fs)-1].Font
	}
	return port.FontSpec{}
}

func (s Shaper) ShapeLine(text string, runs []port.FontRun) *port.ShapedLine {
	fs := append(faces(nil), runs...)
	tall := 1
	for _, r := range fs {
		tall = max(tall, scale(r.Font.Size, s.CellH))
	}
	l := &port.ShapedLine{Text: text, Metrics: s.metricsOf(tall), Glyphs: fs}
	x := float32(0)
	rest, state, off := text, -1, 0
	for len(rest) > 0 {
		var c string
		var w int
		c, rest, w, state = uniseg.FirstGraphemeClusterInString(rest, state)
		w = CellsOf(c, w)
		adv := float32(w*scale(fs.at(off).Size, s.CellH)) * s.CellW
		l.Clusters = append(l.Clusters, port.Cluster{Byte: int32(off), Len: int32(len(c)), X: x, Adv: adv})
		x += adv
		off += len(c)
	}
	l.Width = x
	return l
}

// CellsOf clamps uniseg's width of a cluster to the grid: a cluster that
// takes no room (a lone combining mark, a control character) still takes
// one cell, so that the caret can stand on each side of it.
func CellsOf(cluster string, w int) int {
	switch {
	case w <= 0:
		return 1
	case w > 2:
		return 2
	}
	return w
}

// Width is the number of cells s takes on one row.
func Width(s string) int {
	n := 0
	rest, state := s, -1
	for len(rest) > 0 {
		var c string
		var w int
		c, rest, w, state = uniseg.FirstGraphemeClusterInString(rest, state)
		n += CellsOf(c, w)
	}
	return n
}
