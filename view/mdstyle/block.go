// Package mdstyle says how to style markdown where it is edited (R83):
// which bytes of a line are markers, code, link text, and which are bold or
// italic. It changes no byte and moves none: the view draws every byte of
// the source, one screen row start per file line.
//
// Blocks are scanned incrementally line by line with the state CommonMark
// carries (containers, open fence, open paragraph, table), streaming directly
// from rope chunks without flattening the text. Inlines are parsed per
// paragraph, heading or table cell with CommonMark's delimiter algorithm and
// cached by paragraph content in a byte-bounded LRU.
// It is close to CommonMark 0.31.2 and GFM, not exact: the misses are
// measured against goldmark (oracle/).
package mdstyle

import "strings"

// Kind is what a line is, as a block.
type Kind uint8

const (
	Blank Kind = iota
	Para
	Heading   // ATX, or a text line of a setext heading
	Underline // a setext heading's underline
	Rule      // a thematic break
	Fence     // a code fence's opening or closing line
	FenceBody
	ICode // indented code
	THead
	TDelim
	TRow
)

const (
	maxDepth      = 8
	longLineBytes = 4096 // per-line block scan cap
)

type cont struct {
	col   uint16 // a list item's content column
	quote bool
}

// state is what a line leaves to the next. It is comparable: an edit's
// rescan stops at the first line that ends as it did before.
type state struct {
	n             uint8
	c             [maxDepth]cont
	fence, fenceN byte // char and length of the open fence
	fenceInd      uint8
	para          uint8 // 0 no paragraph open, 1 its first line, 2 a later line
	cells         uint8 // cells of the paragraph's last line, or of the open table
	table, icode  bool
}

func clampPre(v int) uint16 {
	if v <= 0 {
		return 0
	}
	if v > 65535 {
		return 65535
	}
	return uint16(v)
}

// lead is the columns of blanks at s[i:], from column col, and where they end.
func lead(s string, i, col int) (w, j int) {
	c := col
	for j = i; j < len(s); j++ {
		switch s[j] {
		case ' ':
			c++
		case '\t':
			c += 4 - c%4
		default:
			return c - col, j
		}
	}
	return c - col, j
}

// upTo consumes blanks from s[i:] at column col until column to.
func upTo(s string, i, col, to int) (int, int) {
	for i < len(s) && col < to && (s[i] == ' ' || s[i] == '\t') {
		if s[i] == '\t' {
			col += 4 - col%4
		} else {
			col++
		}
		i++
	}
	return i, col
}

func blank(s string) bool { return strings.Trim(s, " \t") == "" }

func run(s string, c byte) int {
	n := 0
	for n < len(s) && s[n] == c {
		n++
	}
	return n
}

func thematic(s string) bool {
	if s == "" || !strings.ContainsRune("-*_", rune(s[0])) {
		return false
	}
	n := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case s[0]:
			n++
		case ' ', '\t':
		default:
			return false
		}
	}
	return n >= 3
}

// listMark is the width of a list marker at the start of s, and whether it
// is ordered and starts at 1.
func listMark(s string) (n int, ordered, one bool) {
	if s != "" && strings.ContainsRune("-+*", rune(s[0])) {
		n = 1
	} else {
		for n < len(s) && n < 9 && s[n] >= '0' && s[n] <= '9' {
			n++
		}
		if n == 0 || n >= len(s) || (s[n] != '.' && s[n] != ')') {
			return 0, false, false
		}
		ordered, one = true, strings.TrimLeft(s[:n], "0") == "1"
		n++
	}
	if n < len(s) && s[n] != ' ' && s[n] != '\t' {
		return 0, false, false
	}
	return n, ordered, one
}

// fenceOpen is the fence an opening line at s starts: its char and length.
func fenceOpen(s string) (byte, int) {
	if s == "" || (s[0] != '`' && s[0] != '~') {
		return 0, 0
	}
	n := run(s, s[0])
	if n < 3 || (s[0] == '`' && strings.IndexByte(s[n:], '`') >= 0) {
		return 0, 0
	}
	return s[0], n
}

// cellBounds returns the trimmed [a, b) range of a table line excluding outer
// pipes and surrounding blanks.
func cellBounds(s string) (a, b int) {
	b = len(s)
	for b > 0 && (s[b-1] == ' ' || s[b-1] == '\t') {
		b--
	}
	for a < b && (s[a] == ' ' || s[a] == '\t') {
		a++
	}
	if a < b && s[a] == '|' {
		a++
	}
	if b > a && s[b-1] == '|' && (b < 2 || s[b-2] != '\\') {
		b--
	}
	return a, b
}

// Cells splits a table line at its unescaped pipes (even inside backticks,
// as GFM does): the byte ranges of its cells, without the outer pipes.
func Cells(s string) [][2]int {
	a, b := cellBounds(s)
	var out [][2]int
	from := a
	for i := a; i < b; i++ {
		if s[i] == '\\' {
			i++
		} else if s[i] == '|' {
			out = append(out, [2]int{from, i})
			from = i + 1
		}
	}
	return append(out, [2]int{from, b})
}

// countCells returns len(Cells(s)) without allocating.
func countCells(s string) int {
	a, b := cellBounds(s)
	n := 1
	for i := a; i < b; i++ {
		if s[i] == '\\' {
			i++
		} else if s[i] == '|' {
			n++
		}
	}
	return n
}

func delimCellValid(cell string) bool {
	t := strings.Trim(cell, " \t")
	core := strings.Trim(t, ":")
	return core != "" && strings.IndexByte(core, ':') < 0
}

// delimRow reports whether s is a GFM table delimiter row and returns its cell
// count, without allocating.
func delimRow(s string) (bool, int) {
	hasDash, hasPipe := false, false
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '-':
			hasDash = true
		case '|':
			hasPipe = true
		case ':', ' ', '\t':
		default:
			return false, 0
		}
	}
	if !hasDash {
		return false, 0
	}
	a, b := cellBounds(s)
	n := 0
	from := a
	for i := a; i < b; i++ {
		if s[i] == '|' {
			if !delimCellValid(s[from:i]) {
				return false, 0
			}
			n++
			from = i + 1
		}
	}
	if !delimCellValid(s[from:b]) {
		return false, 0
	}
	n++
	if !hasPipe && n <= 1 {
		return false, 0
	}
	return true, n
}

// interrupts reports whether s (blanks before it already taken) starts a
// block that ends an open paragraph.
func interrupts(s string, w int) bool {
	if w >= 4 {
		return false
	}
	if blank(s) || s[0] == '>' || thematic(s) {
		return true
	}
	if c, _ := fenceOpen(s); c != 0 {
		return true
	}
	if h := run(s, '#'); h >= 1 && h <= 6 && (h == len(s) || s[h] == ' ' || s[h] == '\t') {
		return true
	}
	n, ordered, one := listMark(s)
	return n > 0 && !blank(s[n:]) && (!ordered || one)
}

// Line is a line's block: its kind, a heading's level, and Pre, the bytes
// before its content (container markers, a list or heading marker, the
// blanks after them), which are drawn as markers.
type Line struct {
	Kind  Kind
	Level uint8
	Pre   uint16
	end   state
}

// QuoteDepth reports how many blockquote containers enclose this line.
func (l Line) QuoteDepth() int {
	d := 0
	for k := 0; k < int(l.end.n); k++ {
		if l.end.c[k].quote {
			d++
		}
	}
	return d
}

// TopLevel reports whether this line is outside any list or blockquote container.
func (l Line) TopLevel() bool { return l.end.n == 0 }

// FenceOpen reports whether this line opens a fenced code block.
func (l Line) FenceOpen() bool { return l.Kind == Fence && l.end.fence != 0 }

// scan is the block of line s, given the state the line before left.
// setext > 0 asks the caller to make the paragraph above a heading of that
// level; thead asks it to make the line above a table's header.
func scan(st state, s string) (l Line, out state, setext uint8, thead bool) {
	s = strings.TrimSuffix(s, "\r")
	if len(s) > longLineBytes {
		s = s[:longLineBytes]
	}
	i, col, m := 0, 0, 0
	for ; m < int(st.n); m++ {
		c := st.c[m]
		w, j := lead(s, i, col)
		if c.quote {
			if w > 3 || j >= len(s) || s[j] != '>' {
				break
			}
			i, col = upTo(s, j+1, col+w+1, col+w+2)
			continue
		}
		if j < len(s) && col+w < int(c.col) {
			break
		}
		i, col = upTo(s, i, col, int(c.col))
	}
	out = st
	w, j := lead(s, i, col)
	if m == int(st.n) && st.fence != 0 {
		if w <= 3 && run(s[j:], st.fence) >= int(st.fenceN) && blank(s[j+run(s[j:], st.fence):]) {
			out.fence, out.cells = 0, 0
			return Line{Kind: Fence, Pre: clampPre(len(s))}, out, 0, false
		}
		i, _ = upTo(s, i, col, col+int(st.fenceInd))
		return Line{Kind: FenceBody, Pre: clampPre(i)}, out, 0, false
	}
	if m < int(st.n) && st.para > 0 && !st.table && !interrupts(s[j:], w) {
		out.para = 2 // a lazy continuation line
		out.cells = uint8(min(countCells(s[j:]), 255))
		return Line{Kind: Para, Pre: clampPre(j)}, out, 0, false
	}
	if m < int(st.n) {
		out.para, out.table = 0, false
	}
	out.n, out.fence, out.icode = uint8(m), 0, st.icode && m == int(st.n)
	clear(out.c[m:]) // closed containers leave nothing: states compare equal
	open := out.para > 0
	for out.n < maxDepth {
		w, j = lead(s, i, col)
		if w >= 4 || j >= len(s) {
			break
		}
		if s[j] == '>' {
			out.c[out.n] = cont{quote: true}
			out.n++
			i, col = upTo(s, j+1, col+w+1, col+w+2)
			open, out.para, out.table = false, 0, false
			continue
		}
		mk, ordered, one := listMark(s[j:])
		if mk == 0 || thematic(s[j:]) || (open && (blank(s[j+mk:]) || ordered && !one)) {
			break
		}
		ws, k := lead(s, j+mk, col+w+mk)
		c := col + w + mk + ws
		if ws > 4 || k == len(s) {
			c, k = col+w+mk+1, min(j+mk+1, len(s))
		}
		out.c[out.n] = cont{col: uint16(min(c, 65535))}
		out.n++
		i, col = k, c
		if t := s[i:]; len(t) >= 4 && (t[:4] == "[ ] " || t[:4] == "[x] " || t[:4] == "[X] ") {
			i += 3
		}
		open, out.para, out.table = false, 0, false
	}
	pushed := out.n > uint8(m)
	w, j = lead(s, i, col)
	rest := s[j:]
	l = Line{Kind: Para, Pre: clampPre(j)}
	cont := open && !pushed
	para := out.para
	out.para = 0
	switch c, n := fenceOpen(rest); {
	case blank(rest):
		out.table, out.cells = false, 0
		return Line{Kind: Blank, Pre: clampPre(len(s))}, out, 0, false
	case out.table && !pushed && w < 4 && !interrupts(rest, w):
		l.Kind = TRow
	case w >= 4 && cont:
		out.para = min(para+1, 2)
	case w >= 4:
		k, _ := upTo(s, i, col, col+4)
		out.icode, l.Kind, l.Pre = true, ICode, clampPre(k)
	case c != 0:
		out.fence, out.fenceN, out.fenceInd = c, byte(min(n, 255)), uint8(w)
		l.Kind = Fence
	case run(rest, '#') >= 1 && run(rest, '#') <= 6 && (run(rest, '#') == len(rest) || rest[run(rest, '#')] == ' ' || rest[run(rest, '#')] == '\t'):
		h := run(rest, '#')
		_, k := lead(s, j+h, 0)
		l = Line{Kind: Heading, Level: uint8(h), Pre: clampPre(k)}
	case cont && (strings.Trim(rest, "= \t") == "" && rest[0] == '=' && !strings.Contains(strings.TrimRight(rest, " \t"), " ") ||
		strings.Trim(rest, "- \t") == "" && !strings.Contains(strings.TrimRight(rest, " \t"), " ")):
		setext = 1
		if rest[0] == '-' {
			setext = 2
		}
		l.Kind, l.Level = Underline, setext
	case thematic(rest):
		l.Kind = Rule
	case cont && st.cells > 0:
		if ok, nc := delimRow(rest); ok && nc == int(st.cells) {
			l.Kind, thead, out.table = TDelim, true, true
			out.cells = st.cells
		} else {
			out.para = min(para+1, 2)
		}
	default:
		out.para = min(para+1, 2)
	}
	if l.Kind != Para && l.Kind != ICode {
		out.icode = false
	}
	if l.Kind == Para && !out.table {
		out.cells = uint8(min(countCells(rest), 255))
	} else if out.para == 0 && !out.table {
		out.cells = 0
	}
	return l, out, setext, thead
}
