package view

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/marker"
	"github.com/somefunprojects/kaagaz/text/rope"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// The line commands (keys-lines, 2026-11-24): move, duplicate, delete and
// insert whole lines at every cursor. Each press is one transaction of the
// person's (commit, GroupNew): one undo step, however many cursors.
// They act on the lines the selections touch (selectedLines' rule: a
// selection ending at the start of a line does not touch it); lines that
// several cursors share are acted on once. They never reach past the
// lines the editor shows (an excerpt's window): there the window's first
// and last lines are the edges. Line breaks are the file's own: a moved or
// copied line keeps its terminator, and a break the command adds is eol().

// LineCommands is the ids of the line commands: a one-line input binds
// none of them.
var LineCommands = []string{
	"edit.moveLineUp", "edit.moveLineDown",
	"edit.duplicate", "edit.copyLineUp", "edit.copyLineDown",
	"edit.deleteLine", "edit.insertLineBelow", "edit.insertLineAbove",
}

// lineBlock is a run of lines acted on together and the ranges on it.
type lineBlock struct {
	l0, l1 int
	rs     []int // indices into e.rs
}

// rangeLines is the lines range r touches (selectedLines' rule).
func (e *Editor) rangeLines(r selection.Range) (int, int) {
	l0, l1 := e.pt(r.From()).Line, e.pt(r.To()).Line
	if l1 > l0 && r.To() == e.text.LineStart(l1) {
		l1--
	}
	if h := e.hiddenTo(l1 + 1); h > l1 { // a folded head takes its fold with it (fold.go)
		l1 = h
	}
	return l0, l1
}

// lineBlocks groups the ranges by the lines they touch: ranges whose lines
// overlap share a block, and with adjacent, so do ranges on neighbouring
// lines. The blocks are ascending and disjoint.
func (e *Editor) lineBlocks(adjacent bool) []lineBlock {
	var out []lineBlock
	join := 0
	if adjacent {
		join = 1
	}
	for i, r := range e.rs { // the ranges are sorted and disjoint
		l0, l1 := e.rangeLines(r)
		if n := len(out); n > 0 && l0 <= out[n-1].l1+join {
			out[n-1].l1 = max(out[n-1].l1, l1)
			out[n-1].rs = append(out[n-1].rs, i)
			continue
		}
		out = append(out, lineBlock{l0, l1, []int{i}})
	}
	return out
}

// lineEdges is the first and last line the line commands may touch: the
// text's, or an excerpt's window. ok is false when nothing is shown.
func (e *Editor) lineEdges() (lo, hi int, ok bool) {
	n := e.text.LineCount()
	if !e.windowed() {
		return 0, n - 1, true
	}
	if e.win.Hide {
		return 0, 0, false
	}
	lo = max(0, min(e.win.First, n-1))
	return lo, max(lo, min(e.win.Last, n-1)), true
}

// lineText is the bytes of lines l0..l1 without the last one's terminator.
func (e *Editor) linesText(l0, l1 int) string {
	return e.text.Slice(e.text.LineStart(l0), e.text.LineEnd(l1)).String()
}

// term is line l's terminator ("" for the text's last line).
func (e *Editor) term(l int) string {
	if l+1 >= e.text.LineCount() {
		return ""
	}
	return e.text.Slice(e.text.LineEnd(l), e.text.LineStart(l+1)).String()
}

// edgeMsg says why nothing moved at an excerpt's edge; at the text's own
// edge nothing is said.
func (e *Editor) edgeMsg(up bool, lo, hi int) {
	if !e.windowed() {
		return
	}
	n := e.text.LineCount()
	switch {
	case up && lo > 0:
		e.msg = "Cannot move: no line above in this excerpt"
	case !up && hi < n-1:
		e.msg = "Cannot move: no line below in this excerpt"
	}
}

// moveLines moves the lines every selection touches one line up or down,
// past the line beside them, which goes to their other side. The moved
// lines' own text is not rewritten (the neighbour is taken out and put
// back), and the entry says it puts the neighbour's bytes back (a self
// Restore), so what is anchored on either (a comment, a draft) goes with
// its text, and undo puts it back (b-ghost; R90(4) retired). At an edge
// nothing moves, for any cursor.
func (e *Editor) moveLines(up bool) Result {
	lo, hi, ok := e.lineEdges()
	if !ok {
		return Failed
	}
	blocks := e.lineBlocks(true)
	if (up && blocks[0].l0 <= lo) || (!up && blocks[len(blocks)-1].l1 >= hi) {
		e.edgeMsg(up, lo, hi)
		return Failed
	}
	// A neighbour under a fold, or a folded head below, opens first: the
	// line moves past what is shown (fold.go).
	for _, b := range blocks {
		for _, nb := range [2]int{b.l0 - 1, b.l1 + 1} {
			if nb >= 0 && nb < e.text.LineCount() {
				e.openAt(nb)
				e.openAt(nb + 1)
			}
		}
	}
	last := e.text.LineCount() - 1
	var edits []change.Replace
	// put: bytes [from, to) of the text, taken out by edits, go back at
	// offset off of the text the insertion at ins puts in.
	type put struct{ from, to, ins, off int }
	var puts []put
	for _, b := range blocks {
		if up {
			p := b.l0 - 1
			ps, pe := e.text.LineStart(p), e.text.LineStart(b.l0)
			if b.l1 < last { // the neighbour, terminator and all, goes after the block's terminator (at a window's edge too: moved, the bytes past it stay as they are)
				at := e.text.LineStart(b.l1 + 1)
				edits = append(edits, change.Replace{Start: ps, End: pe}, change.Replace{Start: at, End: at, Text: e.text.Slice(ps, pe).String()})
				puts = append(puts, put{ps, pe, at, 0})
			} else { // the block ends the text (no terminator): the neighbour goes after its end, its break first
				at, t := e.text.LineEnd(b.l1), e.term(p)
				edits = append(edits, change.Replace{Start: ps, End: pe}, change.Replace{Start: at, End: at, Text: t + e.linesText(p, p)})
				// Only its text goes with it: its break becomes the block's (an
				// empty line's comment, on that break, is left detached).
				puts = append(puts, put{ps, pe - len(t), at, len(t)})
			}
			continue
		}
		nx := b.l1 + 1
		at := e.text.LineStart(b.l0)
		if nx < last { // at a window's edge too: moved, the bytes past it stay as they are
			ns, ne := e.text.LineStart(nx), e.text.LineStart(nx+1)
			edits = append(edits, change.Replace{Start: at, End: at, Text: e.text.Slice(ns, ne).String()}, change.Replace{Start: ns, End: ne})
			puts = append(puts, put{ns, ne, at, 0})
		} else { // the neighbour ends the text: it comes up with the block's last break
			t, be, ne := e.term(b.l1), e.text.LineEnd(b.l1), e.text.LineEnd(nx)
			edits = append(edits, change.Replace{Start: at, End: at, Text: e.linesText(nx, nx) + t}, change.Replace{Start: be, End: ne})
			// Only its text goes with it (the break is the block's).
			puts = append(puts, put{be + len(t), ne, at, 0})
		}
	}
	cs, err := change.New(e.text.Len(), edits...)
	if err != nil {
		e.msg = "edit refused: " + err.Error()
		return Failed
	}
	var restores []marker.Restore
	for _, p := range puts {
		if p.from < p.to {
			at, _ := cs.MapPos(p.ins, rope.Left, change.Simple)
			restores = append(restores, marker.Restore{From: p.from, To: p.to, At: at + p.off})
		}
	}
	slices.SortFunc(restores, func(a, b marker.Restore) int { return cmp.Compare(a.From, b.From) }) // as the buffer keeps them: markers search them
	if line, ok := e.moveTears(cs, restores); ok {
		e.msg = fmt.Sprintf("Cannot move line %d: line has a comment", line+1)
		if k := e.keyFor("comment.next"); k != "" {
			e.msg += " (" + k + ": next comment)"
		}
		return Failed
	}
	// Each end of a range stays with the block's text: at the block's start
	// after what goes in there, anywhere else before it. An empty block (an
	// empty line) is its start and its end: it follows the move.
	bias := make([][2]rope.Bias, len(e.rs))
	for _, b := range blocks {
		bs, be := e.text.LineStart(b.l0), e.text.LineEnd(b.l1)
		for _, i := range b.rs {
			r := e.rs[i]
			for k, off := range [2]int{r.Anchor, r.Head} {
				switch {
				case bs == be && (!up || b.l1 < last), bs != be && off == bs:
					bias[i][k] = rope.Right
				default:
					bias[i][k] = rope.Left
				}
			}
		}
	}
	mapSel := func(cs change.Set, sel selection.Set) selection.Set {
		rs := sel.Ranges()
		if len(rs) != len(bias) {
			return sel.Map(cs)
		}
		for i, r := range rs {
			a, _ := cs.MapPos(r.Anchor, bias[i][0], change.Simple)
			h, _ := cs.MapPos(r.Head, bias[i][1], change.Simple)
			rs[i] = selection.Range{Anchor: a, Head: h}
		}
		out, _ := keepFirst(sel, sel.MainIndex(), rs...)
		return out
	}
	return result(e.commit(edits, buffer.GroupNew, ownEdit{mapSel: mapSel, restores: restores, moves: true}))
}

// copyLines puts a copy of the lines every selection touches below them
// (or above, with up); the selections go onto the copy (VS Code's copy
// line down / up). Cursors on the same line copy it once.
func (e *Editor) copyLines(up bool) Result {
	if _, _, ok := e.lineEdges(); !ok {
		return Failed
	}
	_, hi, _ := e.lineEdges()
	last := e.text.LineCount() - 1
	blocks := e.lineBlocks(false)
	var edits []change.Replace
	shift := make([]int, len(e.rs)) // what each range moves by, in the new text
	delta := 0
	for _, b := range blocks {
		var ed change.Replace
		switch {
		case up && b.l1 < last:
			at := e.text.LineStart(b.l0)
			ed = change.Replace{Start: at, End: at, Text: e.text.Slice(at, e.text.LineStart(b.l1+1)).String()}
		case up: // the block ends the text: the copy takes a break of its own
			at := e.text.LineStart(b.l0)
			ed = change.Replace{Start: at, End: at, Text: e.linesText(b.l0, b.l1) + e.eol()}
		case b.l1 < last && b.l1 < hi:
			at := e.text.LineStart(b.l1 + 1)
			ed = change.Replace{Start: at, End: at, Text: e.text.Slice(e.text.LineStart(b.l0), at).String()}
		default: // after the text's or the window's last line: a break, then the copy
			at := e.text.LineEnd(b.l1)
			ed = change.Replace{Start: at, End: at, Text: e.eol() + e.linesText(b.l0, b.l1)}
		}
		edits = append(edits, ed)
		for _, i := range b.rs {
			shift[i] = delta
			if !up {
				shift[i] += len(ed.Text)
			}
		}
		delta += len(ed.Text)
	}
	return result(e.commit(edits, buffer.GroupNew, ownEdit{after: e.shifted(shift), rebased: mapEndsRight}))
}

// shifted is the selection now, each range moved by shift[i] bytes.
func (e *Editor) shifted(shift []int) func() (int, []selection.Range) {
	old, main := e.sel.Ranges(), e.sel.MainIndex()
	return func() (int, []selection.Range) {
		rs := make([]selection.Range, len(old))
		for i, r := range old {
			rs[i] = selection.Range{Anchor: r.Anchor + shift[i], Head: r.Head + shift[i]}
		}
		return main, rs
	}
}

// duplicate is JetBrains' duplicate line or selection: each selection is
// copied right after itself and selected there; each cursor without one
// copies its line below and goes onto the copy (once per line; a line a
// selection touches is not copied as a line).
func (e *Editor) duplicate() Result {
	has := false
	for _, r := range e.rs {
		has = has || !r.Empty()
	}
	if !has {
		return e.copyLines(false)
	}
	if _, _, ok := e.lineEdges(); !ok {
		return Failed
	}
	_, hi, _ := e.lineEdges()
	last := e.text.LineCount() - 1
	touched := map[int]bool{}
	for _, r := range e.rs {
		if !r.Empty() {
			l0, l1 := e.rangeLines(r)
			for l := l0; l <= l1; l++ {
				touched[l] = true
			}
		}
	}
	var edits []change.Replace
	shift := make([]int, len(e.rs))
	delta, lastLine := 0, -1
	for i, r := range e.rs {
		var ed change.Replace
		switch l := e.pt(r.Head).Line; {
		case !r.Empty():
			ed = change.Replace{Start: r.To(), End: r.To(), Text: e.text.Slice(r.From(), r.To()).String()}
		case touched[l]:
			shift[i] = delta
			continue
		case l == lastLine: // a second caret on the line: copied once
			shift[i] = shift[i-1]
			continue
		case l < last && l < hi:
			at := e.text.LineStart(l + 1)
			ed = change.Replace{Start: at, End: at, Text: e.text.Slice(e.text.LineStart(l), at).String()}
			lastLine = l
		default:
			at := e.text.LineEnd(l)
			ed = change.Replace{Start: at, End: at, Text: e.eol() + e.linesText(l, l)}
			lastLine = l
		}
		edits = append(edits, ed)
		shift[i] = delta + len(ed.Text)
		delta += len(ed.Text)
	}
	return result(e.commit(edits, buffer.GroupNew, ownEdit{after: e.shifted(shift), rebased: mapEndsRight}))
}

// deleteLines deletes the lines every selection touches, terminators and
// all; each run of them leaves one caret on the line that comes up, at
// the column the first cursor had (or on the line above, when the run
// ended the text). An excerpt keeps one line: a run that is all it shows
// leaves that line empty.
func (e *Editor) deleteLines() Result {
	lo, hi, ok := e.lineEdges()
	if !ok {
		return Failed
	}
	last := e.text.LineCount() - 1
	blocks := e.lineBlocks(true)
	var edits []change.Replace
	var carets []selection.Range
	delta := 0
	for _, b := range blocks {
		col := e.pt(e.rs[b.rs[0]].Head).Col
		at := func(l int) int { // line l's column col, in the old text
			ls, le := e.text.LineStart(l), e.text.LineEnd(l)
			return e.text.ClipOffset(min(ls+col, le), rope.Left)
		}
		var ed change.Replace
		var c int // the caret, in the old text
		switch {
		case b.l1 < last && b.l1 < hi:
			ed = change.Replace{Start: e.text.LineStart(b.l0), End: e.text.LineStart(b.l1 + 1)}
			c = at(b.l1+1) - (ed.End - ed.Start)
		case b.l0 > lo: // the run ends the text or the window: the break before it goes
			ed = change.Replace{Start: e.text.LineEnd(b.l0 - 1), End: e.text.LineEnd(b.l1)}
			c = at(b.l0 - 1)
		default:
			ed = change.Replace{Start: e.text.LineStart(b.l0), End: e.text.LineEnd(b.l1)}
			c = ed.Start
		}
		edits = append(edits, ed)
		carets = append(carets, selection.Caret(c-delta))
		delta += ed.End - ed.Start
	}
	main := 0
	for k, b := range blocks {
		for _, i := range b.rs {
			if i == e.sel.MainIndex() {
				main = k
			}
		}
	}
	return result(e.commit(edits, buffer.GroupNew, ownEdit{after: func() (int, []selection.Range) { return main, carets }}))
}

// insertLine opens an empty line below (or above) the lines every
// selection touches, indented as enter there would indent it (below: as
// enter at the line's end, one level more after an opener; above: the
// line's own indentation), and leaves a caret on each.
func (e *Editor) insertLine(above bool) Result {
	if _, _, ok := e.lineEdges(); !ok {
		return Failed
	}
	eol := e.eol()
	blocks := e.lineBlocks(false)
	edits := make([]change.Replace, len(blocks))
	at := make([]int, len(blocks))
	for k, b := range blocks {
		// a line of enter's blanks (an autoLine) is left empty in this one
		// edit, as enter leaves it (R87): its blanks go to the new line
		auto := func(l int) (int, bool) {
			ls := e.text.LineStart(l)
			if a, ok := e.autoAt(ls); ok && a.at == ls && e.autoHolds(a) {
				return a.end(), true
			}
			return ls, false
		}
		if above {
			ls := e.text.LineStart(b.l0)
			ws := e.text.Slice(ls, ls+e.lt().leadingWS(b.l0)).String()
			end, _ := auto(b.l0)
			edits[k], at[k] = change.Replace{Start: ls, End: end, Text: ws + eol}, len(ws)
			continue
		}
		ls, le := e.text.LineStart(b.l1), e.text.LineEnd(b.l1)
		ws := e.text.Slice(ls, ls+e.lt().leadingWS(b.l1)).String()
		if e.openerBefore(le, ls) != 0 && !e.PlainEnter && !e.inProseText(b.l1) {
			ws += e.unitFor(b.l1)
		}
		from := le
		if _, ok := auto(b.l1); ok {
			from = ls
		}
		edits[k], at[k] = change.Replace{Start: from, End: le, Text: eol + ws}, len(eol)+len(ws)
	}
	main := 0
	for k, b := range blocks {
		for _, i := range b.rs {
			if i == e.sel.MainIndex() {
				main = k
			}
		}
	}
	rebased := func(cs change.Set, sel selection.Set) selection.Set {
		if eds := cs.Edits(); len(eds) == len(at) {
			if out, err := keepFirst(sel, min(main, len(eds)-1), caretsAt(eds, at)...); err == nil {
				return out
			}
		}
		return caretsAfterRanges(cs, sel)
	}
	if !e.commit(edits, buffer.GroupNew, ownEdit{after: func() (int, []selection.Range) { return main, caretsAt(edits, at) }, rebased: rebased}) {
		return Failed
	}
	e.autoMark(e.topGroup()) // a line of enter's blanks: left as it was, it is emptied (autoindent.go)
	return Done
}

// moveTears reports the first line of a comment (a comment, a draft) that
// the move cs, with what it puts back (restores), would not carry whole: it
// is run through the move as its marker will be (marker.Mark.Through), and
// must come out on exactly the bytes it is on now, in their order, or, for
// a comment on an empty line, on an empty line or detached (its line's
// break may become another line's: an empty line moved to the text's end).
// A comment over the moved lines and lines that stay (R56b, a draft over
// several lines), or over the block's last break at the text's end, is
// refused rather than stretched, squeezed or dropped (R84, R90(3)).
func (e *Editor) moveTears(cs change.Set, restores []marker.Restore) (int, bool) {
	st := marker.Step{Rev: uint64(e.snap.Rev()) + 1, Changes: cs, Restores: restores, Moves: true}
	after, _ := cs.Apply(e.text)
	seen := map[marker.ID]bool{}
	for _, ed := range cs.Edits() {
		for m := range e.snap.QueryMarkers(marker.LayerComment, ed.Start, ed.End) {
			if m.Deleted || seen[m.ID] {
				continue
			}
			seen[m.ID] = true
			r := m.Through(st)
			empty := emptyLineAt(e.text, m)
			switch {
			case empty && (r.Deleted || emptyLineAt(after, r)):
			case r.Deleted || empty:
				return e.pt(m.Start).Line, true
			case m.Start == m.End:
				// a point stays before the byte it was before
				if m.Start == e.text.Len() {
					return e.pt(m.Start).Line, true
				}
				b := m
				b.End++
				if q := b.Through(st); q.Deleted || q.Start != r.Start {
					return e.pt(m.Start).Line, true
				}
			case after.Slice(r.Start, r.End).String() != e.text.Slice(m.Start, m.End).String():
				return e.pt(m.Start).Line, true
			}
		}
	}
	return 0, false
}

// emptyLineAt reports whether m is a comment on an empty line of t: its
// range is that line's break, or a point at the start of an empty line
// (the text's last, without a break).
func emptyLineAt(t rope.Rope, m marker.Mark) bool {
	l := t.OffsetToPoint(m.Start).Line
	if t.LineStart(l) != m.Start || t.LineEnd(l) != m.Start {
		return false
	}
	return m.End == m.Start || m.End == t.LineStart(min(l+1, t.LineCount()-1)) && l+1 < t.LineCount()
}
