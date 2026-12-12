package rope

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/sumtree"
)

// Bias picks between the two candidate offsets when a position falls
// inside an indivisible unit (a UTF-8 sequence, a surrogate pair, a "\r\n"
// pair): Left takes the earlier one, Right the later one.
type Bias uint8

const (
	Left Bias = iota
	Right
)

// Point is a line and a byte column. Line counts the '\n' before the
// position; Col is the number of bytes between the line start and the
// position.
type Point struct{ Line, Col int }

// PointUTF16 is a line and a column in UTF-16 code units, the encoding
// language servers use by default.
type PointUTF16 struct{ Line, Col int }

// LineStart returns the offset of the first byte of line. It panics unless
// 0 <= line < LineCount().
func (r Rope) LineStart(line int) int {
	r.checkLine(line)
	if line == 0 {
		return 0
	}
	ch, pre := r.chunkWithNewline(line)
	return pre.bytes + nthNewline(ch.s, line-pre.newlines) + 1
}

// LineEnd returns the offset just past the content of line: before its
// '\n', and before a '\r' that precedes the '\n'. For the last line it is
// Len(). It panics unless 0 <= line < LineCount().
func (r Rope) LineEnd(line int) int {
	r.checkLine(line)
	if line == r.t.Summary().Newlines {
		return r.Len()
	}
	ch, pre := r.chunkWithNewline(line + 1)
	i := nthNewline(ch.s, line+1-pre.newlines)
	if i > 0 && ch.s[i-1] == '\r' { // chunks never split "\r\n"
		i--
	}
	return pre.bytes + i
}

// LineLen returns the length in bytes of line's content, excluding its
// terminator. It panics unless 0 <= line < LineCount().
func (r Rope) LineLen(line int) int {
	start, end := r.lineBounds(line)
	return end - start
}

// Line returns the content of line, excluding its terminator. It panics
// unless 0 <= line < LineCount().
func (r Rope) Line(line int) Rope { return r.Slice(r.lineBounds(line)) }

// lineBounds returns LineStart(line) and LineEnd(line), with one seek when
// the line ends in the chunk where it starts.
func (r Rope) lineBounds(line int) (start, end int) {
	r.checkLine(line)
	var ch chunk
	var pre linesDim
	i := 0 // offset of the line start in ch
	if line == 0 {
		_, ch, _ = chunkAt(r.t, 0)
	} else {
		ch, pre = r.chunkWithNewline(line)
		i = nthNewline(ch.s, line-pre.newlines) + 1
	}
	start = pre.bytes + i
	if j := strings.IndexByte(ch.s[i:], '\n'); j >= 0 {
		end = i + j
		if end > 0 && ch.s[end-1] == '\r' {
			end--
		}
		return start, pre.bytes + end
	}
	return start, r.LineEnd(line)
}

func (r Rope) checkLine(line int) {
	if line < 0 || line >= r.LineCount() {
		panic(fmt.Sprintf("rope: line %d out of range [0, %d)", line, r.LineCount()))
	}
}

// chunkWithNewline returns the chunk holding the n-th '\n' (n >= 1) and
// the newlines and bytes before it.
func (r Rope) chunkWithNewline(n int) (chunk, linesDim) {
	c, pre := sumtree.SeekBy(r.t, byLines, func(d linesDim) bool { return d.newlines >= n })
	ch, _ := c.Item()
	return ch, pre
}

// nthNewline returns the index of the n-th '\n' (n >= 1) in s, which must
// hold at least n.
func nthNewline(s string, n int) int {
	i := -1
	for ; n > 0; n-- {
		i += 1 + strings.IndexByte(s[i+1:], '\n')
	}
	return i
}

// ClipOffset returns off moved, in the direction b, to the nearest offset
// that is a rune boundary and not between '\r' and '\n'. Offsets outside
// [0, Len()] are clipped to it.
func (r Rope) ClipOffset(off int, b Bias) int {
	off = min(max(off, 0), r.Len())
	_, ch, base := chunkAt(r.t, off)
	s, k := ch.s, off-base
	if k == len(s) { // a chunk boundary, which is always clean
		return off
	}
	if b == Left {
		for !utf8.RuneStart(s[k]) {
			k--
		}
		if k > 0 && s[k-1] == '\r' && s[k] == '\n' {
			k--
		}
	} else {
		for k < len(s) && !utf8.RuneStart(s[k]) {
			k++
		}
		if k < len(s) && k > 0 && s[k-1] == '\r' && s[k] == '\n' {
			k++
		}
	}
	return base + k
}

// OffsetToPoint returns the line and byte column of off. It panics if off
// is out of range.
func (r Rope) OffsetToPoint(off int) Point {
	r.checkOffset(off)
	ch, pre := r.colsAt(off, byByteCols)
	part := ch.s[:off-pre.bytes]
	if i := strings.LastIndexByte(part, '\n'); i >= 0 {
		return Point{pre.newlines + strings.Count(part, "\n"), len(part) - i - 1}
	}
	return Point{pre.newlines, pre.col + len(part)}
}

// OffsetToPointUTF16 returns the line and UTF-16 column of off. An offset
// inside a rune is treated as the rune's start. It panics if off is out of
// range.
func (r Rope) OffsetToPointUTF16(off int) PointUTF16 {
	r.checkOffset(off)
	ch, pre := r.colsAt(off, byUTF16Cols)
	part := ch.s[:floorRune(ch.s, off-pre.bytes)]
	if i := strings.LastIndexByte(part, '\n'); i >= 0 {
		return PointUTF16{pre.newlines + strings.Count(part, "\n"), ch.utf16Len(part[i+1:])}
	}
	return PointUTF16{pre.newlines, pre.col + ch.utf16Len(part)}
}

// colsAt returns the chunk holding byte off-1 (as chunkAt) and the
// position before it, with columns measured by m.
func (r Rope) colsAt(off int, m sumtree.Measure[chunk, TextSummary, colsDim]) (chunk, colsDim) {
	c, pre := sumtree.SeekBy(r.t, m, func(d colsDim) bool { return d.bytes >= off })
	ch, _ := c.Item()
	return ch, pre
}

// PointToOffset returns the offset of p. A line past the end clips to
// Len(); a column past the line's end clips to LineEnd; a column inside a
// rune moves to the rune's start or end according to b.
func (r Rope) PointToOffset(p Point, b Bias) int {
	return r.pointToOffset(p.Line, p.Col, byteUnit, b)
}

// PointUTF16ToOffset returns the offset of p, clipping as PointToOffset
// does. A column between the two halves of a surrogate pair moves before
// or after the pair according to b.
func (r Rope) PointUTF16ToOffset(p PointUTF16, b Bias) int {
	return r.pointToOffset(p.Line, p.Col, utf16Unit, b)
}

// pointToOffset converts (line, col) with col counted in u, which is
// byteUnit or utf16Unit.
func (r Rope) pointToOffset(line, col int, u unit, b Bias) int {
	switch {
	case line < 0:
		return 0
	case line > r.t.Summary().Newlines:
		return r.Len()
	}
	col = max(col, 0)
	m := byByteCols
	if u == utf16Unit {
		m = byUTF16Cols
	}
	// (newlines, col) of a growing prefix increases lexicographically, so
	// this predicate is monotone.
	c, pre := sumtree.SeekBy(r.t, m, func(d colsDim) bool {
		return d.newlines > line || d.newlines == line && d.col >= col
	})
	ch, ok := c.Item()
	if !ok { // col is past the end of the last line
		return r.Len()
	}
	s, i, cur := ch.s, 0, pre.col
	if pre.newlines < line {
		i, cur = nthNewline(s, line-pre.newlines)+1, 0
	}
	for i < len(s) && cur < col && s[i] != '\n' {
		size, width := u.runeAt(s, i)
		if cur+width > col {
			if b == Right {
				i += size
			}
			break
		}
		cur, i = cur+width, i+size
	}
	if i > 0 && i < len(s) && s[i-1] == '\r' && s[i] == '\n' {
		i--
	}
	return pre.bytes + i
}

// OffsetToUTF16 returns the number of UTF-16 code units before off. An
// offset inside a rune is treated as the rune's start. It panics if off is
// out of range.
func (r Rope) OffsetToUTF16(off int) int {
	r.checkOffset(off)
	ch, pre := r.unitsAt(off, byUTF16)
	return pre.units + ch.utf16Len(ch.s[:floorRune(ch.s, off-pre.bytes)])
}

// UTF16ToOffset returns the offset after u UTF-16 code units, clipping u to
// [0, Summary().UTF16]. A u between the halves of a surrogate pair moves
// before or after the pair according to b. Unlike the Point conversions it
// may return an offset between '\r' and '\n', so that it inverts
// OffsetToUTF16 exactly.
func (r Rope) UTF16ToOffset(u int, b Bias) int {
	u = min(max(u, 0), r.t.Summary().UTF16)
	return r.walkTo(u, utf16Unit, b)
}

// OffsetToRune returns the number of runes before off. An offset inside a
// rune is treated as the rune's start. It panics if off is out of range.
func (r Rope) OffsetToRune(off int) int {
	r.checkOffset(off)
	ch, pre := r.unitsAt(off, byRunes)
	part := ch.s[:floorRune(ch.s, off-pre.bytes)]
	if ch.isASCII() {
		return pre.units + len(part)
	}
	return pre.units + utf8.RuneCountInString(part)
}

// unitsAt returns the chunk holding byte off-1 (as chunkAt) and the length
// before it in bytes and in m's unit.
func (r Rope) unitsAt(off int, m sumtree.Measure[chunk, TextSummary, unitsDim]) (chunk, unitsDim) {
	c, pre := sumtree.SeekBy(r.t, m, func(d unitsDim) bool { return d.bytes >= off })
	ch, _ := c.Item()
	return ch, pre
}

// RuneToOffset returns the offset after n runes, clipping n to [0,
// Summary().Runes].
func (r Rope) RuneToOffset(n int) int {
	n = min(max(n, 0), r.t.Summary().Runes)
	return r.walkTo(n, runeUnit, Left)
}

// walkTo returns the offset where the count of u (utf16Unit or runeUnit)
// reaches target, which must be in range.
func (r Rope) walkTo(target int, u unit, b Bias) int {
	if target == 0 {
		return 0
	}
	m := byRunes
	if u == utf16Unit {
		m = byUTF16
	}
	c, pre := sumtree.SeekBy(r.t, m, func(d unitsDim) bool { return d.units >= target })
	ch, _ := c.Item()
	if ch.isASCII() {
		return pre.bytes + target - pre.units
	}
	s, i, cur := ch.s, 0, pre.units
	for cur < target {
		size, width := u.runeAt(s, i)
		if cur+width > target {
			if b == Right {
				i += size
			}
			break
		}
		cur, i = cur+width, i+size
	}
	return pre.bytes + i
}

// unit is a way of counting text.
type unit uint8

const (
	byteUnit unit = iota
	utf16Unit
	runeUnit
)

// runeAt returns the size in bytes of the rune at s[i] and its length
// counted in u.
func (u unit) runeAt(s string, i int) (size, width int) {
	if s[i] < utf8.RuneSelf {
		return 1, 1
	}
	_, size = utf8.DecodeRuneInString(s[i:])
	switch {
	case u == byteUnit:
		return size, size
	case u == utf16Unit && size == 4:
		return size, 2
	}
	return size, 1
}

// floorRune returns k, or the start of the rune holding s[k].
func floorRune(s string, k int) int {
	for k > 0 && k < len(s) && !utf8.RuneStart(s[k]) {
		k--
	}
	return k
}

// utf16Len returns the UTF-16 length of part, a prefix of the chunk.
func (c *chunk) utf16Len(part string) int {
	if c.isASCII() {
		return len(part)
	}
	_, n := countUnits(part)
	return int(n)
}
