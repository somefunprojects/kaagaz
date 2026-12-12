package bytetext

// EOL is a line terminator.
type EOL uint8

const (
	NoEOL EOL = iota // the last line of a text without a final newline
	LF               // "\n"
	CRLF             // "\r\n"
	CR               // a lone "\r"
)

// Len returns the length of the terminator in bytes.
func (e EOL) Len() int {
	switch e {
	case LF, CR:
		return 1
	case CRLF:
		return 2
	}
	return 0
}

// LineEOL returns the terminator at the end of line, which must be a line as
// returned by Text.Line.
func LineEOL(line []byte) EOL {
	n := len(line)
	switch {
	case n == 0:
		return NoEOL
	case line[n-1] == '\n':
		if n >= 2 && line[n-2] == '\r' {
			return CRLF
		}
		return LF
	case line[n-1] == '\r':
		return CR
	}
	return NoEOL
}

// TrimEOL returns line without its terminator.
func TrimEOL(line []byte) []byte {
	return line[:len(line)-LineEOL(line).Len()]
}

// isSpace reports whether c is horizontal ASCII whitespace. CR and LF never
// occur inside a line's content, since either one ends the line.
func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\v' || c == '\f'
}

// AlignKey returns the part of line that decides whether two lines may be
// aligned with each other: the line without its terminator and without
// leading and trailing ASCII whitespace. Aligning on this key keeps a
// re-indented block paired with its original, so the pair shows as a
// whitespace modification rather than as a deletion plus an insertion. The
// raw bytes still decide whether an aligned pair is equal.
//
// Only ASCII whitespace is trimmed: Unicode spaces such as U+00A0 are rare in
// code and suspicious when they appear, so they stay significant.
func AlignKey(line []byte) []byte {
	s := TrimEOL(line)
	for len(s) > 0 && isSpace(s[0]) {
		s = s[1:]
	}
	for len(s) > 0 && isSpace(s[len(s)-1]) {
		s = s[:len(s)-1]
	}
	return s
}

// IsBlank reports whether line holds nothing but whitespace and a terminator.
func IsBlank(line []byte) bool { return len(AlignKey(line)) == 0 }
