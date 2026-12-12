// Package bytetext holds file contents as raw bytes with a line index.
//
// Nothing here decodes, normalises or re-encodes: invalid UTF-8, NUL bytes,
// a byte order mark and any mix of line terminators are kept exactly as they
// are. A line is a byte span that includes its terminator, which is "\n",
// "\r\n" or a lone "\r". Only the last line of a text may lack a terminator.
// Because terminators belong to lines, a CRLF-to-LF conversion or a dropped
// final newline is an ordinary byte change to the review layer, never a
// special case that can be forgotten.
package bytetext

import "bytes"

// ByteRange is the half-open range of byte offsets [Start, End).
type ByteRange struct{ Start, End int }

// Len returns the number of bytes in r.
func (r ByteRange) Len() int { return r.End - r.Start }

// LineRange is the half-open range of 0-based line indices [Start, End).
type LineRange struct{ Start, End int }

// Len returns the number of lines in r.
func (r LineRange) Len() int { return r.End - r.Start }

// Text is an immutable byte buffer with a line index.
type Text struct {
	b []byte
	// start[i] is the byte offset of line i, and start[len(start)-1] is
	// len(b), so line i is b[start[i]:start[i+1]].
	start []int
}

// New indexes the lines of b. It does not copy b: the caller must not modify
// b while the Text, or anything derived from it, is in use.
func New(b []byte) *Text {
	return &Text{b: b, start: lineStarts(b)}
}

// lineStarts returns the offset of every line in b followed by len(b).
func lineStarts(b []byte) []int {
	starts := make([]int, 1, bytes.Count(b, []byte{'\n'})+2)
	// Most files have no CR at all; skip the lone-CR scan for them.
	hasCR := bytes.IndexByte(b, '\r') >= 0
	for pos := 0; pos < len(b); {
		end := len(b)
		if i := bytes.IndexByte(b[pos:], '\n'); i >= 0 {
			end = pos + i + 1
		}
		// b[pos:end] holds at most one LF, at its end. Any CR before
		// end-2 is a lone CR and ends a line of its own.
		for hasCR {
			i := bytes.IndexByte(b[pos:end], '\r')
			if i < 0 || pos+i+2 == end && b[end-1] == '\n' {
				break // no CR, or the CR of the closing CRLF
			}
			pos += i + 1
			starts = append(starts, pos)
		}
		if pos < end {
			starts = append(starts, end)
		}
		pos = end
	}
	return starts
}

// Bytes returns the text's bytes. The caller must not modify them.
func (t *Text) Bytes() []byte { return t.b }

// Len returns the number of bytes in t.
func (t *Text) Len() int { return len(t.b) }

// Lines returns the number of lines in t. An empty text has no lines; a text
// ending in a terminator has no empty line after it.
func (t *Text) Lines() int { return len(t.start) - 1 }

// LineStart returns the byte offset of line i, for 0 <= i <= t.Lines().
// LineStart(t.Lines()) is t.Len().
func (t *Text) LineStart(i int) int { return t.start[i] }

// Line returns line i including its terminator. The result's capacity is
// clipped, so appending to it cannot overwrite the text.
func (t *Text) Line(i int) []byte {
	s, e := t.start[i], t.start[i+1]
	return t.b[s:e:e]
}

// Span returns the bytes covered by the lines in r.
func (t *Text) Span(r LineRange) ByteRange {
	return ByteRange{t.start[r.Start], t.start[r.End]}
}

// Slice returns the bytes covered by the lines in r, with clipped capacity.
func (t *Text) Slice(r LineRange) []byte {
	s, e := t.start[r.Start], t.start[r.End]
	return t.b[s:e:e]
}

// EOL returns the terminator of line i.
func (t *Text) EOL(i int) EOL { return LineEOL(t.Line(i)) }

// UTF8BOM is the UTF-8 byte order mark.
const UTF8BOM = "\xEF\xBB\xBF"

// HasBOM reports whether t starts with a UTF-8 byte order mark. The mark is
// part of line 0's bytes; it is reported here, never stripped.
func (t *Text) HasBOM() bool { return bytes.HasPrefix(t.b, []byte(UTF8BOM)) }

// EOLCounts counts the line terminators of a text.
type EOLCounts struct {
	LF, CRLF, CR int
	// Unterminated reports whether the last line has no terminator.
	Unterminated bool
}

// EOLCounts counts t's line terminators.
func (t *Text) EOLCounts() EOLCounts {
	var c EOLCounts
	for i := range t.Lines() {
		switch t.EOL(i) {
		case LF:
			c.LF++
		case CRLF:
			c.CRLF++
		case CR:
			c.CR++
		case NoEOL:
			c.Unterminated = true
		}
	}
	return c
}

// Mixed reports whether more than one kind of terminator occurs.
func (c EOLCounts) Mixed() bool {
	kinds := 0
	for _, n := range []int{c.LF, c.CRLF, c.CR} {
		if n > 0 {
			kinds++
		}
	}
	return kinds > 1
}
