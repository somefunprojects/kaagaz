package textsurface

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/somefunprojects/kaagaz/port"
)

// Palette says what colour carries, for the legend of a dump. Names maps
// a colour to a short name; a background whose name is in Plain is left
// out (the ordinary background of a pane), and a text colour is listed
// only if its name is in FG (syntax colours are not). A colour without a
// name is written as #rrggbb (plus alpha when not opaque). A mark (caret,
// bar, line) in a Plain colour is left out too: a separator.
//
// Families are the font families text is expected in (the code font, the
// interface font): text in another family is listed with the family's
// name. Nil names no family. Whatever the palette, text in a bold
// (weight 700 and over), light (300 and under) or italic face, at a size
// that rounds to a whole multiple of the base size other than 1, or of
// a size under 0.6 of the base, is listed (face:), and so is text nobody
// could read on its background (faint:).
type Palette struct {
	Names    map[port.Color]string
	Plain    map[string]bool
	FG       map[string]bool
	Families map[string]bool
}

// PaletteOf makes the palette the editor's frames use from a naming of
// colours (ui.ColorNames): the backgrounds and separators named bg,
// gutter, chrome, box and line are plain; text named warn, ok, bad,
// accent, dim or tab (a tab's glyph, R48) is listed; an indent guide
// (named guide) is a caret-shaped mark: "caret:guide C". families are the families text is expected
// in (Palette.Families); none names no family.
func PaletteOf(names map[port.Color]string, families ...string) Palette {
	p := Palette{
		Names: names,
		Plain: map[string]bool{"bg": true, "gutter": true, "chrome": true, "box": true, "line": true},
		FG:    map[string]bool{"warn": true, "ok": true, "bad": true, "accent": true, "dim": true, "tab": true},
	}
	if len(families) > 0 {
		p.Families = map[string]bool{}
		for _, f := range families {
			p.Families[f] = true
		}
	}
	return p
}

// FaintBelow is the contrast ratio (WCAG 2: 1 for none to 21 for black on
// white) under which text is listed as faint. Text in its background's
// colour is 1; the theme's least contrast today is about 2.8 (a keyword
// on the selection, a removed line's number on its band), which WCAG
// calls too low for body text but a reader still reads. 2 sits between,
// so that a frame changes when text becomes hard to see, not when a
// colour is retouched near the line WCAG draws.
const FaintBelow = 2.0

// Luminance is a colour's relative luminance (WCAG 2), alpha ignored.
func Luminance(c port.Color) float64 {
	lin := func(v uint32) float64 {
		x := float64(v&0xff) / 255
		if x <= 0.03928 {
			return x / 12.92
		}
		return math.Pow((x+0.055)/1.055, 2.4)
	}
	u := uint32(c)
	return 0.2126*lin(u>>24) + 0.7152*lin(u>>16) + 0.0722*lin(u>>8)
}

// Contrast is the contrast ratio of text in fg on an opaque bg: fg is
// first laid over bg by its alpha (text in a colour with no alpha is
// the background).
func Contrast(fg, bg port.Color) float64 {
	fg = over(fg, bg)
	a, b := Luminance(fg), Luminance(bg)
	if a < b {
		a, b = b, a
	}
	return (a + 0.05) / (b + 0.05)
}

// over lays fg on the opaque bg by fg's alpha.
func over(fg, bg port.Color) port.Color {
	al := uint32(fg) & 0xff
	if al == 0xff {
		return fg
	}
	mix := func(sh uint) uint32 {
		f, b := uint32(fg)>>sh&0xff, uint32(bg)>>sh&0xff
		return (f*al + b*(255-al) + 127) / 255
	}
	return port.Color(mix(24)<<24 | mix(16)<<16 | mix(8)<<8 | 0xff)
}

// faint reports whether the text of cell cannot be read on its background.
// Text on no background or a translucent one is not judged: what is under
// it is not known here.
func faint(cell *Cell) bool {
	if cell.BG&0xff != 0xff {
		return false
	}
	return Contrast(cell.FG, cell.BG) < FaintBelow
}

// faceName says how a face stands out from the base face of a grid whose
// rows are cellH tall, or "" when it does not: "Zapfino,bold,italic,x3".
func (p Palette) faceName(f port.FontSpec, cellH float32) string {
	var parts []string
	if p.Families != nil && f.Family != "" && !p.Families[f.Family] {
		parts = append(parts, strings.ReplaceAll(f.Family, " ", "_"))
	}
	switch {
	case f.Weight >= 700:
		parts = append(parts, "bold")
	case f.Weight > 0 && f.Weight <= 300:
		parts = append(parts, "light")
	}
	if f.Italic {
		parts = append(parts, "italic")
	}
	if f.Size > 0 {
		if k := scale(f.Size, cellH); k > 1 {
			parts = append(parts, fmt.Sprintf("x%d", k))
		} else if f.Size < 0.6*baseSize(cellH) {
			parts = append(parts, "small")
		}
	}
	return strings.Join(parts, ",")
}

func (p Palette) name(c port.Color) string {
	if n, ok := p.Names[c]; ok {
		return n
	}
	if c&0xff == 0xff {
		return fmt.Sprintf("#%06x", uint32(c)>>8)
	}
	return fmt.Sprintf("#%08x", uint32(c))
}

// Region is a part of the grid: rows R0..R1 and columns C0..C1, inclusive.
type Region struct{ R0, R1, C0, C1 int }

// All is the whole grid.
func (g *Grid) All() Region { return Region{0, g.Rows - 1, 0, g.Cols - 1} }

// Dump writes the grid as text: one line per row (trailing blanks
// trimmed; a wide cluster is written once and stands for two columns),
// then a line "-- legend --" and one line per row that carries something
// colour shows: "RR item item ...", where an item is
//
//	bg:NAME C0-C1    a background that is not a plain one
//	fg:NAME C0-C1    text in a colour the palette lists
//	caret:NAME C     a caret at the left edge of column C
//	bar:NAME C       a vertical bar in column C
//	rule:NAME C      a vertical line or strip taller than 1.5 rows, per row
//	under:NAME C0-C1 a line under the columns (at or near the row's bottom)
//	tick:NAME C      a mark smaller than half a cell
//	ROLE:SHAPE:NAME C0-C1  a drawn control that named itself
//	                 (port.ControlNamer: "mark:ring:accent", "checkbox:done:dim")
//	                 over the columns its shapes cover, in the row of the
//	                 line beside it; its shapes are not painted
//	face:FACE C0-C1  text in a face that stands out (Palette, faceName):
//	                 another family, bold, light, italic, x2.. (that many
//	                 times the base size), small
//	faint:NAME C0-C1 text that cannot be read on its background (contrast
//	                 under FaintBelow): NAME is the text's colour
//
// Columns and rows count from 0, the same numbers a scenario's pointer
// events use. A dump of a region keeps the grid's own row and column
// numbers in its legend.
func (g *Grid) Dump(p Palette, rg Region) string {
	var b strings.Builder
	rg.R0, rg.C0 = max(0, rg.R0), max(0, rg.C0)
	rg.R1, rg.C1 = min(g.Rows-1, rg.R1), min(g.Cols-1, rg.C1)
	for r := rg.R0; r <= rg.R1; r++ {
		b.WriteString(g.rowText(r, rg.C0, rg.C1))
		b.WriteByte('\n')
	}
	b.WriteString("-- legend --\n")
	for r := rg.R0; r <= rg.R1; r++ {
		if s := g.legend(p, r, rg.C0, rg.C1); s != "" {
			fmt.Fprintf(&b, "%02d %s\n", r, s)
		}
	}
	return b.String()
}

// RowText is the text of row r, as the dump writes it.
func (g *Grid) RowText(r int) string { return g.rowText(r, 0, g.Cols-1) }

func (g *Grid) rowText(r, c0, c1 int) string {
	var b strings.Builder
	for c := c0; c <= c1; c++ {
		cell := g.At(r, c)
		switch {
		case cell.Cont:
			// the right half of a wide cluster written already; alone (its
			// left half was painted over) it is a blank
			if c == c0 || g.At(r, c-1).Text == "" || Width(g.At(r, c-1).Text) < 2 {
				b.WriteByte(' ')
			}
		case cell.Text == "":
			b.WriteByte(' ')
		case Width(cell.Text) >= 2 && (c == c1 || !g.At(r, c+1).Cont):
			b.WriteString("…") // a wide cluster cut in half by what was painted after it
		default:
			b.WriteString(cell.Text)
		}
	}
	return strings.TrimRight(b.String(), " ")
}

type run struct {
	key    string
	c0, c1 int
}

func (g *Grid) legend(p Palette, r, c0, c1 int) string {
	var runs []run
	open := map[string]int{} // key -> index of its last run
	add := func(key string, c int) {
		if i, ok := open[key]; ok && runs[i].c1 >= c-1 {
			runs[i].c1 = max(runs[i].c1, c)
			return
		}
		runs = append(runs, run{key, c, c})
		open[key] = len(runs) - 1
	}
	for c := c0; c <= c1; c++ {
		cell := g.At(r, c)
		if cell.BG != 0 {
			if n := p.name(cell.BG); !p.Plain[n] {
				add("0bg:"+n, c)
			}
		}
		if cell.Text != "" && cell.FG != 0 {
			if n := p.name(cell.FG); p.FG[n] {
				add("1fg:"+n, c)
				for k := c + 1; k <= c1 && g.At(r, k).Cont; k++ {
					add("1fg:"+n, k)
				}
			}
		}
		if cell.Text != "" {
			// the right half of a wide cluster is listed with it
			span := func(key string) {
				add(key, c)
				for k := c + 1; k <= c1 && g.At(r, k).Cont; k++ {
					add(key, k)
				}
			}
			if fn := p.faceName(cell.Font, g.CellH); fn != "" {
				span("7face:" + fn)
			}
			if strings.TrimSpace(cell.Text) != "" && faint(cell) {
				span("8faint:" + p.name(cell.FG))
			}
		}
		for _, m := range cell.Marks {
			if m.Kind == MarkControl { // a control says what it is in any colour
				add(fmt.Sprintf("%d%s:%s", 1+int(m.Kind), m.Name, p.name(m.Color)), c)
				continue
			}
			if p.Plain[p.name(m.Color)] {
				continue // a separator in a plain colour carries nothing
			}
			add(fmt.Sprintf("%d%s:%s", 1+int(m.Kind), m.Kind, p.name(m.Color)), c)
		}
	}
	sort.SliceStable(runs, func(i, j int) bool {
		if runs[i].key[0] != runs[j].key[0] {
			return runs[i].key[0] < runs[j].key[0]
		}
		return runs[i].c0 < runs[j].c0
	})
	var parts []string
	for _, x := range runs {
		s := x.key[1:] + " " + fmt.Sprint(x.c0)
		if x.c1 != x.c0 {
			s += fmt.Sprintf("-%d", x.c1)
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, "  ")
}
