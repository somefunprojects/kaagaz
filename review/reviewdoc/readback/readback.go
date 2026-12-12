// Package readback reads the review's display text back into bytes, for
// tests only: nothing in the product imports it. It is the decoder of the
// run-time checker that ruling R81 (option N) deleted, kept so that tests
// can show that the text a person sees names every byte. It shares no code
// with the encoder (review/reviewdoc/escape.go, display.HexLine): a mistake
// would have to be made twice to pass.
package readback

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// Decode turns display text back into the bytes it shows. It returns
// false for text that no byte string encodes: an unknown or malformed
// escape, an escape for something that is shown as itself, or lower-case
// or padded hexadecimal.
func Decode(s string, quoted bool) ([]byte, bool) {
	var out []byte
	for i := 0; i < len(s); {
		c := s[i]
		if c != '\\' {
			if quoted && c == '"' {
				return nil, false
			}
			r, n := utf8.DecodeRuneInString(s[i:])
			if r == utf8.RuneError && n == 1 || Unseen(r) {
				return nil, false // must have been escaped
			}
			out = append(out, s[i:i+n]...)
			i += n
			continue
		}
		if i+1 >= len(s) {
			return nil, false
		}
		switch s[i+1] {
		case '\\':
			out = append(out, '\\')
			i += 2
		case '"':
			if !quoted {
				return nil, false
			}
			out = append(out, '"')
			i += 2
		case 't':
			out = append(out, '\t')
			i += 2
		case 'x':
			if i+4 > len(s) {
				return nil, false
			}
			v, err := strconv.ParseUint(s[i+2:i+4], 16, 8)
			if err != nil || strings.ToUpper(s[i+2:i+4]) != s[i+2:i+4] {
				return nil, false
			}
			out = append(out, byte(v))
			i += 4
		case 'u':
			end := strings.IndexByte(s[i:], '}')
			if end < 4 || s[i+2] != '{' {
				return nil, false
			}
			digits := s[i+3 : i+end]
			v, err := strconv.ParseUint(digits, 16, 32)
			if err != nil || strings.ToUpper(digits) != digits || (len(digits) > 1 && digits[0] == '0') || !utf8.ValidRune(rune(v)) {
				return nil, false
			}
			out = utf8.AppendRune(out, rune(v))
			i += end + 1
		default:
			return nil, false
		}
	}
	return out, true
}

// Unseen reports whether a rune must not appear raw in review text:
// its own list, by number, of what draws nothing or draws as a
// space. It is not derived from the builder's rule.
func Unseen(r rune) bool {
	switch {
	case r == ' ' || r == '\t':
		return false
	case r < 0x20, r >= 0x7F && r <= 0xA0, r == 0xAD: // controls, DEL, C1, no-break space, soft hyphen
	case r == 0x034F, r == 0x061C, r == 0x115F, r == 0x1160, r == 0x1680, r == 0x17B4, r == 0x17B5:
	case r >= 0x180B && r <= 0x180F: // Mongolian selectors and separator
	case r >= 0x2000 && r <= 0x200F: // spaces, zero-width, directional marks
	case r >= 0x2028 && r <= 0x202F: // separators, embeddings and overrides, narrow no-break space
	case r >= 0x205F && r <= 0x206F: // space, invisible operators, isolates
	case r == 0x2800, r == 0x3000, r == 0x3164, r == 0xFEFF, r == 0xFFA0:
	case r >= 0xFE00 && r <= 0xFE0F: // variation selectors
	case r >= 0xFFF0 && r <= 0xFFFB:
	case r >= 0x1BCA0 && r <= 0x1BCA3, r >= 0x1D173 && r <= 0x1D17A:
	case r >= 0xE0000 && r <= 0xE0FFF: // tags and variation selectors
	case r >= 0xD800 && r <= 0xDFFF, r >= 0xE000 && r <= 0xF8FF, r >= 0xF0000: // surrogates, private use
	default:
		return false
	}
	return true
}

// DecodeLine decodes the text of an old or new line, after its sign,
// into the source line, terminator included.
func DecodeLine(s string) ([]byte, bool) {
	term := "\n"
	switch {
	case strings.HasSuffix(s, `\ (no newline)`) && !endsEscaped(strings.TrimSuffix(s, `\ (no newline)`)):
		s, term = strings.TrimSuffix(s, `\ (no newline)`), ""
	case strings.HasSuffix(s, `\r\n`) && !endsEscaped(strings.TrimSuffix(s, `\r\n`)):
		s, term = strings.TrimSuffix(s, `\r\n`), "\r\n"
	case strings.HasSuffix(s, `\r`) && !endsEscaped(strings.TrimSuffix(s, `\r`)):
		s, term = strings.TrimSuffix(s, `\r`), "\r"
	}
	body, ok := Decode(s, false)
	if !ok {
		return nil, false
	}
	return append(body, term...), true
}

// endsEscaped reports whether s ends in an odd number of backslashes: a
// backslash that would escape what follows.
func endsEscaped(s string) bool {
	n := 0
	for n < len(s) && s[len(s)-1-n] == '\\' {
		n++
	}
	return n%2 == 1
}

// ValidUTF8 is the checker's own reading of the rule for which whole
// content is shown as text: bytes that decode as UTF-8 throughout, with no
// surrogate and nothing past U+10FFFF (written again, not called from the builder).
func ValidUTF8(b []byte) bool {
	for i := 0; i < len(b); {
		c := b[i]
		n, lo, hi := 0, byte(0x80), byte(0xbf)
		switch {
		case c < 0x80:
			i++
			continue
		case c >= 0xc2 && c <= 0xdf:
			n = 1
		case c == 0xe0:
			n, lo = 2, 0xa0
		case c == 0xed:
			n, hi = 2, 0x9f
		case c >= 0xe1 && c <= 0xef:
			n = 2
		case c == 0xf0:
			n, lo = 3, 0x90
		case c == 0xf4:
			n, hi = 3, 0x8f
		case c >= 0xf1 && c <= 0xf3:
			n = 3
		default:
			return false
		}
		if i+n >= len(b) {
			return false
		}
		if b[i+1] < lo || b[i+1] > hi {
			return false
		}
		for k := 2; k <= n; k++ {
			if b[i+k] < 0x80 || b[i+k] > 0xbf {
				return false
			}
		}
		i += n + 1
	}
	return true
}

// HexLine decodes one line of a hex dump at offset off: the offset in
// hex (at least eight digits), two spaces, up to sixteen bytes as two
// lowercase hex digits each after a space, with one more space after the
// eighth column, padding to sixteen columns, two spaces, then the bytes
// between bars with everything outside 0x20-0x7e as a dot. It returns the
// bytes, or false if the line is anything else.
func HexLine(line string, off int) ([]byte, bool) {
	want := strconv.FormatInt(int64(off), 16)
	for len(want) < 8 {
		want = "0" + want
	}
	rest, ok := strings.CutPrefix(line, want+" ")
	if !ok {
		return nil, false
	}
	var got []byte
	for col := range 16 {
		if col == 8 {
			if rest, ok = strings.CutPrefix(rest, " "); !ok {
				return nil, false
			}
		}
		if len(rest) < 3 || rest[0] != ' ' {
			return nil, false
		}
		cell := rest[1:3]
		rest = rest[3:]
		if cell == "  " {
			continue // padding: a byte after it is refused below
		}
		if len(got) != col {
			return nil, false // a byte after padding
		}
		v, err := strconv.ParseUint(cell, 16, 8)
		if err != nil || strings.ToLower(cell) != cell {
			return nil, false
		}
		got = append(got, byte(v))
	}
	if len(got) == 0 {
		return nil, false
	}
	var col strings.Builder
	col.WriteString("  |")
	for _, c := range got {
		if c < 0x20 || c > 0x7e {
			c = '.'
		}
		col.WriteByte(c)
	}
	col.WriteString("|")
	return got, rest == col.String()
}
