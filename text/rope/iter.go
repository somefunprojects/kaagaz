package rope

import (
	"iter"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/sumtree"
)

// Chunks returns an iterator over the text of bytes [start, end), in
// order, as substrings of the rope's chunks (no copying). It panics if the
// range is out of bounds.
func (r Rope) Chunks(start, end int) iter.Seq[string] {
	r.checkRange(start, end)
	return func(yield func(string) bool) {
		if start == end {
			return
		}
		c, base := sumtree.SeekBy(r.t, byBytes, func(d bytesDim) bool { return int(d) > start })
		pos := int(base)
		for ch, ok := c.Item(); ok && pos < end; ch, ok = c.Item() {
			s := ch.s[max(start-pos, 0):min(end-pos, len(ch.s))]
			if !yield(s) {
				return
			}
			pos += len(ch.s)
			c.Next()
		}
	}
}

// ChunksReverse is Chunks in reverse order: it yields the text of [start,
// end) from the end backwards.
func (r Rope) ChunksReverse(start, end int) iter.Seq[string] {
	r.checkRange(start, end)
	return func(yield func(string) bool) {
		if start == end {
			return
		}
		c, base := sumtree.SeekBy(r.t, byBytes, func(d bytesDim) bool { return int(d) >= end })
		pos := int(base) // start of the current chunk
		for {
			ch, _ := c.Item()
			if !yield(ch.s[max(start-pos, 0):min(end-pos, len(ch.s))]) || pos <= start || !c.Prev() {
				return
			}
			ch, _ = c.Item()
			pos -= len(ch.s)
		}
	}
}

// ByteCursor walks the text a byte or a rune at a time in either direction,
// crossing chunk boundaries transparently. Its position is a byte offset in
// [0, Len()]; it reads at the position going forward and before it going
// backward.
type ByteCursor struct {
	c     sumtree.Cursor[chunk, TextSummary]
	chunk string // the chunk holding off, or ending at it
	base  int    // offset of chunk's first byte
	off   int
}

// Cursor returns a ByteCursor at off. It panics if off is out of range.
func (r Rope) Cursor(off int) *ByteCursor {
	r.checkOffset(off)
	bc := &ByteCursor{off: off}
	var base bytesDim
	bc.c, base = sumtree.SeekBy(r.t, byBytes, func(d bytesDim) bool { return int(d) > off })
	bc.base = int(base)
	if ch, ok := bc.c.Item(); ok {
		bc.chunk = ch.s
	} else if bc.c.Prev() { // off == Len(): sit at the end of the last chunk
		ch, _ := bc.c.Item()
		bc.chunk = ch.s
		bc.base -= len(ch.s)
	}
	return bc
}

// Offset returns the cursor's position.
func (bc *ByteCursor) Offset() int { return bc.off }

// forward makes the chunk hold byte off, if there is one.
func (bc *ByteCursor) forward() bool {
	if bc.off < bc.base+len(bc.chunk) {
		return true
	}
	if !bc.c.Next() {
		bc.c.Prev() // Next parked at the end position; step back onto the last chunk
		return false
	}
	bc.base += len(bc.chunk)
	ch, _ := bc.c.Item()
	bc.chunk = ch.s
	return true
}

// backward makes the chunk hold byte off-1, if there is one.
func (bc *ByteCursor) backward() bool {
	if bc.off > bc.base {
		return true
	}
	if !bc.c.Prev() {
		return false
	}
	ch, _ := bc.c.Item()
	bc.chunk = ch.s
	bc.base -= len(ch.s)
	return true
}

// NextByte returns the byte at the cursor and moves past it; at the end it
// returns false.
func (bc *ByteCursor) NextByte() (byte, bool) {
	if !bc.forward() {
		return 0, false
	}
	b := bc.chunk[bc.off-bc.base]
	bc.off++
	return b, true
}

// PrevByte moves back one byte and returns it; at offset 0 it returns
// false.
func (bc *ByteCursor) PrevByte() (byte, bool) {
	if !bc.backward() {
		return 0, false
	}
	bc.off--
	return bc.chunk[bc.off-bc.base], true
}

// NextRune decodes the rune at the cursor and moves past it, like
// utf8.DecodeRuneInString: at the end it returns (utf8.RuneError, 0), and
// from inside a rune it returns (utf8.RuneError, 1).
func (bc *ByteCursor) NextRune() (rune, int) {
	if !bc.forward() {
		return utf8.RuneError, 0
	}
	// Chunks never split a rune, so the rune lies within this chunk.
	r, size := utf8.DecodeRuneInString(bc.chunk[bc.off-bc.base:])
	bc.off += size
	return r, size
}

// PrevRune decodes the rune ending at the cursor and moves before it, like
// utf8.DecodeLastRuneInString.
func (bc *ByteCursor) PrevRune() (rune, int) {
	if !bc.backward() {
		return utf8.RuneError, 0
	}
	r, size := utf8.DecodeLastRuneInString(bc.chunk[:bc.off-bc.base])
	bc.off -= size
	return r, size
}
