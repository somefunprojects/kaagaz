package rope

import "github.com/somefunprojects/kaagaz/sumtree"

// Measures project a TextSummary onto the two or three quantities a seek
// compares and reads back, so that a seek folds a few integers per entry
// rather than whole summaries (see sumtree.SeekBy). Each is a monoid; the
// chunk projections read the packed summary directly.

type tree = sumtree.Tree[chunk, TextSummary]

// bytesDim is a byte offset.
type bytesDim int

func (a bytesDim) Add(b bytesDim) bytesDim { return a + b }

var byBytes = sumtree.Measure[chunk, TextSummary, bytesDim]{
	Summary: func(s *TextSummary) bytesDim { return bytesDim(s.Bytes) },
	Item:    func(c *chunk) bytesDim { return bytesDim(len(c.s)) },
}

// linesDim counts newlines and bytes.
type linesDim struct{ newlines, bytes int }

func (a linesDim) Add(b linesDim) linesDim {
	return linesDim{a.newlines + b.newlines, a.bytes + b.bytes}
}

var byLines = sumtree.Measure[chunk, TextSummary, linesDim]{
	Summary: func(s *TextSummary) linesDim { return linesDim{s.Newlines, s.Bytes} },
	Item:    func(c *chunk) linesDim { return linesDim{int(c.sum.newlines), len(c.s)} },
}

// colsDim is a position as newlines, column (the open last line's length,
// in bytes or UTF-16 units depending on the measure) and byte offset.
type colsDim struct{ newlines, col, bytes int }

func (a colsDim) Add(b colsDim) colsDim {
	col := b.col
	if b.newlines == 0 {
		col += a.col
	}
	return colsDim{a.newlines + b.newlines, col, a.bytes + b.bytes}
}

var byByteCols = sumtree.Measure[chunk, TextSummary, colsDim]{
	Summary: func(s *TextSummary) colsDim { return colsDim{s.Newlines, s.TailBytes, s.Bytes} },
	Item: func(c *chunk) colsDim {
		return colsDim{int(c.sum.newlines), int(c.sum.tail), len(c.s)}
	},
}

var byUTF16Cols = sumtree.Measure[chunk, TextSummary, colsDim]{
	Summary: func(s *TextSummary) colsDim { return colsDim{s.Newlines, s.TailUTF16, s.Bytes} },
	Item: func(c *chunk) colsDim {
		return colsDim{int(c.sum.newlines), int(c.sum.tail16), len(c.s)}
	},
}

// unitsDim is a length in bytes and in another unit (runes or UTF-16).
type unitsDim struct{ bytes, units int }

func (a unitsDim) Add(b unitsDim) unitsDim { return unitsDim{a.bytes + b.bytes, a.units + b.units} }

var byUTF16 = sumtree.Measure[chunk, TextSummary, unitsDim]{
	Summary: func(s *TextSummary) unitsDim { return unitsDim{s.Bytes, s.UTF16} },
	Item:    func(c *chunk) unitsDim { return unitsDim{len(c.s), int(c.sum.utf16)} },
}

var byRunes = sumtree.Measure[chunk, TextSummary, unitsDim]{
	Summary: func(s *TextSummary) unitsDim { return unitsDim{s.Bytes, s.Runes} },
	Item:    func(c *chunk) unitsDim { return unitsDim{len(c.s), int(c.sum.runes)} },
}

// chunkAt returns the chunk holding byte off-1 (the chunk ending at off
// when off is a chunk boundary; the first chunk for off == 0) and the
// offset of its first byte. It returns a zero chunk for the empty text.
func chunkAt(src sumtree.Source[chunk, TextSummary], off int) (sumtree.Cursor[chunk, TextSummary], chunk, int) {
	c, base := sumtree.SeekBy(src, byBytes, func(d bytesDim) bool { return int(d) >= off })
	ch, _ := c.Item()
	return c, ch, int(base)
}
