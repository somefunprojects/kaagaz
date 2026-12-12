package giosurface

// emojiFamily is the family a cluster that asks for emoji presentation is
// shaped with (see renderer.ShapeLine).
const emojiFamily = "Apple Color Emoji"

// fallbackPaths are fonts Gio's system font scan does not pick up, or does
// not use for fallback, without which whole blocks draw as missing-glyph
// boxes: colour emoji, the mathematical alphanumerics (U+1D400..) and
// braille patterns, the symbols that only Apple Symbols has, and the scripts
// only the Noto fonts cover. They are tried in this order after the Go
// fonts, and each is parsed only when a line needs it (fallback.go); of the
// emoji collection only the first face. Songti, which would add CJK
// extension B, is left out (0.4 s to parse): those ideographs still draw as
// boxes.
var fallbackPaths = []string{
	"/System/Library/Fonts/Apple Color Emoji.ttc",
	"/System/Library/Fonts/Supplemental/STIXTwoMath.otf",
	"/System/Library/Fonts/Apple Braille.ttf",
	"/System/Library/Fonts/Apple Symbols.ttf",
	"/System/Library/Fonts/Hiragino Sans GB.ttc",
	"/System/Library/Fonts/Supplemental/Arial Unicode.ttf",
	"/System/Library/Fonts/Supplemental/NotoSans*",
	"/System/Library/Fonts/NotoSans*",
	"/System/Library/Fonts/Supplemental/* Sangam MN*",
	"/System/Library/Fonts/Supplemental/Kefa*",
	"/System/Library/Fonts/Supplemental/PlantagenetCherokee.ttf",
	"/System/Library/Fonts/Menlo.ttc",
	"/System/Library/Fonts/SFNS.ttf",
}
