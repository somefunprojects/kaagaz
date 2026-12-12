package reviewdoc

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/review/bytetext"
)

// The display encoding. Review text shows bytes that a reader marks, so two
// different byte strings must never give the same text, and nothing that
// draws as nothing, or as an ordinary space, may pass unescaped.
//
// A byte string is encoded token by token:
//
//	\\        the backslash itself
//	\"        a double quote, inside a quoted value only
//	\t        a tab in the trailing run of spaces and tabs
//	\x20      a space in that trailing run
//	a tab     a tab inside the line is itself, the file's byte (ruling B-d):
//	          every drawer of review text draws it as a visible tab mark
//	\xHH      a byte that is not part of a valid UTF-8 sequence
//	\u{H..}   a valid rune that is not visible (see visible), or a letter
//	          of a minority script inside a word of mixed scripts (see
//	          lookAlikes)
//	the rune  anything else
//
// A line of old or new bytes then ends with its terminator: nothing for
// "\n", \r\n for CR LF, \r for a lone CR, and "\ (no newline)" for a last
// line without one. A backslash in the bytes is always doubled, so none of
// these can be produced by content: the encoding is injective, and the
// tests decode it with their own decoder (zz_r81n_bytes_test.go). (Why the other
// escaping functions of the repository cannot stand in for it:
// internal/display's package comment.)

const (
	markCRLF  = `\r\n`
	markCR    = `\r`
	markNoEOL = `\ (no newline)`
)

// visible reports whether r is shown as itself. Everything else is shown
// as \u{...}: whatever internal/display's one rule calls unsafe to show
// (display.Unsafe: controls, format characters, private-use, unassigned,
// line and paragraph separators, default-ignorables such as the Hangul
// fillers and the combining grapheme joiner, variation selectors,
// look-alikes of "/" and "\"), and, for this encoding's own reason (a
// reader marks bytes and must see each one), every space but U+0020 and
// the blank braille pattern. Tab and space are shown, except in the
// trailing run (encode).
func visible(r rune) bool {
	switch {
	case r == '\t' || r == ' ':
		return true
	case display.Unsafe(r), !unicode.IsPrint(r), r == 0x2800:
		return false
	}
	return true
}

// encode returns the display encoding of b. quoted also escapes double
// quotes, for a value shown between them.
func encode(b []byte, quoted bool) string {
	// The trailing run of spaces and tabs starts at trail.
	trail := len(b)
	for trail > 0 && (b[trail-1] == ' ' || b[trail-1] == '\t') {
		trail--
	}
	odd := lookAlikes(b)
	if trail == len(b) && odd == nil && asIs(b, quoted, false) {
		return string(b)
	}
	const hex = "0123456789ABCDEF"
	var out strings.Builder
	prev := rune(0)
	for i := 0; i < len(b); {
		r, n := utf8.DecodeRune(b[i:])
		before := prev
		prev = r
		switch {
		case r == utf8.RuneError && n == 1:
			out.WriteString(`\x`)
			out.WriteByte(hex[b[i]>>4])
			out.WriteByte(hex[b[i]&15])
		case r == '\\':
			out.WriteString(`\\`)
		case quoted && r == '"':
			out.WriteString(`\"`)
		case i >= trail && r == '\t':
			out.WriteString(`\t`)
		case i >= trail && r == ' ':
			out.WriteString(`\x20`)
		case r == '\t':
			out.WriteByte('\t')
		case !visible(r) || odd[i] || display.UnsafeAfter(before, r):
			out.WriteString(`\u{`)
			out.WriteString(strings.ToUpper(strconvHex(r)))
			out.WriteByte('}')
		default:
			out.Write(b[i : i+n])
		}
		i += n
	}
	return out.String()
}

// asIs reports whether encode shows every rune of b as itself, but for
// look-alikes and trailing blanks, which the caller checks; with
// backslash, a backslash (shown doubled) counts as shown as itself.
func asIs(b []byte, quoted, backslash bool) bool {
	prev := rune(0)
	for i := 0; i < len(b); {
		r, n := utf8.DecodeRune(b[i:])
		if (r == utf8.RuneError && n == 1) || r == '\\' && !backslash || (quoted && r == '"') || r != '\t' && r != '\\' && (!visible(r) || display.UnsafeAfter(prev, r)) {
			return false
		}
		prev = r
		i += n
	}
	return true
}

// ownBytes reports whether encode shows line (no terminator, no trailing
// blanks) as the file's own bytes but for doubling its backslashes: a
// drawer of the file's own lines shows exactly what the document says.
func ownBytes(line []byte) bool {
	return TrailStart(line) == len(line) && lookAlikes(line) == nil && asIs(line, false, true)
}

// Cause is why a line, or a line hunk, is not shown as the file's own
// bytes (a drawer names it; the words are the drawer's).
type Cause uint8

const (
	ShownAsIs      Cause = iota // Exact or Trail; the ending kept
	Hidden                      // a hidden character (\u{...})
	LookAlike                   // a look-alike letter in a word of mixed scripts
	InvalidUTF8                 // a byte not of valid UTF-8 (\xHH, a hex dump)
	LoneCR                      // a "\r" that does not end a line with "\n"
	EndingsChanged              // CR LF and LF mixed in a line hunk
	FinalNewline                // a last line's newline put in or taken out
)

// LineCause says why line l of side (the part's Old or New the line is
// of) is not shown as the file's own bytes; ShownAsIs for a line that is
// Exact or Trail.
func LineCause(l Line, side []byte) Cause {
	if l.Hex {
		return InvalidUTF8
	}
	if l.Exact || l.Trail || l.Off < 0 || l.Off+l.Len > len(side) {
		return ShownAsIs
	}
	line := side[l.Off : l.Off+l.Len]
	if bytetext.LineEOL(line) == bytetext.CR {
		return LoneCR
	}
	body := bytetext.TrimEOL(line)
	body = body[:TrailStart(body)]
	switch {
	case !utf8.Valid(body):
		return InvalidUTF8
	case lookAlikes(body) != nil:
		return LookAlike
	}
	return Hidden
}

// lookAlikes returns the byte offsets of the letters to escape because they
// sit in a word of mixed scripts (ruling R14: look-alike characters are
// escaped visibly). A word is a run of letters, marks, digits and '_'. In a
// word whose letters belong to more than one of the look-alike scripts
// (scriptOrder), every such letter not of the word's main script (the one
// with most letters; a tie goes to the script first in scriptOrder) is
// escaped: a Cyrillic а in "аdmin" reads \u{430}dmin, and a Latin o in a
// Cyrillic word is escaped likewise. Words of one script, Cyrillic and
// Greek included, are shown as they are, and so are letters of other
// scripts (Han beside kana or beside Latin is ordinary writing). Nil when
// there is nothing to escape.
func lookAlikes(b []byte) map[int]bool {
	var odd map[int]bool
	for i := 0; i < len(b); {
		r, n := utf8.DecodeRune(b[i:])
		if !wordRune(r, n) {
			i += n
			continue
		}
		start, ascii := i, true
		for i < len(b) {
			r, n := utf8.DecodeRune(b[i:])
			if !wordRune(r, n) {
				break
			}
			if r >= utf8.RuneSelf {
				ascii = false
			}
			i += n
		}
		if ascii {
			continue
		}
		main, mixed := mainScript(b[start:i])
		if !mixed {
			continue
		}
		for j := start; j < i; {
			r, n := utf8.DecodeRune(b[j:])
			if s := script(r); s != "" && s != main {
				if odd == nil {
					odd = make(map[int]bool)
				}
				odd[j] = true
			}
			j += n
		}
	}
	return odd
}

// firstLookAlike returns the first letter of b that lookAlikes escapes.
func firstLookAlike(b []byte) (rune, bool) {
	odd := lookAlikes(b)
	for i := 0; odd != nil && i < len(b); {
		r, n := utf8.DecodeRune(b[i:])
		if odd[i] {
			return r, true
		}
		i += n
	}
	return 0, false
}

func wordRune(r rune, n int) bool {
	if r == utf8.RuneError && n == 1 {
		return false
	}
	return r == '_' || unicode.IsLetter(r) || unicode.IsMark(r) || unicode.IsDigit(r)
}

// mainScript returns the script of most letters of word, and whether its
// letters belong to more than one script.
func mainScript(word []byte) (string, bool) {
	count := make(map[string]int, 2)
	for _, r := range string(word) {
		if s := script(r); s != "" {
			count[s]++
		}
	}
	if len(count) < 2 {
		return "", false
	}
	best := ""
	for _, s := range scriptOrder {
		if c := count[s]; c > 0 && (best == "" || c > count[best]) {
			best = s
		}
	}
	return best, true
}

// scriptOrder lists the alphabetic scripts whose letters pass for one
// another's (Unicode's confusables are mostly among these); its order
// breaks ties.
var scriptOrder = []string{"Latin", "Cyrillic", "Greek", "Armenian", "Cherokee", "Coptic",
	"Georgian", "Lisu", "Canadian_Aboriginal", "Tifinagh", "Glagolitic", "Old_Italic"}

// script returns which of scriptOrder a letter belongs to, or "" for
// anything else (digits, marks, '_', letters of other scripts).
func script(r rune) string {
	if !unicode.IsLetter(r) {
		return ""
	}
	if r < utf8.RuneSelf {
		return "Latin"
	}
	for _, s := range scriptOrder {
		if unicode.Is(unicode.Scripts[s], r) {
			return s
		}
	}
	return ""
}

func strconvHex(r rune) string {
	const digits = "0123456789abcdef"
	if r == 0 {
		return "0"
	}
	var buf [8]byte
	i := len(buf)
	for v := uint32(r); v > 0; v >>= 4 {
		i--
		buf[i] = digits[v&15]
	}
	return string(buf[i:])
}

// escape is encode for a string shown bare.
func escape(s string) string { return encode([]byte(s), false) }

// token is encode for a fact shown as one word of a line: bare when it is
// made only of characters that cannot be mistaken for the line's own
// punctuation, otherwise between double quotes.
func token(s string) string {
	bare := s != ""
	for i := 0; bare && i < len(s); i++ {
		c := s[i]
		bare = c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
			strings.IndexByte("._/+-@:,%", c) >= 0
	}
	if bare {
		return s
	}
	return `"` + encode([]byte(s), true) + `"`
}
