package giosurface

// Review of 43264dd (font fallback follows our file choice). Each test is a
// finding and fails until it is fixed. No display needed; darwin fonts.

import (
	"os"
	"strings"
	"testing"

	fontapi "github.com/go-text/typesetting/font"

	"github.com/somefunprojects/kaagaz/port"
)

type a43Glyph struct {
	r      rune
	ours   bool // from the collection the renderer built
	bitmap bool // a colour bitmap
	fam    string
	adv    float32
}

func a43Shape(t *testing.T, s *renderer, str string) []a43Glyph {
	t.Helper()
	l := s.ShapeLine(str, []port.FontRun{{Len: len(str), Font: testFont}})
	gg := l.Glyphs.(*gioGlyphs)
	coll := collectionOf(s)
	var out []a43Glyph
	for i, g := range gg.glyphs {
		idx, gid := int(uint64(g.ID)>>48), fontapi.GID(uint64(g.ID)&(1<<32-1))
		a := a43Glyph{r: []rune(str[gg.byteOf[i]:])[0], adv: fx(g.Advance)}
		if idx < len(coll) {
			a.ours, a.fam = true, string(coll[idx].Font.Typeface)
			_, a.bitmap = coll[idx].Face.Face().GlyphData(gid).(fontapi.GlyphBitmap)
		}
		out = append(out, a)
	}
	return out
}

func a43Darwin(t *testing.T) {
	if emojiFamily == "" {
		t.Skip("no emoji font of ours on this platform")
	}
	if _, err := os.Stat(fallbackPaths[0]); err != nil {
		t.Skip("system fonts not at their usual place: ", err)
	}
}

// MEDIUM (not new: fails the same before 43264dd, whose emoji-by-default
// rule does not reach it). An emoji modifier sequence is emoji presentation (UTS #51 ED-13,
// fully-qualified without U+FE0F: "261D 1F3FD" is RGI). emojiParts makes a
// cluster an emoji part only when it holds U+FE0F/U+20E3 or *starts* with an
// Emoji_Presentation rune, so a text-default base with a skin tone stays
// text: the base comes out as an outline from STIX/Arial Unicode and the
// modifier as a separate colour swatch beside it (two glyphs, two cells).
func TestZZA43ReviewModifierSequenceIsOneEmoji(t *testing.T) {
	a43Darwin(t)
	s := newRenderer(true)
	s.setScale(2)
	for _, str := range []string{"☝🏽", "✌🏻", "✍🏿", "⛹🏻"} {
		var drawn []a43Glyph
		for _, g := range a43Shape(t, s, str) {
			if g.adv > 0 {
				drawn = append(drawn, g)
			}
		}
		if len(drawn) != 1 || !drawn[0].bitmap {
			t.Errorf("%q: want one colour emoji glyph, got %d drawn glyphs %+v", str, len(drawn), drawn)
		}
	}
}

// LOW. Same cause for a minimally-qualified ZWJ sequence (no U+FE0F after a
// text-default first rune), as typed by many keyboards and tools: heart on
// fire draws as an outline heart and a separate fire emoji.
func TestZZA43ReviewZWJWithTextDefaultBaseIsOneEmoji(t *testing.T) {
	a43Darwin(t)
	s := newRenderer(true)
	s.setScale(2)
	str := "❤‍🔥"
	var drawn []a43Glyph
	for _, g := range a43Shape(t, s, str) {
		if g.adv > 0 {
			drawn = append(drawn, g)
		}
	}
	if len(drawn) != 1 || !drawn[0].bitmap {
		t.Errorf("%q: want one colour emoji glyph, got %+v", str, drawn)
	}
}

// LOW-MEDIUM (not new in 43264dd, which fails the same before it). A
// cluster that starts with an emoji-by-default rune is an emoji part,
// shaped with only the emoji family (params adds no famTail for it). A
// combining mark in it that the emoji face lacks is resolved by go-text's
// substitution pass over Gio's system index, not from our loaded faces
// (STIX Two Math has U+0303): Gio parses a system file of its own, the heap
// cost fbFamily was meant to rule out.
func TestZZA43ReviewMarkOnEmojiStaysInOurFaces(t *testing.T) {
	a43Darwin(t)
	s := newRenderer(true)
	s.setScale(2)
	for _, str := range []string{"⭐̃", "😀́"} {
		for _, g := range a43Shape(t, s, str) {
			fallback.Lock()
			ours := fallbackFor(g.r, false)
			fallback.Unlock()
			if !g.ours && ours >= 0 {
				t.Errorf("%q: %U drawn from a system file Gio parsed itself, though fallback file %d has it", str, g.r, ours)
			}
		}
	}
}

// LOW (cost; new in 43264dd: 41 allocations before). Once any fallback file is loaded, every run (plain ASCII
// code included) carries ", Go, <every loaded family>" (famTail): Gio
// re-parses the family list and go-text rebuilds its candidates over the
// whole system index for each uncached line. Measured (benchmark, unique
// lines): an ASCII line went from 65 to 113 allocations and ~17 to ~25 us
// per shape-cache miss. An ASCII
// run needs no fallback family at all.
func TestZZA43ReviewASCIILineCostUnchangedByFallbacks(t *testing.T) {
	a43Darwin(t)
	shapeN := func(s *renderer) float64 {
		n := 0
		return testingAllocs(func() {
			n++
			str := "\tx := f(" + strings.Repeat("a", n%50) + ") + g(y, z) // comment"
			s.ShapeLine(str, []port.FontRun{{Len: len(str), Font: testFont}})
		})
	}
	cold := newRenderer(true)
	cold.setScale(2)
	cold.ShapeLine("x", []port.FontRun{{Len: 1, Font: testFont}})
	warm := newRenderer(true)
	warm.setScale(2)
	w := "日本 ▶ 😀 한국어 العربية 🂡 ═"
	warm.ShapeLine(w, []port.FontRun{{Len: len(w), Font: testFont}})
	c, h := shapeN(cold), shapeN(warm)
	t.Logf("allocs per ASCII line: no fallback loaded %.0f, fallbacks loaded %.0f", c, h)
	if h > c*1.2 {
		t.Errorf("an ASCII line costs %.0f allocations with fallbacks loaded, %.0f without: famTail rides on runs that need no fallback", h, c)
	}
}

func testingAllocs(f func()) float64 { return testing.AllocsPerRun(200, f) }
