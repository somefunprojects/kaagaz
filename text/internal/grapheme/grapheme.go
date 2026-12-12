// Package grapheme answers, for the text engine, the two questions about
// characters it needs: whether a seam between two texts falls inside one
// user-perceived character (a grapheme cluster), and whether it falls
// inside one word.
package grapheme

import (
	"unicode"
	"unicode/utf8"
)

// Joined reports whether text a followed by text b meets inside one
// grapheme cluster: whether a user-perceived character would straddle the
// seam (a letter and a combining accent the other actor added, a ZWJ emoji
// sequence, a flag, a Hangul syllable, CR LF). It applies the "do not
// break" rules of Unicode's extended grapheme clusters (UAX #29, GB3,
// GB6-GB9a, GB11, GB12-13) to the two runes at the seam, with these
// approximations, since the standard library has no Grapheme_Cluster_Break
// table:
//
//   - Extend is the general categories Mn and Me, ZWNJ, emoji modifiers,
//     variation selectors and tag characters; SpacingMark is Mc;
//   - GB11 (ZWJ before a pictograph) is taken as any ZWJ at the end of a;
//   - GB12-13 (regional indicators pair up) ignores the parity of earlier
//     indicators: two indicators at the seam are joined;
//   - GB9b (Prepend) is not applied.
func Joined(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	x, _ := utf8.DecodeLastRuneInString(a)
	y, _ := utf8.DecodeRuneInString(b)
	switch {
	case x == '\r' && y == '\n': // GB3
		return true
	case extend(y) || y == zwj || unicode.Is(unicode.Mc, y): // GB9, GB9a
		return true
	case x == zwj: // GB11, approximately
		return true
	case regional(x) && regional(y): // GB12-13, approximately
		return true
	}
	return hangulJoins(x, y) // GB6-8
}

const zwj = '‍'

func extend(r rune) bool {
	return unicode.In(r, unicode.Mn, unicode.Me) ||
		r == '‌' || // ZWNJ
		r >= 0x1F3FB && r <= 0x1F3FF || // emoji modifiers
		r >= 0xFE00 && r <= 0xFE0F || r >= 0xE0100 && r <= 0xE01EF || // variation selectors
		r >= 0xE0020 && r <= 0xE007F // tags
}

func regional(r rune) bool { return r >= 0x1F1E6 && r <= 0x1F1FF }

// Hangul jamo and syllable classes (Hangul_Syllable_Type).
func hangulL(r rune) bool { return r >= 0x1100 && r <= 0x115F || r >= 0xA960 && r <= 0xA97C }
func hangulV(r rune) bool { return r >= 0x1160 && r <= 0x11A7 || r >= 0xD7B0 && r <= 0xD7C6 }
func hangulT(r rune) bool { return r >= 0x11A8 && r <= 0x11FF || r >= 0xD7CB && r <= 0xD7FB }
func hangulLV(r rune) bool {
	return r >= 0xAC00 && r <= 0xD7A3 && (r-0xAC00)%28 == 0
}
func hangulLVT(r rune) bool { return r >= 0xAC00 && r <= 0xD7A3 && (r-0xAC00)%28 != 0 }

func hangulJoins(x, y rune) bool {
	switch {
	case hangulL(x): // GB6
		return hangulL(y) || hangulV(y) || hangulLV(y) || hangulLVT(y)
	case hangulLV(x) || hangulV(x): // GB7
		return hangulV(y) || hangulT(y)
	case hangulLVT(x) || hangulT(x): // GB8
		return hangulT(y)
	}
	return false
}

// Word reports whether r belongs in a word: a letter, a digit, a mark or
// '_'. Marks count so that a base letter and its combining accents are one
// run.
func Word(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r)
}

// SameWord reports whether a followed by b meets inside one word (a
// maximal run of Word runes) or inside one grapheme cluster.
func SameWord(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	x, _ := utf8.DecodeLastRuneInString(a)
	y, _ := utf8.DecodeRuneInString(b)
	return Joined(a, b) || Word(x) && Word(y)
}
