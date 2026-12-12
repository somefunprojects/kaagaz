package giosurface

// Second review of the fallback fix (2a4d5e2, 51ffa61). Each test is a
// finding and fails until it is fixed. No display needed; darwin fonts.

import (
	"os"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

func a43r2Warm(t *testing.T, f port.FontSpec) *renderer {
	t.Helper()
	a43Darwin(t)
	s := newRenderer(true)
	s.setScale(2)
	w := "日本 ▶ 😀 한국어 العربية 🂡 ═"
	s.ShapeLine(w, []port.FontRun{{Len: len(w), Font: f}})
	return s
}

// LOW-MEDIUM (new in 2a4d5e2; passes at a7fff27). A part names ", Go"
// (fallbackTail) only when one of its runes needs a fallback *file*;
// fallbackFor is -1 for a rune the Go fonts have, assuming the run's own
// family is Go's. With a system family (embed's documented "Menlo"), a rune
// Menlo lacks and Go has (ℓ U+2113, ⁄ U+2044, Ǻ U+01FA) is now resolved by
// go-text's substitution over Gio's system index: a face Gio parses itself
// (the heap cost fbFamily rules out) and a different glyph and width
// (ℓ: 9.0 px vs Menlo's 16.9 cell). Before, famTail sent it to Go.
func TestZZA43Review2RunesTheFamilyLacksComeFromGo(t *testing.T) {
	if _, err := os.Stat("/System/Library/Fonts/Menlo.ttc"); err != nil {
		t.Skip("no Menlo: ", err)
	}
	menlo := port.FontSpec{Family: "Menlo", Weight: 400, Size: 14}
	s := a43r2Warm(t, menlo)
	coll := collectionOf(s)
	for _, r := range []rune{0x2113, 0x2044, 0x01FA} {
		str := "x" + string(r)
		l := s.ShapeLine(str, []port.FontRun{{Len: len(str), Font: menlo}})
		gg := l.Glyphs.(*gioGlyphs)
		x, g := gg.glyphs[0], gg.glyphs[len(gg.glyphs)-1]
		menloDrew := g.Advance == x.Advance
		if idx := int(uint64(g.ID) >> 48); idx >= len(coll) && !menloDrew {
			t.Errorf("%U in a Menlo line: drawn from a system file Gio resolved (advance %.1f, Menlo cell %.1f), though the Go fonts have it",
				r, fx(g.Advance), fx(x.Advance))
		}
	}
}

// LOW (same cause, new in 2a4d5e2). With a family that is not installed
// (a config written on another machine), a line Go fully covers names no
// tail and Gio substitutes a system face; a line that needs any fallback
// file names ", Go" and gets Go. The same ASCII text then has a different
// width on different lines: "mmmm" 27.2 px per m, "mmmm日" 23.3 px.
// At a7fff27 every line got Go once fallbacks were loaded.
func TestZZA43Review2ASCIIWidthDoesNotDependOnTheRestOfTheLine(t *testing.T) {
	f := port.FontSpec{Family: "No Such Family Mono", Weight: 400, Size: 14}
	s := a43r2Warm(t, f)
	adv := func(str string) float32 {
		l := s.ShapeLine(str, []port.FontRun{{Len: len(str), Font: f}})
		return fx(l.Glyphs.(*gioGlyphs).glyphs[0].Advance)
	}
	if a, b := adv("mmmm"), adv("mmmm日"); a != b {
		t.Errorf("'m' is %.2f px in %q and %.2f px in %q (same font)", a, "mmmm", b, "mmmm日")
	}
}

// LOW. emojiPresentation takes U+FE0F anywhere as emoji, but VS16 selects
// emoji only after a character with an emoji variation sequence (UTS #51,
// emoji-variation-sequences.txt; ED-9a). "x" + U+FE0F (a stray selector,
// e.g. from text copied out of a chat) becomes an emoji part whose family
// list is the emoji face alone (fallbackTail skips ASCII): the x is drawn
// from a system file Gio parses itself, at another width (16.6 vs 16.8).
func TestZZA43Review2VS16OnALetterStaysText(t *testing.T) {
	s := a43r2Warm(t, testFont)
	str := "x️"
	for _, p := range s.emojiParts(str) {
		if p.emoji {
			t.Errorf("%+q: an emoji part %v; x has no emoji presentation", str, p)
		}
	}
	for _, g := range a43Shape(t, s, str) {
		if g.r == 'x' && g.adv > 0 && (!g.ours || g.fam != "Go Mono") {
			t.Errorf("%+q: x drawn from %q (ours %v, adv %.1f), not Go Mono", str, g.fam, g.ours, g.adv)
		}
	}
}
