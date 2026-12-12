package giosurface

import (
	"os"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// notdef counts the glyphs of str that are the font's missing-glyph box.
func notdef(s *renderer, str string) (missing, glyphs int, width float32) {
	l := s.ShapeLine(str, []port.FontRun{{Len: len(str), Font: testFont}})
	gg := l.Glyphs.(*gioGlyphs)
	for _, g := range gg.glyphs {
		if uint64(g.ID)&(1<<32-1) == 0 {
			missing++
		}
	}
	return missing, len(gg.glyphs), l.Width
}

// With system fonts, text of the kinds people paste into code and prose has
// glyphs: no missing-glyph boxes. The list is by kind, several of each;
// what is known not to be covered is listed in the skip below.
func TestFallbackFontsLeaveNoBoxes(t *testing.T) {
	if _, err := os.Stat(fallbackPaths[0]); err != nil {
		t.Skip("system fonts not at their usual place: ", err)
	}
	s := newRenderer(true)
	s.setScale(2)
	for kind, str := range map[string]string{
		"keycaps":            "0️⃣1️⃣9️⃣#️⃣*️⃣",
		"emoji presentation": "❤️©️®️™️☺️✔️",
		"emoji sequences":    "😀👍🏽👨‍👩‍👧‍👦🇳🇱🏳️‍🌈🧑🏿‍🚀",
		"math script":        "𝒜𝓑𝔠𝔸𝕫𝖆𝗔𝘈𝙰𝚊",
		"math digits":        "𝟎𝟘𝟙𝟚𝟢𝟬𝟶",
		"math greek":         "𝚨𝛂𝛼𝜶𝝰",
		"math operators":     "∑∫√∞≠≤≥→⇒∀∃∈∉⊂⊆∧∨⊕⊗",
		"letterlike":         "ℝℂℕℤℚℏ℃№",
		"arrows":             "←↑→↓↔⇐⇒⟶⟵↩",
		"technical":          "⌘⌥⇧⌃⏎⌫⎋␣",
		"box drawing":        "┌─┬┐│├┼┤└┴┘═║╔╗",
		"blocks":             "▀▄█░▒▓",
		"braille":            "⠁⠿⡀⣿",
		"dingbats":           "✓✗✦❯➜",
		"geometric":          "■□▲△●○◆◇",
		"greek cyrillic":     "Ελληνικά Русский",
		"hebrew arabic":      "עברית العربية",
		"indic":              "हिन्दी বাংলা தமிழ் తెలుగు ಕನ್ನಡ ગુજરાતી ଓଡ଼ିଆ",
		"southeast asian":    "ไทย မြန်မာ ខ្មែរ ລາວ",
		"cjk":                "日本語 中文 한국어 かな カナ",
		"fullwidth":          "ＡＢＣ　全角 ｶﾀｶﾅ",
		"other scripts":      "ქართული Հայերեն አማርኛ ᏣᎳᎩ",
		"combining":          "é ǟ Z͑ͫ̓ ñ",
		"punctuation":        "“”‘’…–—‹›«»•·",
		"currency":           "€£¥₹₽₿¢",
		"superscripts":       "x²y³ⁿ₀₁₂",
	} {
		if n, total, _ := notdef(s, str); n > 0 {
			t.Errorf("%s: %d of %d glyphs of %q are missing-glyph boxes", kind, n, total, str)
		}
	}
	// a keycap is one emoji cell, not a digit and a loose keycap side by side
	_, _, emoji := notdef(s, "😀")
	if _, g, w := notdef(s, "1️⃣"); w != emoji || g > 2 {
		t.Errorf("keycap: %d glyphs %.1f px wide, an emoji is %.1f", g, w, emoji)
	}
	// Known gaps, so that a fix shows up here: CJK extension B and later
	// (no installed font is cheap to load), and scripts without a system font.
	if n, _, _ := notdef(s, "𠀀𠜎"); n == 0 {
		t.Log("CJK extension B is now covered: update the note in emoji_darwin.go")
	}
}
