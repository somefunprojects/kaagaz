// Package rope stores text as a persistent tree of small immutable string
// chunks, giving O(log n) edits, O(log n) conversions between coordinate
// systems, and O(1) snapshots.
//
// # Coordinates
//
// The canonical position is a UTF-8 byte offset (an int). Line/column
// (Point, with byte columns), LSP-style line/UTF-16 column (PointUTF16),
// UTF-16 offsets and rune indexes are derived from the cached TextSummary
// in O(log n).
//
// Byte offsets are produced by the engine itself, so passing one outside
// [0, Len()] is a programming error and panics, as slice indexing does.
// Points, UTF-16 offsets and rune indexes usually come from outside (a
// user, a language server) and are clipped into range instead.
//
// # Line endings
//
// Text is stored byte for byte. Only '\n' ends a line; LineEnd and LineLen
// exclude a '\r' just before it, and ClipOffset and the Point conversions
// never return an offset between '\r' and '\n'. A lone '\r' is content.
//
// # Graphemes
//
// The rope knows bytes, runes and UTF-16 units, not grapheme clusters. Cursor
// motion by user-perceived character belongs to a separate package that
// runs a UAX #29 segmenter over a ByteCursor (NextRune/PrevRune cross chunk
// boundaries for it). That package is not written yet because it needs a
// segmentation dependency.
//
// # Invariants
//
// Every chunk is valid UTF-8 and at most 512 bytes; every chunk but the
// last is at least 256 bytes; no chunk boundary splits a UTF-8 sequence or
// a "\r\n" pair. Edits re-pack the chunks around the edit, so the chunk
// count stays at most len/256 + 1 however the text was edited. Chunks own
// their bytes, so the memory a rope retains tracks the text it holds.
package rope

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/sumtree"
)

// ErrInvalidUTF8 is returned by FromReader for input that is not UTF-8.
var ErrInvalidUTF8 = errors.New("rope: invalid UTF-8")

// Rope is an immutable text. The zero value is the empty text. Copying a
// Rope is O(1), and a copy is never affected by edits made through another
// value: every snapshot is free.
type Rope struct {
	t tree
}

// FromString returns a rope holding s. It panics if s is not valid UTF-8.
func FromString(s string) Rope {
	if !utf8.ValidString(s) {
		panic("rope: FromString of invalid UTF-8")
	}
	return Rope{sumtree.FromSlice(appendChunks(nil, s))}
}

// readBlock is the unit FromReader reads at a time.
const readBlock = 64 << 10

// FromReader returns a rope holding everything read from r. It returns
// ErrInvalidUTF8 if the input is not valid UTF-8, or the first read error
// other than io.EOF.
func FromReader(r io.Reader) (Rope, error) {
	var chunks []chunk
	buf := make([]byte, readBlock)
	n := 0 // bytes of buf in use
	for {
		m, err := io.ReadFull(r, buf[n:])
		n += m
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			if !utf8.Valid(buf[:n]) {
				return Rope{}, ErrInvalidUTF8
			}
			return Rope{sumtree.FromSlice(appendChunks(chunks, buf[:n]))}, nil
		}
		if err != nil {
			return Rope{}, err
		}
		// Keep back the bytes after the last chunk boundary we can be sure
		// of: the next block may continue a rune or start with '\n'. In
		// valid UTF-8 one of any 4 consecutive offsets is a boundary.
		cut := n - 1
		for !utf8.RuneStart(buf[cut]) || buf[cut-1] == '\r' && buf[cut] == '\n' {
			if cut--; cut < n-utf8.UTFMax {
				return Rope{}, ErrInvalidUTF8
			}
		}
		if !utf8.Valid(buf[:cut]) {
			return Rope{}, ErrInvalidUTF8
		}
		chunks = appendChunks(chunks, buf[:cut]) // a long block: no chunk comes up short
		n = copy(buf, buf[cut:n])
	}
}

// Summary returns the summary of the whole text in O(1).
func (r Rope) Summary() TextSummary { return r.t.Summary() }

// Len returns the length in bytes.
func (r Rope) Len() int { return r.t.Summary().Bytes }

// LineCount returns the number of lines: one more than the number of '\n'.
func (r Rope) LineCount() int { return r.t.Summary().Newlines + 1 }

// Replace returns the text with bytes [start, end) replaced by text. It
// panics if the range is out of bounds or splits a UTF-8 sequence, or if
// text is not valid UTF-8. Cost: O(log n + len(text)).
func (r Rope) Replace(start, end int, text string) Rope {
	e := NewEditor(r)
	e.Replace(start, end, text)
	return e.Rope()
}

// Slice returns bytes [start, end) as a rope sharing all but O(1) chunks
// with r. Panics as Replace does. Cost: O(log n).
func (r Rope) Slice(start, end int) Rope {
	r.checkRange(start, end)
	e := NewEditor(r)
	e.Replace(end, r.Len(), "")
	e.Replace(0, start, "")
	return e.Rope()
}

// String returns the whole text. It costs O(n); prefer Chunks or WriteTo.
func (r Rope) String() string {
	var b strings.Builder
	b.Grow(r.Len())
	for s := range r.Chunks(0, r.Len()) {
		b.WriteString(s)
	}
	return b.String()
}

// WriteTo writes the text to w. It implements io.WriterTo.
func (r Rope) WriteTo(w io.Writer) (int64, error) {
	var total int64
	for s := range r.Chunks(0, r.Len()) {
		n, err := io.WriteString(w, s)
		total += int64(n)
		if err != nil {
			return total, err
		}
	}
	return total, nil
}

func (r Rope) checkOffset(off int) {
	if off < 0 || off > r.Len() {
		panic(fmt.Sprintf("rope: offset %d out of range [0, %d]", off, r.Len()))
	}
}

func (r Rope) checkRange(start, end int) {
	if start < 0 || start > end || end > r.Len() {
		panic(fmt.Sprintf("rope: range [%d, %d) out of bounds [0, %d]", start, end, r.Len()))
	}
}
