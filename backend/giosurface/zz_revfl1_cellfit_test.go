package giosurface

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// fl-glyph review: a grapheme of code text takes whole cells whatever its
// parts are: a fallback glyph with a combining mark, an emoji ZWJ sequence,
// a flag, a text symbol with VS16. The rune after it starts on the column
// the grapheme's cells end at, and the grapheme's cluster (what the caret
// and selection use) covers exactly those cells.
func TestZZRevFL1GraphemesTakeWholeCells(t *testing.T) {
	cases := []struct {
		g     string
		cells int
	}{
		{"▶́", 1},    // fallback arrow + combining acute
		{"✓̈", 1},    // fallback check + combining diaeresis
		{"e⃝", 1},    // enclosing circle (in no code face)
		{"─̲", 1},    // box drawing + combining low line
		{"ก่", 1},    // Thai + tone mark
		{"中́", 2},    // wide + combining
		{"👨‍👩‍👧", 2}, // ZWJ family
		{"🇯🇵", 2},    // flag
		{"☺️", 2},    // text default + VS16
		{"👍🏽", 2},    // skin tone
	}
	for _, c := range cellCases(t) {
		s := c.renderer(t)
		f := c.font
		cell := float64(s.ShapeLine(" ", []port.FontRun{{Len: 1, Font: f}}).Width)
		for _, k := range cases {
			if !c.sys && strings.ContainsFunc(k.g, func(r rune) bool { return r >= 0x1F000 || r == 0xFE0F }) {
				continue // no emoji face with the Go fonts only
			}
			str := "a" + k.g + "x"
			l := s.ShapeLine(str, []port.FontRun{{Len: len(str), Font: f}})
			where := fmt.Sprintf("%s: %q", c.name, k.g)
			var gx, gadv, xx float64
			found := 0
			for _, cl := range l.Clusters {
				switch int(cl.Byte) {
				case 1:
					gx, gadv = float64(cl.X), float64(cl.Adv)
					found++
					if int(cl.Len) != len(k.g) {
						t.Errorf("%s: cluster at 1 is %d bytes, want the grapheme's %d", where, cl.Len, len(k.g))
					}
				case 1 + len(k.g):
					xx = float64(cl.X)
					found++
				}
			}
			if found != 2 {
				t.Errorf("%s: clusters %+v", where, l.Clusters)
				continue
			}
			if math.Abs(gx-cell) > 0.02 {
				t.Errorf("%s: grapheme starts at %.2f, want %.2f", where, gx, cell)
			}
			if math.Abs(xx-float64(1+k.cells)*cell) > 0.02 {
				t.Errorf("%s: the x after it starts at %.2f (%.2f cells), want column %d", where, xx, xx/cell, 1+k.cells)
			}
			if math.Abs(gadv-float64(k.cells)*cell) > 0.02 {
				t.Errorf("%s: grapheme advance %.2f (%.2f cells), want %d cells", where, gadv, gadv/cell, k.cells)
			}
		}
	}
}
