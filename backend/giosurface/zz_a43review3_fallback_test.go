package giosurface

// Third review of the fallback fix (e07517e: primary chain "family, Go").
// Each test is a finding and fails until it is fixed. No display needed;
// darwin fonts.
//
// Checked and sound (no test): emojiChar equals Emoji=Yes in emoji-data.txt
// 15.1 for every BMP code point (a superset only in U+1F000-1FAFF, where
// emojiDefault already makes the base emoji); every FE0F base of
// emoji-variation-sequences.txt is emojiPresentation with FE0F; the chain
// cache needs no invalidation (goFam is constant per renderer, the key is
// the family); installed families (Menlo, Monaco, Courier New, Helvetica,
// regular and bold) have the same ascent, descent and space advance as
// before.

import (
	"os"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// MEDIUM-LOW (new in e07517e as an "every line" behaviour). The chain's
// second family is goFam, faces[0] of the Go collection: "Go", the
// proportional face, not "Go Mono". A code font that is not installed (a
// theme or config from another machine, R32: fonts come from the host) now
// draws every line in proportional Go: at 14 px, scale 2, 'i' 6.9 device px
// and 'm' 23.3, space 7.8, instead of a 16.8 cell, so columns, alignment and the cursor grid
// of a code view are gone. Before, Gio substituted a system face on Go-only
// lines (no better); the claim "missing family resolves to Go" holds, but
// for a monospace role the useful Go is Go Mono.
func TestZZA43Review3MissingMonoFamilyKeepsAGrid(t *testing.T) {
	f := port.FontSpec{Family: "No Such Family Mono", Weight: 400, Size: 14}
	s := a43r2Warm(t, f)
	adv := func(str string) float32 {
		l := s.ShapeLine(str, []port.FontRun{{Len: len(str), Font: f}})
		return fx(l.Glyphs.(*gioGlyphs).glyphs[0].Advance)
	}
	if i, m := adv("i"), adv("m"); i != m {
		t.Errorf("missing monospace family: 'i' %.2f px, 'm' %.2f px (proportional fallback)", i, m)
	}
}

// LOW (same cause; not new: 51ffa61 gave a system face of the
// same width). In a Menlo line a rune Menlo lacks and the Go fonts
// have (ℓ U+2113, ⁄ U+2044, Ǻ U+01FA) is now consistently Go's, as
// claimed, but proportional Go's: a glyph narrower than the Menlo cell
// next to it (ℓ 9.0, ⁄ 4.7, Ǻ 18.7 vs 16.9), where Go Mono would give ~the cell (0.600 vs 0.602 em).
func TestZZA43Review3RuneMenloLacksTakesACell(t *testing.T) {
	if _, err := os.Stat("/System/Library/Fonts/Menlo.ttc"); err != nil {
		t.Skip("no Menlo: ", err)
	}
	menlo := port.FontSpec{Family: "Menlo", Weight: 400, Size: 14}
	s := a43r2Warm(t, menlo)
	for _, r := range []rune{0x2113, 0x2044, 0x01FA} {
		str := "x" + string(r)
		l := s.ShapeLine(str, []port.FontRun{{Len: len(str), Font: menlo}})
		gg := l.Glyphs.(*gioGlyphs)
		x, g := fx(gg.glyphs[0].Advance), fx(gg.glyphs[len(gg.glyphs)-1].Advance)
		if d := g - x; d < -0.1*x || d > 0.1*x {
			t.Errorf("%U in a Menlo line: advance %.1f px, Menlo cell %.1f px", r, g, x)
		}
	}
}
