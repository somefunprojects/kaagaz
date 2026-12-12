package rope

import (
	"strings"
	"unicode/utf8"
)

// Chunk size bounds. Every chunk except the last holds between minChunk and
// maxChunk bytes. A chunk boundary never falls inside a UTF-8 sequence or
// between the '\r' and '\n' of a CRLF pair, so every chunk is valid UTF-8
// on its own and line terminators can be read without crossing chunks.
// (See DECISIONS.md for why 256..512 and not the design's 128..256.)
const (
	minChunk = 256
	maxChunk = 512
)

// chunk is a leaf item of the rope's tree: an immutable string and its
// summary packed into 16 bytes. Every count fits in a uint16 because a
// chunk holds at most maxChunk bytes; the byte count is len(s).
type chunk struct {
	s   string
	sum packedSummary
}

// packedSummary is TextSummary without Bytes, in uint16 fields.
type packedSummary struct {
	runes, utf16, newlines uint16
	head, tail, tail16     uint16
	widest, widestRow      uint16
}

func (c chunk) Summary() TextSummary {
	p := &c.sum
	return TextSummary{
		Bytes:      len(c.s),
		Runes:      int(p.runes),
		UTF16:      int(p.utf16),
		Newlines:   int(p.newlines),
		TailBytes:  int(p.tail),
		TailUTF16:  int(p.tail16),
		HeadBytes:  int(p.head),
		WidestLine: int(p.widest),
		WidestRow:  int(p.widestRow),
	}
}

// isASCII reports whether every byte of the chunk is a whole rune, in which
// case byte, rune and UTF-16 offsets within it coincide.
func (c *chunk) isASCII() bool { return int(c.sum.runes) == len(c.s) }

// newChunk summarises s, which must be valid UTF-8 of at most maxChunk
// bytes.
func newChunk(s string) chunk {
	var p packedSummary
	row, start := 0, 0 // the current line and its first byte
	for {
		i := strings.IndexByte(s[start:], '\n')
		if i < 0 {
			break
		}
		w := i // the line's width, without its terminator
		if w > 0 && s[start+w-1] == '\r' {
			w--
		}
		if row == 0 {
			p.head = uint16(w)
		}
		if row == 0 || w > int(p.widest) {
			p.widest, p.widestRow = uint16(w), uint16(row)
		}
		row++
		start += i + 1
	}
	tail := s[start:]
	p.newlines, p.tail = uint16(row), uint16(len(tail))
	if row == 0 {
		p.head = p.tail
	}
	if row == 0 || len(tail) > int(p.widest) {
		p.widest, p.widestRow = p.tail, uint16(row)
	}
	if isASCII(s) {
		p.runes, p.utf16, p.tail16 = uint16(len(s)), uint16(len(s)), uint16(len(tail))
	} else {
		p.runes, p.utf16 = countUnits(s)
		_, p.tail16 = countUnits(tail)
	}
	return chunk{s: s, sum: p}
}

// countUnits returns the number of runes and UTF-16 code units in s.
func countUnits(s string) (runes, utf16 uint16) {
	for i := 0; i < len(s); i++ {
		if b := s[i]; utf8.RuneStart(b) {
			runes++
			utf16++
			if b >= 0xF0 { // a four-byte sequence is a surrogate pair in UTF-16
				utf16++
			}
		}
	}
	return runes, utf16
}

// isASCII reports whether s is all ASCII, eight bytes at a time.
func isASCII(s string) bool {
	i := 0
	for ; i+8 <= len(s); i += 8 {
		w := uint64(s[i]) | uint64(s[i+1])<<8 | uint64(s[i+2])<<16 | uint64(s[i+3])<<24 |
			uint64(s[i+4])<<32 | uint64(s[i+5])<<40 | uint64(s[i+6])<<48 | uint64(s[i+7])<<56
		if w&0x8080808080808080 != 0 {
			return false
		}
	}
	for ; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// isBoundary reports whether a chunk may end at offset i of s: at a rune
// start, and not between '\r' and '\n'.
func isBoundary[B ~string | ~[]byte](s B, i int) bool {
	if i <= 0 || i >= len(s) {
		return true
	}
	return utf8.RuneStart(s[i]) && !(s[i-1] == '\r' && s[i] == '\n')
}

// appendChunks splits s, which must be valid UTF-8, into chunks and
// appends them to dst. All chunks hold at most maxChunk bytes, and all but
// the last at least minChunk; the last is also at least minChunk unless s
// is shorter than 2*minChunk+6 bytes.
//
// Each chunk gets its own copy of its bytes (except a lone chunk cut from a
// string, which is the string). So no chunk keeps a larger buffer alive:
// the memory a rope retains tracks the text it holds, however it was built
// or edited.
//
// The k = ceil(len/(maxChunk-3)) chunks are cut at the first boundary at
// or after each ideal cut i*len/k. Any 4 consecutive offsets contain a
// boundary (a UTF-8 sequence is at most 4 bytes, and the offset after a
// '\n' is a rune start not preceded by '\r'), so each cut moves at most 3
// bytes and each chunk is within 3 bytes of len/k <= maxChunk-3. For k >= 3
// len/k exceeds (maxChunk-3)*2/3 > minChunk+3. For k == 2 the first chunk
// is at least len/2 > minChunk and only the last can come up short.
func appendChunks[B ~string | ~[]byte](dst []chunk, s B) []chunk {
	if len(s) <= maxChunk {
		if len(s) > 0 {
			dst = append(dst, newChunk(string(s)))
		}
		return dst
	}
	piece := func(lo, hi int) chunk {
		if b, ok := any(s).([]byte); ok {
			return newChunk(string(b[lo:hi])) // the conversion copies
		}
		return newChunk(strings.Clone(string(s[lo:hi])))
	}
	const target = maxChunk - 3
	k := (len(s) + target - 1) / target
	prev := 0
	for i := 1; i < k; i++ {
		cut := i * len(s) / k
		for !isBoundary(s, cut) {
			cut++
		}
		dst = append(dst, piece(prev, cut))
		prev = cut
	}
	return append(dst, piece(prev, len(s)))
}
