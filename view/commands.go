package view

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/history"
	"github.com/somefunprojects/kaagaz/text/rope"
	"github.com/somefunprojects/kaagaz/text/selection"
	"github.com/somefunprojects/kaagaz/view/mdstyle"
)

// selRecord is a selection and the revision its offsets belong to.
type selRecord struct {
	rev  buffer.Rev
	sel  selection.Set
	auto []autoSaved // the auto blanks of that moment (autoindent.go)
}

// selRec is the record of the selection now.
func (e *Editor) selRec() selRecord {
	return selRecord{e.rev, e.sel, autoSave(e.auto)}
}

// addCursorVert adds a caret on the line above or below the outermost one.
func (e *Editor) addCursorVert(dir int) bool {
	rs := e.sel.Ranges()
	edge := rs[0]
	if dir > 0 {
		edge = rs[len(rs)-1]
	}
	if e.shaper == nil {
		return false
	}
	// A windowed editor (an excerpt) adds a cursor only on a line it shows:
	// at its edge nothing is added and the strip says so (a cursor clamped
	// back onto the edge line would type every key twice on it).
	shown := func(line int) bool {
		if !e.windowed() {
			return true
		}
		if !e.win.Hide && line >= e.win.First && line <= e.win.Last {
			return true
		}
		e.msg = "no cursor added: this excerpt shows no line below"
		if dir < 0 {
			e.msg = "no cursor added: this excerpt shows no line above"
		}
		return false
	}
	if e.wrapW > 0 { // on the row above or below, which may be of the same line
		line, row, x := e.caretPos(edge.Head)
		line, row, out := e.rowStep(line, row, dir)
		if out != 0 || !shown(line) {
			return false
		}
		off, up := e.offAtRowX(line, row, x)
		var ups []int
		if e.upRev == e.rev {
			ups = slices.Clone(e.up)
		}
		if up {
			ups = append(ups, off)
		}
		rs = append(rs, selection.Caret(off))
		e.setSel(len(rs)-1, rs...)
		e.setUp(ups...)
		return true
	}
	from := e.pt(edge.Head).Line
	l := e.shownStep(from, dir) // over a fold to the next shown line (fold.go)
	if l == from || l < 0 || l >= e.text.LineCount() || e.hiddenTo(l) >= 0 || !shown(l) {
		return false
	}
	rs = append(rs, selection.Caret(e.offAtX(l, e.caretX(edge.Head))))
	e.setSel(len(rs)-1, rs...)
	return true
}

// ---------------------------------------------------------------- edits

// remember records the selection before the entry at rev, to restore on
// undo. The table is bounded; a forgotten entry falls back to a caret at
// the change.
func (e *Editor) remember(rev buffer.Rev, r selRecord) {
	if len(e.selAt) >= 4096 {
		for k := range e.selAt {
			if k+2048 < rev {
				delete(e.selAt, k)
			}
		}
	}
	e.selAt[rev] = r
}

// mapEndsRight is the rule, for an own edit that was rebased, of commands
// whose selections keep covering the same text: both ends move with it.
func mapEndsRight(cs change.Set, sel selection.Set) selection.Set {
	rs := sel.Ranges()
	for i, r := range rs {
		a, _ := cs.MapPos(r.Anchor, rope.Right, change.Simple)
		h, _ := cs.MapPos(r.Head, rope.Right, change.Simple)
		rs[i] = selection.Range{Anchor: a, Head: h}
	}
	out, _ := keepFirst(sel, sel.MainIndex(), rs...)
	return out
}

// caretsAfter returns a caret after the text of each edit, in the
// coordinates of the edited text. The edits are sorted and disjoint.
func caretsAfter(edits []change.Replace) []selection.Range { return caretsAt(edits, nil) }

// caretsAt is caretsAfter with the caret at byte at[i] of each text (at
// nil: after it).
func caretsAt(edits []change.Replace, at []int) []selection.Range {
	rs := make([]selection.Range, len(edits))
	delta := 0
	for i, ed := range edits {
		c := len(ed.Text)
		if at != nil {
			c = at[i]
		}
		rs[i] = selection.Caret(ed.Start + delta + c)
		delta += len(ed.Text) - (ed.End - ed.Start)
	}
	return rs
}

// replaceEach replaces, for every range, the span f returns with the text
// f returns, and leaves a caret after each text. Spans that overlap (two
// carets deleting the same word) are cut so that each byte goes once.
func (e *Editor) replaceEach(group buffer.GroupHint, f func(i int, r selection.Range) (from, to int, text string)) bool {
	edits := make([]change.Replace, len(e.rs))
	prev := 0
	for i, r := range e.rs {
		from, to, text := f(i, r)
		from = max(from, prev)
		to = max(to, from)
		edits[i], prev = change.Replace{Start: from, End: to, Text: text}, to
	}
	main := e.sel.MainIndex()
	return e.commit(edits, group, ownEdit{after: func() (int, []selection.Range) { return main, caretsAfter(edits) }})
}

// insert types text at every cursor, replacing the selections.
func (e *Editor) insert(text string, group buffer.GroupHint) bool {
	text = strings.ToValidUTF8(text, "�")
	return e.replaceEach(group, func(_ int, r selection.Range) (int, int, string) { return r.From(), r.To(), text })
}

// inProseText reports whether line is Markdown prose in Prose Mode outside
// fenced/indented code blocks (where code auto-brackets and tab indents are
// disabled and smart prose Enter applies).
func (e *Editor) inProseText(line int) bool {
	if !e.proseOn() || line < 0 || line >= e.text.LineCount() {
		return false
	}
	k := e.mdKind(line)
	return k != mdstyle.FenceBody && k != mdstyle.ICode
}

// proseContentStart returns the byte column where line's Markdown content
// starts (after list/heading/quote markers) for motionLineStartTo, or 0.
func (e *Editor) proseContentStart(line int) int {
	if !e.inProseText(line) {
		return 0
	}
	md := e.mdOf(line)
	if md == nil || md.pre <= 0 {
		return 0
	}
	switch md.kind {
	case mdstyle.Blank, mdstyle.Fence, mdstyle.Rule, mdstyle.Underline, mdstyle.TDelim:
		return 0
	}
	lineLen := e.text.LineEnd(line) - e.text.LineStart(line)
	if md.pre > lineLen {
		return lineLen
	}
	return md.pre
}

// parseProsePrefix parses leading blockquote ('> ') and list ('- ', '* ', '+ ',
// '1. ', '1) ', and optional task '[ ] '/'[x] ') container layers from a
// Markdown prose line's parsed container prefix s (line[:md.pre]). Container
// layers may nest arbitrarily (e.g. "- - ", "- > ", "> - ") and list markers
// may be followed by spaces or tabs. When fenceOpen is true (an opening code
// fence such as "- ```go", "- - ```go", or "-\t```go"), every list layer emits
// content-indent spaces matching its visual column width (while blockquote
// layers keep "> ") so the new line stays inside the code block rather than
// starting a new list item. For non-fence lines, outer list layers emit their
// content-indent spaces and the innermost list layer continues its marker.
// It returns:
//   - end: byte offset where content begins;
//   - next: the continuation prefix for Enter on a non-empty item;
//   - outdent: what replaces the line when Enter is pressed on an empty prefix;
//   - ok: whether a list or blockquote prefix was found.
func parseProsePrefix(s string, fenceOpen bool) (end int, next, outdent string, ok bool) {
	s = strings.TrimSuffix(s, "\r")
	type piece struct {
		raw      string
		next     string
		list     bool
		ind      int // leading space count inside raw
		startCol int // visual column where raw begins
		endCol   int // visual column where raw ends
	}
	advCol := func(c int, b byte) int {
		if b == '\t' {
			return c + (4 - c%4)
		}
		return c + 1
	}
	var pieces []piece
	i, col := 0, 0
	for i < len(s) {
		j, c := i, col
		for j < len(s) && (s[j] == ' ' || s[j] == '\t') {
			c = advCol(c, s[j])
			j++
		}
		if j >= len(s) {
			break
		}
		// Blockquote layer: up to 3 columns of leading blanks + '>' + optional space/tab.
		if s[j] == '>' && c-col <= 3 {
			k, nc := j+1, c+1
			addSpace := ""
			if k < len(s) && (s[k] == ' ' || s[k] == '\t') {
				nc = advCol(nc, s[k])
				k++
			} else {
				addSpace = " "
			}
			raw := s[i:k]
			pieces = append(pieces, piece{raw: raw, next: raw + addSpace, startCol: col, endCol: nc})
			i, col = k, nc
			continue
		}
		// List item marker: (- | * | + | N. | N)) + (' ' | '\t') [+ checkbox].
		ind := j - i
		mkLen := 0
		nextMk := ""
		switch s[j] {
		case '-', '*', '+':
			if j+1 < len(s) && (s[j+1] == ' ' || s[j+1] == '\t') {
				mkLen = 1
				nextMk = s[i : j+2]
			}
		default:
			if s[j] >= '0' && s[j] <= '9' {
				d := j
				for d < len(s) && d-j < 9 && s[d] >= '0' && s[d] <= '9' {
					d++
				}
				if d > j && d+1 < len(s) && (s[d] == '.' || s[d] == ')') && (s[d+1] == ' ' || s[d+1] == '\t') {
					if num, err := strconv.Atoi(s[j:d]); err == nil {
						mkLen = d - j + 1
						nextMk = s[i:j] + strconv.Itoa(num+1) + string(s[d]) + string(s[d+1])
					}
				}
			}
		}
		if mkLen == 0 {
			break
		}
		mkEnd := j + mkLen + 1
		nc := advCol(c+mkLen, s[j+mkLen])
		if rem := s[mkEnd:]; len(rem) >= 3 && rem[0] == '[' && rem[2] == ']' && (rem[1] == ' ' || rem[1] == 'x' || rem[1] == 'X') {
			if len(rem) >= 4 && rem[3] == ' ' {
				mkEnd += 4
				nc += 4
				nextMk += "[ ] "
			} else if len(rem) == 3 {
				mkEnd += 3
				nc += 3
				nextMk += "[ ] "
			}
		}
		pieces = append(pieces, piece{raw: s[i:mkEnd], next: nextMk, list: true, ind: ind, startCol: col, endCol: nc})
		i, col = mkEnd, nc
	}
	if len(pieces) == 0 {
		return 0, "", "", false
	}
	// Trailing blanks in s[i:] (e.g. extra spaces after "- " in "-   ```go")
	// are part of the last container's content column when fenceOpen is true.
	tailCol := col
	if i < len(s) && strings.Trim(s[i:], " \t") == "" {
		for k := i; k < len(s); k++ {
			tailCol = advCol(tailCol, s[k])
		}
	}
	var nb strings.Builder
	for idx, p := range pieces {
		isLast := idx == len(pieces)-1
		if p.list && (fenceOpen || !isLast) {
			endC := p.endCol
			if fenceOpen && isLast {
				endC = tailCol
			}
			nb.WriteString(strings.Repeat(" ", max(0, endC-p.startCol)))
		} else {
			nb.WriteString(p.next)
		}
	}
	last := pieces[len(pieces)-1]
	var ob strings.Builder
	if len(pieces) > 1 {
		// Nested container (e.g. "> > ", "> - ", "- - "): drop the innermost layer.
		for _, p := range pieces[:len(pieces)-1] {
			ob.WriteString(p.raw)
		}
	} else if last.list && last.ind >= 2 {
		// Indented list item (e.g. "  - "): outdent by one 2-space level.
		ob.WriteString(last.raw[2:])
	}
	return i, nb.String(), ob.String(), true
}

// newline breaks the line at every cursor, replacing the selections. The
// new line keeps the line's leading whitespace up to the caret. When the
// text before the caret ends, blanks aside, in an opener ({, ( or [) the
// new line gets one more level (unit); when the text after the caret
// starts, blanks aside, with its closer, the closer goes on a line of its
// own below at the line's indentation, the blanks before it dropped, and
// the caret stays on the indented line between. Brackets are read as text:
// inside strings and comments too (DECISIONS E5). PlainEnter or plain
// (Shift+Enter in Prose Mode): none of the auto-bracket or prose list/quote
// continuations run.
func (e *Editor) newline(plain bool) bool {
	eol := e.eol()
	edits := make([]change.Replace, len(e.rs))
	at := make([]int, len(e.rs))
	prosePrefixes := make([]string, len(e.rs))
	prev := 0
	for i, r := range e.rs {
		from, to := r.From(), r.To()
		p := e.pt(from)
		ls := from - p.Col
		ws := e.text.Slice(ls, ls+min(e.lt().leadingWS(p.Line), p.Col)).String()
		inProse := e.inProseText(p.Line)
		if !plain && inProse && !e.PlainEnter {
			md := e.mdOf(p.Line)
			if md != nil && md.kind != mdstyle.Rule && md.kind != mdstyle.Underline && md.kind != mdstyle.TDelim {
				le := e.text.LineEnd(p.Line)
				if le-ls <= longLineBytes {
					lineStr := e.line(p.Line)
					preStr := lineStr[:min(md.pre, len(lineStr))]
					preEnd, preNext, preOut, ok := parseProsePrefix(preStr, md.fenceOpen)
					if !ok && r.Empty() {
						// CommonMark treats an empty list marker right after a
						// list item's paragraph (e.g. "- item\n- " or "1. a\n2. ")
						// as a lazy continuation (md.pre == 0). Only clear/outdent
						// it when Enter itself auto-inserted it (al.prose), never
						// when the user typed paragraph text.
						if al, aok := e.autoAt(from); aok && al.prose && from == al.end() && e.autoHolds(al) {
							if eEnd, _, eOut, eOK := parseProsePrefix(lineStr, false); eOK && p.Col >= eEnd && strings.Trim(lineStr[eEnd:], " \t\r") == "" {
								if prev > ls {
									edits[i] = change.Replace{Start: prev, End: prev}
									at[i] = 0
									continue
								}
								edits[i], prev = change.Replace{Start: ls, End: le, Text: eOut}, le
								at[i] = len(eOut)
								if eOut != "" {
									prosePrefixes[i] = eOut
								}
								continue
							}
						}
					}
					if ok && p.Col >= preEnd {
						if r.Empty() && strings.Trim(lineStr[preEnd:], " \t\r") == "" {
							// Enter on an empty list/quote prefix clears or outdents it in place.
							// If an earlier caret already cleared/outdented this same line, emit a no-op.
							if prev > ls {
								edits[i] = change.Replace{Start: prev, End: prev}
								at[i] = 0
								continue
							}
							edits[i], prev = change.Replace{Start: ls, End: le, Text: preOut}, le
							at[i] = len(preOut)
							continue
						}
						text := eol + preNext
						if to == le && strings.Trim(preNext, " \t") != "" {
							prosePrefixes[i] = preNext
						}
						from = max(from, prev)
						to = max(to, from)
						edits[i], prev = change.Replace{Start: from, End: to, Text: text}, to
						at[i] = len(text)
						continue
					}
				}
			}
		}
		if al, ok := e.autoAt(from); ok && !al.prose && r.Empty() {
			// a line of enter's blanks: its blanks go to the new line, and
			// it is left empty, in this one edit
			from = ls
		}
		text := eol + ws
		at[i] = len(text)
		if !e.PlainEnter && !inProse {
			if close := e.openerBefore(from, ls); close != 0 {
				text += e.unitFor(p.Line)
				at[i] = len(text)
				if end, ok := e.closerAfter(to, close); ok {
					to, text = end, text+eol+ws
				}
			}
		}
		from = max(from, prev) // two cursors on the same blanks: each byte goes once
		to = max(to, from)
		edits[i], prev = change.Replace{Start: from, End: to, Text: text}, to
	}
	main := e.sel.MainIndex()
	carets := caretsAt(edits, at)
	var proseMarks map[int]string
	for i, pre := range prosePrefixes {
		if pre != "" {
			if proseMarks == nil {
				proseMarks = make(map[int]string, len(prosePrefixes))
			}
			proseMarks[carets[i].Head] = pre
		}
	}
	if !e.commit(edits, buffer.GroupNew, ownEdit{after: func() (int, []selection.Range) { return main, carets }}) {
		return false
	}
	e.autoMarkProse(e.topGroup(), proseMarks) // every caret is on a line this enter made
	return true
}

// bracketWindow bounds the blanks read beside the caret for an opener or a
// closer: a run longer than that is not looked through.
const bracketWindow = 1024

// openerBefore returns the closer of the opener that ends the text from ls
// (the line's start) to off, blanks aside, or 0.
func (e *Editor) openerBefore(off, ls int) byte {
	s := strings.TrimRight(e.text.Slice(e.text.ClipOffset(max(ls, off-bracketWindow), rope.Right), off).String(), " \t")
	if s == "" {
		return 0
	}
	if i := strings.IndexByte("{([", s[len(s)-1]); i >= 0 {
		return "})]"[i]
	}
	return 0
}

// closerAfter reports whether the text from off to the end of its line
// starts, blanks aside, with close, and returns the offset of close.
func (e *Editor) closerAfter(off int, close byte) (int, bool) {
	le := e.text.LineEnd(e.pt(off).Line)
	s := e.text.Slice(off, e.text.ClipOffset(min(le, off+bracketWindow), rope.Left)).String()
	n := len(s) - len(strings.TrimLeft(s, " \t"))
	return off + n, n < len(s) && s[n] == close
}

// selectedLines returns the lines the selections touch, ascending. A
// selection that ends at the start of a line does not touch that line.
func (e *Editor) selectedLines() []int {
	var out []int
	for _, r := range e.rs {
		l0, l1 := e.pt(r.From()).Line, e.pt(r.To()).Line
		if l1 > l0 && r.To() == e.text.LineStart(l1) {
			l1--
		}
		for l := l0; l <= l1; l++ {
			if n := len(out); n == 0 || out[n-1] < l {
				out = append(out, l)
			}
		}
	}
	return out
}

// indentCache is the unit of a revision of the text (Editor.unit).
type indentCache struct {
	rev  buffer.Rev
	ok   bool
	unit string
}

// unit is one level of indentation in the text as it is now (detectIndent),
// for enter, tab, indent and outdent alike. Every view of a document reads
// the same text and name, so all agree; it is worked out again at the
// first press after each new revision (the person's edits, a reload,
// another writer), from at most indentSample bytes: the whole text, or four
// windows of a quarter of that at its start, a third, two thirds and its
// end. Tens of microseconds, whatever the file's size or shape.
func (e *Editor) unit() string {
	if !e.indent.ok || e.indent.rev != e.rev {
		e.indent = indentCache{rev: e.rev, ok: true, unit: detectIndent(e.indentSample(), e.Doc.Path)}
	}
	return e.indent.unit
}

// indentSample bounds the bytes the unit is worked out from.
const indentSample = 64 << 10

// indentSample returns the pieces of the text detectIndent reads, each
// from a line start to a line end (a cut line is left out).
func (e *Editor) indentSample() []string {
	n := e.text.Len()
	if n <= indentSample {
		return []string{e.text.String()}
	}
	const w = indentSample / 4
	var out []string
	for _, at := range []int{0, n / 3, 2 * n / 3, n - w} {
		s := e.text.Slice(e.text.ClipOffset(at, rope.Right), e.text.ClipOffset(at+w, rope.Left)).String()
		if at > 0 { // from the first line start in it
			if i := strings.IndexByte(s, '\n'); i >= 0 {
				s = s[i+1:]
			} else {
				s = "" // one line longer than the window: nothing whole in it
			}
		}
		if at+w < n { // to the last line end in it
			s = s[:strings.LastIndexByte(s, '\n')+1]
		}
		out = append(out, s)
	}
	return out
}

// unitFor is one level of indentation for line: spaces (never '\t') in
// Markdown prose outside FenceBody/ICode so a Go fence with tabs never injects
// tabs into prose lists or paragraphs.
func (e *Editor) unitFor(line int) string {
	u := e.unit()
	if u == "\t" && e.inProseText(line) {
		return "  "
	}
	return u
}

// tab indents the selected lines if a selection spans lines, and otherwise
// types one level of indentation at every cursor.
func (e *Editor) tab() bool {
	multi := false
	for _, r := range e.rs {
		multi = multi || e.pt(r.From()).Line != e.pt(r.To()).Line
	}
	if multi {
		return e.indentLines(false)
	}
	return e.replaceEach(buffer.GroupNew, func(_ int, r selection.Range) (int, int, string) {
		p := e.pt(r.From())
		unit := e.unitFor(p.Line)
		if unit == "\t" {
			return r.From(), r.To(), "\t"
		}
		// the visual column decides how many spaces reach the next stop;
		// past a few kilobytes into a line nobody can see the difference
		ls := r.From() - p.Col
		s := e.text.Slice(e.text.ClipOffset(max(ls, r.From()-longLineBytes), rope.Right), r.From()).String()
		vc, w := 0, len(unit)
		for _, c := range s {
			if c == '\t' {
				vc += e.TabWidth - vc%e.TabWidth
			} else {
				vc++
			}
		}
		return r.From(), r.To(), strings.Repeat(" ", w-vc%w)
	})
}

// indentLines adds (or, with out, removes) one level of indentation at the
// start of every selected line. Selections keep covering the same text.
func (e *Editor) indentLines(out bool) bool {
	var edits []change.Replace
	for _, l := range e.selectedLines() {
		unit := e.unitFor(l)
		ls, s := e.text.LineStart(l), e.lt().head(l, 16)
		switch {
		case !out && s != "":
			edits = append(edits, change.Replace{Start: ls, End: ls, Text: unit})
		case out && s != "":
			n := 0
			if s[0] == '\t' {
				n = 1
			} else {
				w := len(unit)
				if unit == "\t" {
					w = e.TabWidth
				}
				// back to the previous stop: six spaces in a unit of
				// four go to four (as VS Code)
				sp := e.lt().head(l, 256)
				m := len(sp) - len(strings.TrimLeft(sp, " "))
				n = m - (m-1)/w*w
				if m == 0 {
					n = 0
				}
			}
			if n > 0 {
				edits = append(edits, change.Replace{Start: ls, End: ls + n})
			}
		}
	}
	if len(edits) == 0 {
		return true
	}
	cs, err := change.New(e.text.Len(), edits...)
	if err != nil {
		return false
	}
	return e.commit(edits, buffer.GroupNew, ownEdit{rebased: mapEndsRight, after: e.keepLines(cs, func(off int) bool { return e.pt(off).Col == 0 })})
}

// keepLines is the selection after cs, an edit at the heads of lines, so
// that each selection keeps covering the same lines: a caret stays on its
// character, a selection starting where text goes in (ins) keeps covering
// it, and one ending at the start of a line (which it does not touch, see
// selectedLines) keeps ending there. It looks at the selection now, before
// the edit.
func (e *Editor) keepLines(cs change.Set, ins func(off int) bool) func() (int, []selection.Range) {
	old, main := e.sel.Ranges(), e.sel.MainIndex()
	from, to := make([]rope.Bias, len(old)), make([]rope.Bias, len(old))
	for i, r := range old {
		from[i], to[i] = rope.Right, rope.Right
		if !r.Empty() && ins(r.From()) {
			from[i] = rope.Left
		}
		if !r.Empty() && e.pt(r.To()).Col == 0 {
			to[i] = rope.Left
		}
	}
	return func() (int, []selection.Range) {
		rs := make([]selection.Range, len(old))
		for i, r := range old {
			mp := func(off int) int {
				b := to[i]
				if off == r.From() {
					b = from[i]
				}
				m, _ := cs.MapPos(off, b, change.Simple)
				return m
			}
			rs[i] = selection.Range{Anchor: mp(r.Anchor), Head: mp(r.Head)}
		}
		return main, rs
	}
}

// toggleComment comments out the selected lines with the file's line
// comment marker or, when every non-blank one already starts with it,
// uncomments them (the marker and one space after it). The marker goes at
// the smallest indentation among them; blank lines are left alone, unless
// all are blank: then they are commented at their own indentation. One
// undo step; selections keep covering the same lines (keepLines).
func (e *Editor) toggleComment() bool {
	marker := lineComment(e.Doc.Path)
	if marker == "" {
		e.msg = "no line comment known for this kind of file"
		return false
	}
	type line struct {
		ls, ws int    // start, bytes of indentation
		rest   string // from the indentation on, enough to see the marker
	}
	var lines, blanks []line
	for _, l := range e.selectedLines() {
		ls, n := e.lt().bounds(l)
		ws := 0
		for ch := range e.text.Chunks(ls, ls+n) { // no limit: an indentation can be long
			k := leadingWS(ch)
			if ws += k; k < len(ch) {
				break
			}
		}
		if ws == n {
			blanks = append(blanks, line{ls, ws, ""})
			continue
		}
		end := e.text.ClipOffset(min(ls+n, ls+ws+len(marker)+1), rope.Left) // never inside a character
		lines = append(lines, line{ls, ws, e.text.Slice(ls+ws, end).String()})
	}
	if len(lines) == 0 {
		lines = blanks
	}
	all, minWS := len(lines) > 0, -1
	for _, l := range lines {
		all = all && strings.HasPrefix(l.rest, marker)
		if minWS < 0 || l.ws < minWS {
			minWS = l.ws
		}
	}
	var edits []change.Replace
	for _, l := range lines {
		if all {
			n := len(marker)
			if strings.HasPrefix(l.rest[n:], " ") {
				n++
			}
			edits = append(edits, change.Replace{Start: l.ls + l.ws, End: l.ls + l.ws + n})
		} else {
			edits = append(edits, change.Replace{Start: l.ls + minWS, End: l.ls + minWS, Text: marker + " "})
		}
	}
	if len(edits) == 0 {
		return true
	}
	cs, err := change.New(e.text.Len(), edits...)
	if err != nil {
		return false
	}
	at := make(map[int]bool, len(edits)) // where a marker goes in
	for _, ed := range edits {
		at[ed.Start] = !all
	}
	return e.commit(edits, buffer.GroupNew, ownEdit{rebased: mapEndsRight, after: e.keepLines(cs, func(off int) bool { return at[off] })})
}

// ---------------------------------------------------------------- clipboard

// lineSpan is the whole of line l with its terminator (the last line has
// none).
func (e *Editor) lineSpan(l int) (int, int) {
	if l+1 < e.text.LineCount() {
		return e.text.LineStart(l), e.text.LineStart(l + 1)
	}
	return e.text.LineStart(l), e.text.Len()
}

// clipSpans returns what copy and cut act on: the selections, or, when
// nothing is selected, the whole line of each caret (once per line).
func (e *Editor) clipSpans() (spans [][2]int, lines bool) {
	for _, r := range e.rs {
		if !r.Empty() {
			spans = append(spans, [2]int{r.From(), r.To()})
		}
	}
	if len(spans) > 0 {
		return spans, false
	}
	last := -1
	for _, r := range e.rs {
		if l := e.pt(r.Head).Line; l != last {
			a, b := e.lineSpan(l)
			spans, last = append(spans, [2]int{a, b}), l
		}
	}
	return spans, true
}

func (e *Editor) copy(h port.Host) (spans [][2]int, lines bool) {
	spans, lines = e.clipSpans()
	var sb strings.Builder
	eol := e.eol()
	for i, sp := range spans {
		t := e.text.Slice(sp[0], sp[1]).String()
		sb.WriteString(t)
		if lines && !strings.HasSuffix(t, "\n") {
			sb.WriteString(eol) // the last line has no terminator of its own
		} else if !lines && i+1 < len(spans) {
			sb.WriteString(eol)
		}
	}
	text := sb.String()
	e.lineCopy = ""
	if lines && len(spans) == 1 {
		e.lineCopy = text
	}
	h.WriteClipboard(text)
	return spans, lines
}

func (e *Editor) cut(h port.Host) bool {
	spans, lines := e.copy(h)
	if !lines {
		return e.replaceEach(buffer.GroupNew, func(_ int, r selection.Range) (int, int, string) { return r.From(), r.To(), "" })
	}
	edits := make([]change.Replace, len(spans))
	for i, sp := range spans {
		edits[i] = change.Replace{Start: sp[0], End: sp[1]}
	}
	return e.commit(edits, buffer.GroupNew, ownEdit{after: func() (int, []selection.Range) { return 0, caretsAfter(edits) }})
}

// paste inserts clipboard text. With several cursors and as many lines of
// text as cursors, each cursor gets one line; otherwise each gets it all. A
// line copied with nothing selected is pasted as a line, above the caret's.
func (e *Editor) paste(text string) bool {
	text = strings.ToValidUTF8(text, "�")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	eol := e.eol()
	if eol != "\n" {
		text = strings.ReplaceAll(text, "\n", eol)
	}
	if text == "" {
		return true
	}
	if len(e.rs) == 1 && e.rs[0].Empty() && text == e.lineCopy {
		ls := e.text.LineStart(e.pt(e.rs[0].Head).Line)
		head := e.rs[0].Head + len(text)
		return e.commit([]change.Replace{{Start: ls, End: ls, Text: text}}, buffer.GroupNew,
			ownEdit{rebased: mapEndsRight, after: func() (int, []selection.Range) { return 0, []selection.Range{selection.Caret(head)} }})
	}
	if len(e.rs) > 1 {
		if parts := strings.Split(strings.TrimSuffix(text, eol), eol); len(parts) == len(e.rs) {
			return e.replaceEach(buffer.GroupNew, func(i int, r selection.Range) (int, int, string) { return r.From(), r.To(), parts[i] })
		}
	}
	return e.replaceEach(buffer.GroupNew, func(_ int, r selection.Range) (int, int, string) { return r.From(), r.To(), text })
}

// ---------------------------------------------------------------- undo

// undo undoes (or redoes) the human's latest group. Agent edits are never
// touched: the history reverts only the group's own changes, carried over
// whatever happened since. Where an agent has since changed the very text
// the group wrote, the undo is refused whole and says so; nothing merges
// silently. The selection goes back to what it was before the group.
//
// There is one history per buffer: a file tab and every excerpt of the
// file undo on one stack. A windowed editor (an excerpt) previews first
// (note 06 plan §4, undoHere): it makes only an undo whose change lies
// wholly inside the lines it shows, and that undo is then its own edit
// (OwnEdit: the window's counts follow it as they follow typing). An undo
// made anywhere else is another writer's edit to this window.
//
// In a List with ViewUndo (a multibuffer or review pane) the List decides
// which file's group goes (viewundo.go, R51, R52, R110). Every pane undoes
// on the first press, scrolls to the change, and highlights what changed.
func (e *Editor) undo(redo bool) bool {
	if e.viewUndo != nil {
		return e.viewUndo(redo)
	}
	return e.undoNow(redo)
}

// undoNow is undo of this file's next person group, made now.
func (e *Editor) undoNow(redo bool) bool {
	undoSt, redoSt := e.Doc.Hist.Groups(Human)
	st, do, name := undoSt, e.Doc.Hist.Undo, "undo"
	if redo {
		st, do, name = redoSt, e.Doc.Hist.Redo, "redo"
	}
	if len(st) == 0 {
		e.msg = "nothing to " + name
		return false
	}
	g := st[len(st)-1]
	e.sync()
	here := e.Window != nil && e.winOK
	if here {
		id, ok := e.undoHere(redo, name)
		if !ok {
			return false
		}
		for _, x := range st {
			if x.ID == id {
				g = x
			}
		}
	}
	before := e.selRec()
	base := e.rev
	e.inOwn.Store(true)
	res, err := do(Human)
	e.inOwn.Store(false)
	if here && err == nil && len(res.Conflicts) == 0 && !res.Applied.IsEmpty() {
		// the reader's own edit to this window: its counts follow it
		e.advance(e.Doc.Buf.Snapshot(), &ownEdit{rev: res.Rev, base: base,
			mapSel: func(cs change.Set, sel selection.Set) selection.Set { return sel.Map(cs) }})
	} else {
		e.sync()
	}
	switch {
	case errors.Is(err, history.ErrNothing):
		e.msg = "nothing to " + name
		return false
	case err != nil:
		e.msg = name + " failed: " + err.Error()
		return false
	case len(res.Conflicts) > 0:
		e.msg = refusedMsg(name, res.Conflicts)
		e.undoRefused(e.msg, -1)
		return false
	case res.Applied.IsEmpty():
		e.slot.Cancel()
		return true
	}
	e.remember(res.Rev, before)
	e.setUndoMark(res.Rev, res.Applied)
	defer e.autoKeepCareted() // only what the restored selection is on
	if rec, ok := e.selAt[g.Entries[0]]; ok && e.restoreSel(rec) && e.caretAtChange(res.Applied, redo) {
		return true
	}
	// No record (the editor did not make that edit, or forgot), or one away
	// from the change (a redo's: the selection before its undo), which the
	// view would scroll to instead of the change (R51: the view goes to
	// what was undone): carets after each change.
	rs := caretsAfter(res.Applied.Edits())
	if e.rev == res.Rev && len(rs) > 0 {
		first := len(rs) - 1 // the last change; a redo's record, a caret per cursor, says which was first
		if rec, ok := e.selAt[g.Entries[0]]; ok && len(rec.sel.Ranges()) == len(rs) {
			first = rec.sel.FirstIndex()
		}
		e.setSelFirst(len(rs)-1, first, rs...)
		e.snapSelection(false)
	}
	return true
}

// undoHere previews the group an undo (or redo) would revert next and
// reports whether a windowed editor may make it: no conflict, and every
// change inside the lines the window shows now. If not, it says why
// (e.msg, UndoRefused) and nothing is changed: the stacks stay as they
// were, so no text the person typed leaves the history.
func (e *Editor) undoHere(redo bool, name string) (history.GroupID, bool) {
	id, _, err := e.Doc.Hist.PreviewTop(Human, redo)
	var head *buffer.Snapshot
	var eds []change.Replace
	var conflicts []buffer.Conflict
	if err == nil {
		head, eds, conflicts, err = e.Doc.undoTarget(redo)
	}
	switch {
	case errors.Is(err, history.ErrNothing):
		e.msg = "nothing to " + name
		return 0, false
	case err != nil:
		e.msg = name + " failed: " + err.Error()
		return 0, false
	case len(conflicts) > 0:
		e.msg = fmt.Sprintf("Cannot %s: %s modified these lines", name, actorNames(conflicts))
		e.undoRefused(e.msg, -1)
		return 0, false
	}
	if len(eds) == 0 {
		return id, true
	}
	text := head.Text()
	line := text.OffsetToPoint(min(eds[0].Start, text.Len())).Line
	if w, ok := e.Window(head); ok && !w.Hide {
		n := max(1, text.LineCount())
		f := max(0, min(w.First, n-1))
		l := max(f, min(w.Last, n-1))
		s0, eT := text.LineStart(f), text.LineEnd(l)
		inside := true
		for _, ed := range eds {
			inside = inside && ed.Start >= s0 && ed.End <= eT
		}
		if inside {
			return id, true
		}
	}
	e.msg = fmt.Sprintf("Cannot %s: last change is at line %d (outside this excerpt)", name, line+1)
	e.undoRefused(e.msg, line)
	return 0, false
}

// undoRefused tells UndoRefused, if set, and asks for the window again so
// that a note it adds shows.
func (e *Editor) undoRefused(why string, line int) {
	if e.UndoRefused == nil || e.Window == nil {
		return
	}
	e.UndoRefused(why, line)
	e.syncWindow(false, 0)
}

// refusedMsg says why an undo (redo) with conflicts cs was refused.
func refusedMsg(name string, cs []buffer.Conflict) string {
	return fmt.Sprintf("Cannot %s: %s modified the same text (%d conflict(s))", name, actorNames(cs), len(cs))
}

func actorNames(cs []buffer.Conflict) string {
	agent, human := false, false
	for _, c := range cs {
		for _, a := range c.By {
			agent = agent || a != Human
			human = human || a == Human
		}
	}
	switch {
	case agent && human:
		return "you and the agent"
	case human:
		return "you"
	}
	return "the agent"
}

// restoreSel installs a selection recorded at an earlier revision. Between
// that revision and the head lie the group's own entries and their undo (or
// an undo and its redo), which cancel, and whatever others did meanwhile.
// The net change (buffer.Snapshot.Net: text changed and changed back does
// not count) is therefore exactly the others' part, in the recorded
// revision's coordinates, and the selection is mapped through it. Mapping
// through the log entry by entry would not do: every position inside text
// that was removed and put back would collapse to its start.
func (e *Editor) restoreSel(rec selRecord) bool {
	net, err := e.snap.Net(rec.rev, e.rev)
	if err != nil {
		return false
	}
	rs := rec.sel.Ranges()
	for i, r := range rs {
		if r.Anchor > net.LenBefore() || r.Head > net.LenBefore() {
			return false
		}
		a, _ := net.MapPos(r.Anchor, rope.Left, change.Simple)
		h, _ := net.MapPos(r.Head, rope.Left, change.Simple)
		rs[i] = selection.Range{Anchor: a, Head: h}
	}
	e.setSelFirst(rec.sel.MainIndex(), rec.sel.FirstIndex(), rs...) // the first cursor comes back too
	e.snapSelection(false)
	e.autoRestore(rec.auto, net)
	return true
}

// ---------------------------------------------------------------- add next occurrence

// indexIn returns the offset of the first needle in bytes [from, to) of r,
// or -1, without flattening the rope.
func indexIn(r rope.Rope, needle string, from, to int) int {
	if from >= to || needle == "" {
		return -1
	}
	carry, base := "", from
	for ch := range r.Chunks(from, to) {
		buf := ch
		if carry != "" {
			buf = carry + ch
		}
		if i := strings.Index(buf, needle); i >= 0 {
			return base - len(carry) + i
		}
		keep := min(len(buf), len(needle)-1)
		for keep > 0 && keep < len(buf) && !utf8.RuneStart(buf[len(buf)-keep]) {
			keep--
		}
		carry = buf[len(buf)-keep:]
		base += len(ch)
	}
	return -1
}

// addNext is "add next occurrence": a caret first selects the word under
// it; a selection gains a cursor on the next place its text occurs, which
// becomes the main range.
func (e *Editor) addNext() bool {
	main := e.sel.Main()
	if main.Empty() {
		p := e.pt(main.Head)
		a, b := e.lt().wordAt(p.Line, p.Col)
		ls := main.Head - p.Col
		if first, _ := e.text.Cursor(ls + a).NextRune(); a == b || classOf(first) == classSpace {
			return false
		}
		rs := e.sel.Ranges()
		rs[e.sel.MainIndex()] = selection.Range{Anchor: ls + a, Head: ls + b}
		e.setSel(e.sel.MainIndex(), rs...)
		return true
	}
	if main.To()-main.From() > 1<<20 {
		e.msg = "selection too long to search for"
		return false
	}
	needle := e.text.Slice(main.From(), main.To()).String()
	n := e.text.Len()
	taken := func(at int) bool {
		for _, r := range e.rs {
			if at < r.To() && at+len(needle) > r.From() {
				return true
			}
		}
		return e.snapOff(at, false) != at || e.snapOff(at+len(needle), false) != at+len(needle)
	}
	// forward from the main range to the end, then from the start
	for _, seg := range [2][2]int{{main.To(), n}, {0, min(n, main.From()+len(needle)-1)}} {
		for from := seg[0]; ; {
			at := indexIn(e.text, needle, from, seg[1])
			if at < 0 {
				break
			}
			if !taken(at) {
				rs := append(e.sel.Ranges(), selection.Range{Anchor: at, Head: at + len(needle)})
				e.setSel(len(rs)-1, rs...)
				return true
			}
			_, sz := utf8.DecodeRuneInString(needle)
			from = at + sz
		}
	}
	e.msg = "no other occurrence"
	return false
}
