package view

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/rope"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// Selection commands that read the text's shape without a parser: expand
// and shrink selection, select all occurrences, go to the matching
// bracket. None edits the text. How far the shape goes without a parser is
// in view/DECISIONS.md ("Expand selection without a parser").

func init() {
	for _, c := range []Command{
		{Name: "select.expand", Doc: "grow every selection one step: word, inside the quotes or brackets, with them, the next pair out, the line, the block, the file",
			Flags: FlagMotion | FlagQuiet,
			Run:   func(cx *Ctx, _ Args) Result { return cx.Ed.expandSel() }},
		{Name: "select.shrink", Doc: "take back the latest expand selection",
			Flags: FlagMotion | FlagQuiet,
			Run:   func(cx *Ctx, _ Args) Result { return cx.Ed.shrinkSel() }},
		{Name: "select.allOccurrences", Doc: "select every occurrence of the selection (or of the word at the caret, whole words) in the text shown",
			Flags: FlagMotion | FlagQuiet,
			Run: func(cx *Ctx, _ Args) Result {
				return result(cx.Ed.selectAllOccurrences())
			}},
		// FlagQuiet: the jump shows itself (Jump's rule); the keys' least
		// scroll afterwards would replace it.
		{Name: "cursor.matchingBracket", Doc: "move every cursor to the partner of the bracket next to it, or of the pair around it",
			Flags: FlagMotion | FlagQuiet | FlagJump,
			Run:   func(cx *Ctx, _ Args) Result { return result(cx.Ed.matchingBracket(cx.Host)) }},
	} {
		Register(c)
	}
}

// ---------------------------------------------------------------- the expand stack

// growState is the expand selection stack: the selections before each
// expand of one run of presses. It holds while the selection is the one
// the latest expand or shrink left, in the revision it left it in; any
// other selection change, an edit, another command that moves or edits
// (Exec) and focus loss end it.
type growState struct {
	rev   buffer.Rev
	at    selection.Set
	stack []selection.Set
}

func sameSet(a, b selection.Set) bool {
	return a.MainIndex() == b.MainIndex() && a.FirstIndex() == b.FirstIndex() && slices.Equal(a.Ranges(), b.Ranges())
}

// growLive reports whether the expand stack still belongs to the selection.
func (e *Editor) growLive() bool {
	return e.grow != nil && e.grow.rev == e.rev && sameSet(e.grow.at, e.sel)
}

func (e *Editor) expandSel() Result {
	sc := e.newBrScan()
	rs := e.sel.Ranges()
	changed := false
	for i, r := range rs {
		if nr, ok := e.expandOne(sc, r.From(), r.To()); ok {
			rs[i], changed = selection.Range{Anchor: nr.Anchor, Head: nr.Head}, true
		}
	}
	if !changed {
		return Failed
	}
	var stack []selection.Set
	if e.growLive() {
		stack = e.grow.stack
	}
	stack = append(stack, e.sel)
	e.setSel(e.sel.MainIndex(), rs...)
	e.grow = &growState{rev: e.rev, at: e.sel, stack: stack}
	return Done
}

func (e *Editor) shrinkSel() Result {
	if !e.growLive() || len(e.grow.stack) == 0 {
		e.grow = nil
		return Failed
	}
	n := len(e.grow.stack) - 1
	prev := e.grow.stack[n]
	e.setSelFirst(prev.MainIndex(), prev.FirstIndex(), prev.Ranges()...)
	e.grow = &growState{rev: e.rev, at: e.sel, stack: e.grow.stack[:n]}
	return Done
}

// expandOne is the smallest step strictly around [f, t): of the word, the
// quotes or comment it is in, the nearest bracket pair around it (inside,
// then with the brackets), its lines, its block, the parent block, the
// whole text. Within a windowed editor, never past the lines shown.
func (e *Editor) expandOne(sc *brScan, f, t int) (selection.Range, bool) {
	best := selection.Range{Anchor: -1}
	lo, hi := e.bounds()
	consider := func(a, b int) {
		if lo <= a && b <= hi && a <= f && t <= b && (a < f || t < b) && (best.Anchor < 0 || b-a < best.Head-best.Anchor) {
			best = selection.Range{Anchor: a, Head: b}
		}
	}
	// cheap steps first: the scans below read no further than a step
	// smaller than the best so far could reach
	size := func() int {
		if best.Anchor < 0 {
			return hi - lo
		}
		return best.Head - best.Anchor
	}
	if !e.windowed() || !e.win.Hide {
		consider(lo, hi) // the file: always a step, so the scans know their bound
	}
	// room: a step strictly around [f, t) smaller than the best is still
	// possible (none is when the best is one byte more: a line and the
	// file's last newline)
	room := func() bool { return best.Anchor < 0 || best.Head-best.Anchor > t-f+1 }
	regs := sc.regionsAt(f, t)
	if a, b, ok := e.wordRun(f, t); ok {
		// a caret touching a string's quote gets the string before the
		// punctuation beside it (`"a"|, nil`: the string, not ",")
		touch := false
		for _, r := range regs {
			touch = touch || f == t && !r.comment && (r.o == f || r.c+1 == f)
		}
		if first, _ := e.text.Cursor(a).NextRune(); !touch || classOf(first) == classWord {
			consider(a, b)
		}
	}
	consider(e.lineStep(f, t))
	if !room() {
		return best, best.Anchor >= 0
	}
	var reg region
	inside := false
	for _, r := range regs {
		consider(r.inner())
		consider(r.outer())
		if a, b := r.inner(); a <= f && t <= b {
			reg, inside = r, true
		}
	}
	switch {
	case !room():
	case inside:
		inner := sc.narrow(f, t, size())
		inner.in = &reg
		if a, b, ok := inner.pairStep(f, t); ok {
			consider(a, b)
		}
	default:
		if a, b, ok := sc.narrow(f, t, size()).pairStep(f, t); ok {
			consider(a, b)
		}
	}
	if !room() {
		return best, best.Anchor >= 0
	}
	if a, b, ok := e.blockStep(f, t, size()); ok {
		consider(a, b)
	}
	return best, best.Anchor >= 0
}

// wordRun is the word at [f, t) on one line: a caret's word (the word
// character run touching it, else the run of punctuation), or the run of
// one character class a selection lies in.
func (e *Editor) wordRun(f, t int) (int, int, bool) {
	p := e.pt(f)
	if e.pt(t).Line != p.Line || t-f > maxScan {
		return 0, 0, false
	}
	ls, le := f-p.Col, e.text.LineEnd(p.Line)
	after := func(off int) rune { // classSpace at the line's ends
		if off >= le {
			return ' '
		}
		r, _ := e.text.Cursor(off).NextRune()
		return r
	}
	before := func(off int) (rune, int) {
		if off <= ls {
			return ' ', 0
		}
		return e.text.Cursor(off).PrevRune()
	}
	var c charClass
	if f == t {
		pb, _ := before(f)
		ca, cb := wordClass(after(f)), wordClass(pb)
		switch {
		case ca == classWord || cb == classWord:
			c = classWord
		case ca != classSpace:
			c = ca
		case cb != classSpace:
			c = cb
		default:
			return 0, 0, false
		}
	} else {
		c = wordClass(after(f))
		if c == classSpace {
			return 0, 0, false
		}
		cur := e.text.Cursor(f)
		for cur.Offset() < t {
			if r, _ := cur.NextRune(); wordClass(r) != c {
				return 0, 0, false
			}
		}
	}
	a, b := f, t
	for cur := e.text.Cursor(a); a > ls; {
		r, n := cur.PrevRune()
		if n == 0 || wordClass(r) != c {
			break
		}
		a -= n
	}
	for cur := e.text.Cursor(b); b < le; {
		r, n := cur.NextRune()
		if n == 0 || wordClass(r) != c {
			break
		}
		b += n
	}
	a, b = e.snapOff(a, false), e.snapOff(b, true)
	return a, b, a < b
}

// wordClass is classOf for the word step: a quote or a bracket is no
// part of a run of punctuation (it is a boundary, like a blank), so the
// first step never crosses into or out of a string or a pair: `(|"hi")`
// leaves the string and the pair to be the steps.
func wordClass(r rune) charClass {
	if r < utf8.RuneSelf && lexStop[r] {
		return classSpace
	}
	return classOf(r)
}

// indentOf is line l's indentation in columns (a tab is 4) and its width
// in bytes; blank is a line of spaces and tabs only.
func (e *Editor) indentOf(l int) (cols, width int, blank bool) {
	c := e.text.Cursor(e.text.LineStart(l))
	end := e.text.LineEnd(l)
	for c.Offset() < end {
		b, _ := c.NextByte()
		switch b {
		case ' ':
			cols++
		case '\t':
			cols += 4 - cols%4
		default:
			return cols, width, false
		}
		width++
	}
	return cols, width, true
}

// linesOf is the first and last line of [f, t): a range that ends at the
// start of a line does not take that line.
func (e *Editor) linesOf(f, t int) (int, int) {
	l0, l1 := e.pt(f).Line, e.pt(t).Line
	if t > f && l1 > l0 && t == e.text.LineStart(l1) {
		l1--
	}
	return l0, l1
}

// lineStep is the lines of [f, t) from the first one's text (after its
// indentation) to the last one's end, without trailing blanks.
func (e *Editor) lineStep(f, t int) (int, int) {
	l0, l1 := e.linesOf(f, t)
	_, w, _ := e.indentOf(l0)
	a := e.text.LineStart(l0) + w
	b := e.text.LineEnd(l1)
	c := e.text.Cursor(b)
	for c.Offset() > a {
		ch, _ := c.PrevByte()
		if ch != ' ' && ch != '\t' {
			c.NextByte()
			break
		}
	}
	if c.Offset() > a {
		b = c.Offset()
	}
	return min(a, f), max(b, t)
}

// blockStep is the smallest indentation block strictly around [f, t): the
// run of lines at its lines' indentation or deeper, then the line above
// with less indentation and its run, and so on out. Blank lines inside a
// run belong to it; at its edges they do not.
//
// A block of more than size bytes, or reaching more than maxScan from
// [f, t), is not looked for (it would not be the smallest step; a bigger
// one is the file's to give). It reads that much text once.
func (e *Editor) blockStep(f, t, size int) (int, int, bool) {
	lo, hi := e.bounds()
	size = min(size, t-f+2*maxScan)
	first, ls := e.linesIn(max(lo, t-size), min(hi, f+size))
	top := ls[0].start <= lo          // ls starts at the first line shown
	bottom := ls[len(ls)-1].end >= hi // and ends at the last
	l0, l1 := e.linesOf(f, t)
	a, b := l0-first, l1-first
	if a < 0 || b >= len(ls) {
		return 0, 0, false
	}
	big := func(a, b int) bool { return ls[b].end-ls[a].start > size }
	ind := -1
	for l := a; l <= b; l++ {
		if !ls[l].blank && (ind < 0 || ls[l].cols < ind) {
			ind = ls[l].cols
		}
	}
	if ind < 0 {
		ind = 0
	}
	within := func(l, ind int) bool { return ls[l].blank || ls[l].cols >= ind }
	span := func(a, b int) (int, int) {
		for a < b && ls[a].blank {
			a++
		}
		for b > a && ls[b].blank {
			b--
		}
		return ls[a].start, ls[b].end
	}
	for {
		for a > 0 && within(a-1, ind) {
			a--
		}
		for b < len(ls)-1 && within(b+1, ind) {
			b++
		}
		if a == 0 && !top || b == len(ls)-1 && !bottom || big(a, b) {
			return 0, 0, false // it goes on past what was read: too big
		}
		if x, y := span(a, b); x <= f && t <= y && (x < f || t < y) {
			return x, y, true
		}
		// the parent: the nearest line above with less indentation, and
		// what is deeper than it below
		p := a - 1
		for p >= 0 && ls[p].blank {
			p--
		}
		if p < 0 {
			return 0, 0, false
		}
		pi := ls[p].cols
		for b < len(ls)-1 && (ls[b+1].blank || ls[b+1].cols > pi) {
			b++
		}
		a = p
		if b == len(ls)-1 && !bottom || big(a, b) {
			return 0, 0, false
		}
		if x, y := span(a, b); x <= f && t <= y && (x < f || t < y) {
			return x, y, true
		}
		ind = pi
	}
}

// lineInfo is one line as blocks see it: where its text starts and ends
// (without the terminator), its indentation in columns (a tab is 4), and
// whether it is blank (spaces and tabs only).
type lineInfo struct {
	start, end, cols int
	blank            bool
}

// linesIn is the lines holding bytes [a, b] of the text, read at once:
// the first one's number and each one's lineInfo.
func (e *Editor) linesIn(a, b int) (int, []lineInfo) {
	first, last := e.pt(a).Line, e.pt(b).Line
	base := e.text.LineStart(first)
	if n := last - first + 1; (e.text.LineEnd(last)-base)/n > 4096 {
		// long lines: their indentation through a cursor, not a copy of
		// all their text
		ls := make([]lineInfo, 0, n)
		for l := first; l <= last; l++ {
			cols, _, blank := e.indentOf(l)
			ls = append(ls, lineInfo{start: e.text.LineStart(l), end: e.text.LineEnd(l), cols: cols, blank: blank})
		}
		return first, ls
	}
	s := e.text.Slice(base, e.text.LineEnd(last)).String()
	ls := make([]lineInfo, 0, last-first+1)
	for {
		n := strings.IndexByte(s, '\n')
		line := s
		if n >= 0 {
			line = s[:n]
		}
		line = strings.TrimSuffix(line, "\r")
		li := lineInfo{start: base, end: base + len(line), blank: true}
		for i := 0; i < len(line); i++ {
			if c := line[i]; c == ' ' {
				li.cols++
			} else if c == '\t' {
				li.cols += 4 - li.cols%4
			} else {
				li.blank = false
				break
			}
		}
		ls = append(ls, li)
		if n < 0 {
			return first, ls
		}
		s, base = s[n+1:], base+n+1
	}
}

// ---------------------------------------------------------------- brackets, quotes, comments

// A brScan finds brackets the way a person reads them without a parser:
// ( ) [ ] { } outside quoted strings and line comments, or, for a place
// inside one string or comment, within it only. A string is "...", `...`
// or '...' (a ' after a letter or digit is an apostrophe), on one line,
// with backslash escapes except in `...`. Block comments and strings
// across lines are not known. It reads the text between lo and hi (whole
// lines) once, at its first question.
type brScan struct {
	t      rope.Rope
	marker string
	lo, hi int // what may be read: a windowed editor's lines, narrowed (narrow)
	in     *region
	lexed  *lexedText
	marks  *lineMarks // the editor's, of this revision
}

// lineMarks are places of one long line, every markEvery bytes, where the
// lexer is outside any string or comment, of one revision: a later scan of
// that line starts at the nearest one before what it asks about instead of
// the line's start (where strings are is known from there). Kept by the
// editor across presses (Editor.lexMarks); another revision drops them.
type lineMarks struct {
	rev  buffer.Rev
	at   map[int][]int  // by line: each long line's own (several cursors, several lines)
	text map[int]string // by line: a long line's text, read from the rope once (maxLineCache bytes in all)
	held int
}

// maxLineCache bounds the long lines' text lineMarks keeps.
const maxLineCache = 32 << 20

// lineText is long line l's text from base (in it) to its end, read once
// per revision.
func (s *brScan) lineText(l, ls, le, base int) string {
	if s.marks == nil {
		return s.t.Slice(base, le).String()
	}
	str, ok := s.marks.text[l]
	if !ok {
		str = s.t.Slice(ls, le).String()
		if s.marks.held+len(str) > maxLineCache {
			clear(s.marks.text)
			s.marks.held = 0
		}
		s.marks.text[l] = str
		s.marks.held += len(str)
	}
	return str[base-ls:]
}

const markEvery = 64 << 10

type region struct {
	o, c    int // the opening delimiter's offset; the closing quote's (a comment: the end of its text)
	open    int // the opening delimiter's length (a comment's: with the blanks after it)
	comment bool
}

func (r region) inner() (int, int) { return r.o + r.open, r.c }

func (r region) outer() (int, int) {
	if r.comment {
		return r.o, r.c
	}
	return r.o, r.c + 1
}

// lexedText is what lex found in some lines: the offsets of the brackets
// outside strings and comments, sorted, and the strings and comments.
type lexedText struct {
	brs  []int
	chs  []byte // the bracket at each of brs
	regs []region
	// sink, if set, is given each bracket instead of brs and chs; false
	// stops the lex (stop is then set)
	sink func(pos int, ch byte) bool
	stop bool
}

func (e *Editor) newBrScan() *brScan {
	lo, hi := e.bounds()
	if e.windowed() && e.win.Hide {
		lo, hi = 0, -1
	}
	if e.lexMarks == nil || e.lexMarks.rev != e.rev {
		e.lexMarks = &lineMarks{rev: e.rev, at: map[int][]int{}, text: map[int]string{}}
	}
	return &brScan{t: e.text, marker: lineComment(e.Doc.Path), lo: lo, hi: hi, marks: e.lexMarks}
}

// maxScan is how far from the selection a scan for brackets or a block
// reads, each way: a pair or block reaching further is not found.
const maxScan = 1 << 20

// narrow is s reading only what a pair around [f, t) of at most size bytes
// (and within maxScan of it) could hold. A pair found inside is a true pair:
// every bracket between its two is inside too.
func (s *brScan) narrow(f, t, size int) *brScan {
	n := *s
	n.lo = max(s.lo, t-size, f-maxScan)
	n.hi = min(s.hi, f+size, t+maxScan)
	n.lexed = nil
	return &n
}

func isOpen(b byte) bool  { return b == '(' || b == '[' || b == '{' }
func isClose(b byte) bool { return b == ')' || b == ']' || b == '}' }

func brKind(b byte) int {
	switch b {
	case '(', ')':
		return 0
	case '[', ']':
		return 1
	}
	return 2
}

func (s *brScan) byteAt(off int) byte {
	if off < 0 || off >= s.t.Len() {
		return 0
	}
	b, _ := s.t.Cursor(off).NextByte()
	return b
}

// lexLine adds what line str (without its terminator), at offset base,
// holds of [from, to] to x: the brackets in [from, to), the strings and the
// comment that reach into it. The line before from is read only to know
// where strings are; after to it stops (only a string open at to is read
// to its end). So a long line costs what lies before the place, not a
// record of all of it.
func (s *brScan) lexLine(str string, base int, x *lexedText, from, to int) {
	s.lexLineMid(str, base, false, x, from, to)
}

// blankBefore reports whether byte i of str (from base; mid: base is
// inside a line) is at a line's start or after a blank.
func (s *brScan) blankBefore(str string, base int, mid bool, i int) bool {
	if i > 0 {
		return str[i-1] == ' ' || str[i-1] == '\t'
	}
	if !mid {
		return true
	}
	b := s.byteAt(base - 1)
	return b == ' ' || b == '\t'
}

// lexLineAt is lexLine of line l, its text read from the line's mark at or
// before from (the start for a short line): a long line is not copied whole
// for a question about its end.
func (s *brScan) lexLineAt(l int, x *lexedText, from, to int) {
	ls, le := s.t.LineStart(l), s.t.LineEnd(l)
	base := ls
	if s.marks != nil && le-ls > markEvery {
		if at := s.marks.at[l]; len(at) > 0 {
			if k, _ := slices.BinarySearch(at, from+1); k > 0 {
				base = at[k-1]
			}
		}
	}
	str := ""
	if le-ls > markEvery {
		str = s.lineText(l, ls, le, base)
	} else {
		str = s.t.Slice(base, le).String()
	}
	s.lexLineMid(str, base, base != ls, x, from, to)
}

// lexLineMid is lexLine of str, the text of a line from base to its end;
// mid: base is a mark inside the line, not its start.
func (s *brScan) lexLineMid(str string, base int, mid bool, x *lexedText, from, to int) {
	str = strings.TrimSuffix(str, "\r")
	var m0 byte
	if s.marker != "" {
		m0 = s.marker[0]
	}
	start, line, marked := 0, -1, false
	var at []int
	if s.marks != nil && (mid || len(str) > markEvery) {
		line, marked = s.t.OffsetToPoint(base).Line, true
		at = s.marks.at[line]
		if k, _ := slices.BinarySearch(at, from+1); k > 0 {
			start = max(0, at[k-1]-base) // nothing before it reaches from
		}
		defer func() { s.marks.at[line] = at }()
	}
	next := base + markEvery // the next place to mark
	if len(at) > 0 {
		next = at[len(at)-1] + markEvery
	}
	for i := start; i < len(str) && base+i <= to; i++ {
		if marked && base+i >= next { // outside any string here: a mark
			at = append(at, base+i)
			next = base + i + markEvery
		}
		ch := str[i]
		if !lexStop[ch] && (ch != m0 || m0 == 0) {
			continue // neither a quote, a bracket nor a comment
		}
		if s.marker != "" && strings.HasPrefix(str[i:], s.marker) && (s.marker != "#" || s.blankBefore(str, base, mid, i)) {
			end := len(strings.TrimRight(str, " \t"))
			open := len(s.marker) // the inside starts after the marker's blanks
			for i+open < end && (str[i+open] == ' ' || str[i+open] == '\t') {
				open++
			}
			x.regs = append(x.regs, region{o: base + i, c: base + end, open: open, comment: true})
			return
		}
		switch {
		case ch == '"' || ch == '`' || ch == '\'':
			if ch == '\'' && i > 0 {
				if r, _ := utf8.DecodeLastRuneInString(str[:i]); classOf(r) == classWord {
					continue // an apostrophe
				}
			}
			j := i + 1
			for ; j < len(str) && str[j] != ch; j++ {
				if str[j] == '\\' && ch != '`' {
					j++
				}
			}
			if j < len(str) {
				if base+j >= from && x.sink == nil { // a sink takes brackets only
					x.regs = append(x.regs, region{o: base + i, c: base + j, open: 1})
				}
				i = j
			}
		case (isOpen(ch) || isClose(ch)) && base+i >= from && base+i < to:
			if x.sink != nil {
				if !x.sink(base+i, ch) {
					x.stop = true
					return
				}
				continue
			}
			x.brs = append(x.brs, base+i)
			x.chs = append(x.chs, ch)
		}
	}
}

var lexStop = func() (t [256]bool) {
	for _, c := range []byte("\"'`()[]{}") {
		t[c] = true
	}
	return t
}()

// lexRange lexes the whole lines holding [a, b] and keeps the brackets in
// [a, b).
func (s *brScan) lexRange(a, b int) *lexedText {
	x := &lexedText{}
	s.lexInto(x, a, b)
	if x.sink == nil {
		i, _ := slices.BinarySearch(x.brs, a)
		j, _ := slices.BinarySearch(x.brs, b)
		x.brs, x.chs = x.brs[i:j], x.chs[i:j]
	}
	return x
}

// lexInto lexes the whole lines holding [a, b] into x, the brackets in
// [a, b) only, until x's sink stops it.
func (s *brScan) lexInto(x *lexedText, a, b int) {
	if a >= b {
		return
	}
	first, last := s.t.OffsetToPoint(a).Line, s.t.OffsetToPoint(b).Line
	base := s.t.LineStart(first)
	if span := s.t.LineEnd(last) - base; last-first < 64 && span > 4*markEvery {
		for l := first; l <= last && !x.stop; l++ { // a few long lines: each from its mark
			s.lexLineAt(l, x, a, b)
		}
		return
	}
	str := s.t.Slice(base, s.t.LineEnd(last)).String()
	for {
		n := strings.IndexByte(str, '\n')
		line := str
		if n >= 0 {
			line = str[:n]
		}
		s.lexLine(line, base, x, a, b)
		if n < 0 || x.stop {
			break
		}
		str, base = str[n+1:], base+n+1
	}
}

// lex is the counting brackets of s, sorted: outside strings and comments
// between lo and hi, or the brackets inside the region s is in.
func (s *brScan) lex() *lexedText {
	if s.lexed != nil {
		return s.lexed
	}
	if s.in == nil {
		s.lexed = s.lexRange(s.lo, s.hi)
		return s.lexed
	}
	x := &lexedText{}
	a, b := s.in.inner()
	a, b = max(a, s.lo), min(b, s.hi)
	if a < b { // narrow's bounds may fall inside a character; brackets are ASCII
		a, b = s.t.ClipOffset(a, rope.Right), s.t.ClipOffset(b, rope.Left)
	}
	if a < b {
		for i, ch := range []byte(s.t.Slice(a, b).String()) {
			if isOpen(ch) || isClose(ch) {
				x.brs = append(x.brs, a+i)
				x.chs = append(x.chs, ch)
			}
		}
	}
	s.lexed = x
	return x
}

// regionsAt is the strings and comment of [f, t)'s line that reach it or
// touch it (a caret just before an opening quote or after a closing one).
func (s *brScan) regionsAt(f, t int) []region {
	l := s.t.OffsetToPoint(f).Line
	if s.t.OffsetToPoint(t).Line != l {
		return nil
	}
	// a string or comment around [f, t) or touching it starts at or before
	// f; the lex goes no further (a string open there is read to its end)
	var x lexedText
	s.lexLineAt(l, &x, f-1, f)
	return x.regs
}

// regionAround is the string or comment whose inside holds [f, t).
func (s *brScan) regionAround(f, t int) (region, bool) {
	for _, r := range s.regionsAt(f, t) {
		if a, b := r.inner(); a <= f && t <= b {
			return r, true
		}
	}
	return region{}, false
}

// isBr reports whether off holds a bracket that counts here.
func (s *brScan) isBr(off int) bool {
	_, found := slices.BinarySearch(s.lex().brs, off)
	return found
}

// partnerAt is the index of the partner of bracket i of x: the bracket of
// its kind that closes it (or that it closes), others not counting.
func partnerAt(x *lexedText, i int) (int, bool) {
	ch := x.chs[i]
	k, depth := brKind(ch), 0
	step := 1
	if isClose(ch) {
		step = -1
	}
	for j := i + step; j >= 0 && j < len(x.brs); j += step {
		b := x.chs[j]
		if brKind(b) != k {
			continue
		}
		if isOpen(b) == isOpen(ch) {
			depth++
		} else if depth == 0 {
			return j, true
		} else {
			depth--
		}
	}
	return 0, false
}

// partner is the bracket that closes the opener at off, or opens the
// closer at off. Brackets of other kinds do not count.
func (s *brScan) partner(off int) (int, bool) {
	x := s.lex()
	i, ok := slices.BinarySearch(x.brs, off)
	if !ok {
		return 0, false
	}
	j, ok := partnerAt(x, i)
	if !ok {
		return 0, false
	}
	return x.brs[j], true
}

// around calls yield with the bracket pairs around [f, t), nearest first:
// pairs whose brackets hold it (an opener at f counts), until yield
// returns false.
func (s *brScan) around(f, t int, yield func(o, c int) bool) {
	x := s.lex()
	i, ok := slices.BinarySearch(x.brs, f)
	if ok && isOpen(x.chs[i]) {
		i++ // the opener at f counts
	}
	var depth [3]int
	for i--; i >= 0; i-- {
		b := x.chs[i]
		k := brKind(b)
		if isClose(b) {
			depth[k]++
			continue
		}
		if depth[k] > 0 {
			depth[k]--
			continue
		}
		j, ok := partnerAt(x, i)
		if !ok || x.brs[j]+1 < t {
			continue
		}
		if !yield(x.brs[i], x.brs[j]) {
			return
		}
	}
}

// pairStep is the smallest of the nearest pair's inside and the pair
// itself strictly around [f, t).
func (s *brScan) pairStep(f, t int) (a, b int, found bool) {
	if s.in == nil {
		return s.pairStream(f, t)
	}
	return s.pairAround(f, t)
}

// pairAround is pairStep from the lexed brackets (around).
func (s *brScan) pairAround(f, t int) (a, b int, found bool) {
	s.around(f, t, func(o, c int) bool {
		if o+1 <= f && t <= c && (o+1 < f || t < c) {
			a, b, found = o+1, c, true
		} else if o <= f && t <= c+1 && (o < f || t < c+1) {
			a, b, found = o, c+1, true
		}
		return !found
	})
	return a, b, found
}

// pairStream is pairStep in one pass over the text, recording nothing: a
// stack of openers per kind pairs brackets as they come (a kind's depth
// ignores the others, as partner does), the openers still open at f are
// the candidates, nearest first, and the pass stops when the nearest one
// that is a step is known. Same answers as pairAround
// (TestPairStreamAgrees); a whole 5 MB line costs a lex, not a million
// recorded brackets.
func (s *brScan) pairStream(f, t int) (a, b int, found bool) {
	var st [3][]int
	var cands []int // the openers open at f, nearest first
	partner := map[int]int{}
	switched, next := false, 0
	start := func() {
		switched = true
		for k := range st {
			cands = append(cands, st[k]...)
		}
		slices.Sort(cands)
		slices.Reverse(cands)
	}
	// try takes the candidates in order while their partners are known
	// (all, at the end: an opener never closed has none)
	try := func(end bool) bool {
		for next < len(cands) {
			o := cands[next]
			c, ok := partner[o]
			if !ok && !end {
				return false
			}
			next++
			if !ok || c+1 < t {
				continue
			}
			if o+1 <= f && t <= c && (o+1 < f || t < c) {
				a, b, found = o+1, c, true
				return true
			}
			if o <= f && t <= c+1 && (o < f || t < c+1) {
				a, b, found = o, c+1, true
				return true
			}
		}
		return false
	}
	x := &lexedText{sink: func(pos int, ch byte) bool {
		if !switched && (pos > f || pos == f && !isOpen(ch)) {
			if start(); len(cands) == 0 {
				return false
			}
		}
		k := brKind(ch)
		if isOpen(ch) {
			st[k] = append(st[k], pos)
			return true
		}
		if n := len(st[k]); n > 0 {
			o := st[k][n-1]
			st[k] = st[k][:n-1]
			if switched && o <= f {
				partner[o] = pos
				return !try(false)
			}
		}
		return true
	}}
	s.lexInto(x, s.lo, s.hi)
	if !switched {
		start()
	}
	if !found {
		try(true)
	}
	return a, b, found
}

// ---------------------------------------------------------------- matching bracket

// matchingBracket moves every cursor to the partner of the bracket after
// it (to just before the partner), else of the bracket before it (to just
// after the partner), else of the nearest pair around it (to just before
// its closer). A cursor with none stays. It reports whether any moved.
func (e *Editor) matchingBracket(h port.Host) bool {
	sc := e.newBrScan()
	rs := e.sel.Ranges()
	moved := false
	for i, r := range rs {
		p := r.Head
		to, ok := e.bracketTarget(sc, p)
		if !ok {
			continue
		}
		rs[i], moved = selection.Caret(to), true
	}
	if !moved {
		e.msg = "no bracket here to match"
		return false
	}
	if len(rs) == 1 {
		e.Jump(h, rs[0].Head, rs[0].Head)
		return true
	}
	e.jumpSel(h, e.sel.MainIndex(), rs...)
	return true
}

func (e *Editor) bracketTarget(sc *brScan, p int) (int, bool) {
	sc = sc.narrow(p, p, 2*maxScan)
	try := func(s *brScan) (int, bool) {
		if s.isBr(p) {
			if q, ok := s.partner(p); ok {
				return q, true
			}
		}
		if s.isBr(p - 1) {
			if q, ok := s.partner(p - 1); ok {
				return q + 1, true
			}
		}
		to, found := 0, false
		s.around(p, p, func(_, c int) bool { to, found = c, true; return false })
		return to, found
	}
	if reg, ok := sc.regionAround(p, p); ok {
		inner := *sc
		inner.in, inner.lexed = &reg, nil
		if to, ok := try(&inner); ok {
			return to, true
		}
		a, b := reg.outer()
		to, found := 0, false
		sc.around(a, b, func(_, c int) bool { to, found = c, true; return false })
		return to, found
	}
	return try(sc)
}

// ---------------------------------------------------------------- select all occurrences

// maxOccurrences is the most selections select all occurrences makes.
const maxOccurrences = 100_000

// selectAllOccurrences selects every occurrence of the main selection's
// text (a caret: the word at it, whole words only, as add next occurrence
// starts) in the text shown; the main range stays the one it was and is
// the first (esc keeps it).
func (e *Editor) selectAllOccurrences() bool {
	main := e.sel.Main()
	from, to, whole := main.From(), main.To(), false
	if main.Empty() {
		a, b, ok := e.wordRun(main.Head, main.Head)
		if !ok {
			e.msg = "No word at cursor"
			return false
		}
		first, _ := e.text.Cursor(a).NextRune()
		from, to, whole = a, b, classOf(first) == classWord
	}
	if to-from > 1<<20 {
		e.msg = "selection too long to search for"
		return false
	}
	lo, hi := e.bounds()
	if e.windowed() && e.win.Hide {
		return false
	}
	needle := e.text.Slice(from, to).String()
	isWordAt := func(off int, back bool) bool {
		if back && off <= 0 || !back && off >= e.text.Len() {
			return false
		}
		c := e.text.Cursor(off)
		var r rune
		if back {
			r, _ = c.PrevRune()
		} else {
			r, _ = c.NextRune()
		}
		return classOf(r) == classWord
	}
	// Occurrences are found left to right, none overlapping another: before
	// the main range only ones that end by its start, then the main range
	// itself, then after it. Each takes the main range's direction.
	back := main.Head < main.Anchor
	mk := func(a, b int) selection.Range {
		if back {
			return selection.Range{Anchor: b, Head: a}
		}
		return selection.Range{Anchor: a, Head: b}
	}
	var rs []selection.Range
	tooMany := false
	room := maxOccurrences - 1 // the main range is one of them
	add := func(at int) (bool, bool) {
		end := at + len(needle)
		if whole && (isWordAt(at, true) || isWordAt(end, false)) {
			return false, true
		}
		if e.snapOff(at, false) != at || e.snapOff(end, false) != end {
			return false, true
		}
		if room == 0 {
			tooMany = true
			return false, false
		}
		room--
		rs = append(rs, mk(at, end))
		return true, true
	}
	findAll(e.text, needle, lo, max(lo, from), add)
	mi := len(rs)
	if main.Empty() {
		rs = append(rs, mk(from, to))
	} else {
		rs = append(rs, main)
	}
	if !tooMany {
		findAll(e.text, needle, min(to, hi), hi, add)
	}
	if tooMany {
		e.msg = fmt.Sprintf("more than %d occurrences: not selected", maxOccurrences)
		return false
	}
	e.setSelFirst(mi, mi, rs...)
	if len(rs) == 1 {
		e.msg = "no other occurrence"
	}
	return true
}

// findAll calls f with the offset of each occurrence of needle in bytes
// [from, to) of r, left to right, none overlapping the one before, until f
// says no more. A match f does not take does not hide the ones that
// overlap it. It reads the rope's chunks once.
func findAll(r rope.Rope, needle string, from, to int, f func(at int) (took, more bool)) {
	if from >= to || needle == "" {
		return
	}
	carry, base, next := "", from, from
	for ch := range r.Chunks(from, to) {
		buf := ch
		if carry != "" {
			buf = carry + ch
		}
		bstart := base - len(carry)
		for i := max(0, next-bstart); i+len(needle) <= len(buf); {
			j := strings.Index(buf[i:], needle)
			if j < 0 {
				break
			}
			at := bstart + i + j
			took, more := f(at)
			if !more {
				return
			}
			if !took { // refused (not on caret stops): the next may start inside it
				next, i = at+1, i+j+1
				continue
			}
			next = at + len(needle)
			i += j + len(needle)
		}
		keep := min(len(buf), len(needle)-1)
		for keep > 0 && keep < len(buf) && !utf8.RuneStart(buf[len(buf)-keep]) {
			keep--
		}
		carry = buf[len(buf)-keep:]
		base += len(ch)
	}
}

// quickStop reports, cheaply, that off is a caret stop of t, from the
// two runes around it alone. Most grapheme cluster rules look at those two
// runes only; the ones that look further back (emoji joined by ZWJ,
// regional indicator pairs, Indic conjuncts) all need the rune before to be
// a ZWJ, a regional indicator or a mark, and then it says nothing. Two ASCII
// bytes that are not CR LF answer without decoding. False says nothing.
func quickStop(t rope.Rope, off int) bool {
	if off <= 0 || off >= t.Len() {
		return off == 0 || off == t.Len()
	}
	c := t.Cursor(off - 1)
	b0, _ := c.NextByte()
	b1, _ := c.NextByte()
	if b0 < utf8.RuneSelf && b1 < utf8.RuneSelf {
		return !(b0 == '\r' && b1 == '\n')
	}
	c = t.Cursor(off)
	p, np := c.PrevRune()
	c = t.Cursor(off)
	n, nn := c.NextRune()
	if p == utf8.RuneError || n == utf8.RuneError || np == 0 || nn == 0 ||
		p == 0x200D || p >= 0x1F1E6 && p <= 0x1F1FF || unicode.In(p, unicode.Mn, unicode.Me, unicode.Mc) {
		return false
	}
	var buf [8]byte
	k := utf8.EncodeRune(buf[:], p)
	m := utf8.EncodeRune(buf[k:], n)
	return SnapStop(string(buf[:k+m]), k) == k
}
