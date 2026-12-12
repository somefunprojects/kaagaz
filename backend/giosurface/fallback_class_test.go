package giosurface

import (
	"os"
	"runtime"
	"testing"

	"gioui.org/font"
	fontapi "github.com/go-text/typesetting/font"
	"github.com/go-text/typesetting/fontscan"

	"github.com/somefunprojects/kaagaz/port"
)

// fallbackClass is every kind of rune the code font may lack, each to be
// drawn from a face that has it. text marks symbols that are text by
// default (Unicode Emoji_Presentation=No): drawn as outlines, never as the
// colour emoji that the emoji font also has for some of them. U+25B6 drew
// as the grey "play button" emoji on README.md line 12 (2026-11-20).
var fallbackClass = []struct {
	kind, str string
	text      bool // must not be a colour bitmap
	emoji     bool // must be a colour bitmap (where an emoji font is loaded)
}{
	{"arrows", "←→↑↓▶◀➜⇒", true, false},
	{"readme line 12", "you edit a block ──▶ commit locally ──▶ [Send]", true, false},
	{"geometric", "■□●○◆★▲▼◇△", true, false},
	{"text symbols the emoji font also has", "▪▫☺☹♠♣♥♦☀☁✔✖", true, false},
	{"box drawing", "┌─┬┐│├┼┤└┴┘═║╔╗╭╮╯╰", true, false},
	{"cjk", "日本語中文かなカナ", false, false},
	{"hangul", "한국어", false, false},
	{"arabic", "العربية", false, false},
	{"hebrew", "עברית", false, false},
	{"emoji", "😀👍🏽🚀", false, true},
	{"emoji by default in the BMP", "⌚☕⭐✅❌", false, true},
	{"combining", "é ǟ Z͑ͫ̓ ñ a̧", false, false},
}

// Every row resolves each rune to a face that has it (no .notdef glyph),
// on the shaping path both the window and the embedded view use
// (renderer.ShapeLine). On macOS the fonts are known; elsewhere a row that
// no installed font covers is skipped. Where an emoji font is loaded
// (macOS), text symbols are outlines and emoji are colour bitmaps, and
// every glyph comes from the collection the renderer built (Gio did not
// parse a system file of its own, which would cost memory).
func TestFallbackClassResolvesEveryRune(t *testing.T) {
	darwin := runtime.GOOS == "darwin"
	if darwin {
		if _, err := os.Stat(fallbackPaths[0]); err != nil {
			t.Skip("system fonts not at their usual place: ", err)
		}
	}
	s := newRenderer(true)
	s.setScale(2)
	for _, row := range fallbackClass {
		t.Run(row.kind, func(t *testing.T) {
			l := s.ShapeLine(row.str, []port.FontRun{{Len: len(row.str), Font: testFont}})
			gg := l.Glyphs.(*gioGlyphs)
			runeAt := func(i int) rune { return []rune(row.str[gg.byteOf[i]:])[0] }
			for i, g := range gg.glyphs {
				if uint64(g.ID)&(1<<32-1) != 0 {
					continue
				}
				r := runeAt(i)
				if !darwin && !systemHas(r) {
					t.Skipf("no installed font covers %U here: install e.g. the Noto fonts to run this row", r)
				}
				t.Errorf("%U %q: missing-glyph box", r, r)
			}
			if emojiFamily == "" {
				return // no emoji font of ours: presentation is the system's
			}
			coll := collectionOf(s)
			for i, g := range gg.glyphs {
				r := runeAt(i)
				idx, gid := int(uint64(g.ID)>>48), fontapi.GID(uint64(g.ID)&(1<<32-1))
				if idx >= len(coll) {
					// Gio's own system scan, the last resort, is right only
					// for a rune no fallback file of ours has.
					fallback.Lock()
					ours := fallbackFor(r, false)
					fallback.Unlock()
					if ours >= 0 {
						t.Errorf("%U %q: drawn from a system file Gio parsed itself, not from fallback file %d", r, r, ours)
					}
					continue
				}
				_, bitmap := coll[idx].Face.Face().GlyphData(gid).(fontapi.GlyphBitmap)
				if row.text && bitmap {
					t.Errorf("%U %q is text by default but drew as a colour emoji", r, r)
				}
				if row.emoji && !bitmap {
					t.Errorf("%U %q is emoji by default but drew as text from %s", r, r, coll[idx].Font.Typeface)
				}
			}
		})
	}
}

// collectionOf is the collection s's current shaper was built with, in
// Gio's face index order (the high 16 bits of a text.GlyphID).
func collectionOf(s *renderer) []font.FontFace {
	fb, _ := fallbackFaces(s.fbHave)
	g := goFaces()
	return append(g[:len(g):len(g)], fb...)
}

// systemHas reports whether any installed font has r.
func systemHas(r rune) bool {
	fm := fontscan.NewFontMap(nil)
	dir, _ := os.UserCacheDir()
	if fm.UseSystemFonts(dir) != nil {
		return false
	}
	f := fm.ResolveFace(r)
	if f == nil {
		return false
	}
	_, ok := f.NominalGlyph(r)
	return ok
}
