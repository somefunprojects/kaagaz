package view

import (
	"sort"
	"strconv"

	"github.com/somefunprojects/kaagaz/internal/godecl"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/rope"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// Folding in a file tab (R116; notes/design/24-hidden-ranges.md). A fold
// hides the lines of a top-level Go declaration under its first line, the
// head. The row tree's fold depth is the only record of what is folded:
// no list of folds is kept beside it. Which lines may fold comes from the
// document's declarations (godecl, the sticky header's parse); whether a
// head is folded comes from the tree (the line after it is hidden), so a
// fold whose declaration no longer parses still shows and still opens.
//
// The note's rules, as built here:
//
//  1. No caret or selection end rests on a hidden line. Up and down step
//     over a fold (shownStep, rowStep). Anything else that puts one there
//     (find, go to line, undo, an agent, a jump, a sideways step) opens
//     the fold, in settle (keepUnfolded). Fold itself first moves the ends
//     inside to the end of the head (keepOut).
//  2. A selection may span a fold; deleting it deletes the hidden lines.
//  3. A change to the text that touches a hidden line opens its fold, as
//     does one that adds or removes lines on a head line (spliceTree).
//     Typing on a head's own line leaves the fold as it is.
//  4. Simple form: a comment box on a hidden line is not drawn; going to
//     it puts the caret there, which opens the fold (rule 1).
//  5. Folding moves a scroll anchor inside the fold to the head.
//  6. Simple form: a tree reset (resetTree) opens every fold.

// foldOK reports whether this editor folds: a file tab's (the one with
// the sticky header) on a Go file, never a review's window, a cell or a
// view without a gutter.
func (e *Editor) foldOK() bool { return e.foldTab() && !e.Wrap }

// foldTab reports whether this is an editor that folds when soft wrap is
// off. Folds and soft wrap do not mix (the manager's smaller form, after
// review): with wrap on there are no folds and no carets, and turning it
// on opens every fold (syncWrap). The fold column keeps its width either
// way, so toggling wrap moves no text sideways.
func (e *Editor) foldTab() bool {
	return e.Sticky && !e.embedded && !e.windowed() && !e.NoGutter && e.Doc != nil && IsGo(e.Doc.Path)
}

// hiddenTo is the last line of the fold line i is hidden under, or -1 if
// line i is shown. O(log n) plus the tree's nodes in the fold.
func (e *Editor) hiddenTo(i int) int {
	if i <= 0 || i >= e.tree.Count() || !e.tree.Line(i).Hidden {
		return -1
	}
	_, last, _ := e.tree.HiddenRange(i)
	return last
}

// folded reports whether line is a folded head, and how many lines are
// hidden under it.
func (e *Editor) folded(line int) (n int, ok bool) {
	if last := e.hiddenTo(line + 1); last > line {
		return last - line, true
	}
	return 0, false
}

// shownStep is the shown line n shown lines below line (above for n < 0),
// clamped to the text: a fold counts as its head alone.
func (e *Editor) shownStep(line, n int) int {
	last := e.text.LineCount() - 1
	for ; n > 0 && line < last; n-- {
		line++
		if h := e.hiddenTo(line); h >= 0 {
			line = h + 1
			if line > last { // a fold to the end: its head is the last shown line
				f, _, _ := e.tree.HiddenRange(h)
				return f - 1
			}
		}
	}
	for ; n < 0 && line > 0; n++ {
		line--
		if e.hiddenTo(line) >= 0 {
			f, _, _ := e.tree.HiddenRange(line)
			line = f - 1
		}
	}
	return line
}

// foldDecls is the declarations of the current text that a fold may take
// (godecl, top-level only), none if this editor does not fold or the
// text's parse has not landed (a big one is parsed elsewhere).
func (e *Editor) foldDecls(wait bool) []godecl.Decl {
	if !e.foldOK() || e.text.Len() > godecl.MaxBytes || e.snap == nil || e.snap.Rev() != e.rev {
		return nil
	}
	if !wait {
		if _, _, ready := e.tryDecl(0); !ready {
			return nil
		}
	}
	return e.Doc.decls.All(uint64(e.rev), e.textBytes)
}

// foldable is the declaration of ds whose head is line and that spans
// more than one line, if any. One whose last line is another's first is
// not (a fold would hide the other's head).
func foldable(ds []godecl.Decl, line int) (godecl.Decl, bool) {
	i := sort.Search(len(ds), func(i int) bool { return ds[i].Line >= line })
	if i == len(ds) || ds[i].Line != line || ds[i].End <= line {
		return godecl.Decl{}, false
	}
	if i+1 < len(ds) && ds[i+1].Line <= ds[i].End || i > 0 && ds[i-1].End >= line {
		return godecl.Decl{}, false
	}
	return ds[i], true
}

// foldHead is what the gutter shows on a line: no caret, an open one or a
// closed one.
type foldHead int8

const (
	headNone foldHead = iota
	headOpen
	headClosed
)

// foldHeads is the gutter caret of each line of lrs.
func (e *Editor) foldHeads(lrs []lineRef) []foldHead {
	if !e.foldOK() {
		return nil
	}
	ds := e.foldDecls(false)
	out := make([]foldHead, len(lrs))
	for k, l := range lrs {
		if _, ok := e.folded(l.i); ok {
			out[k] = headClosed
		} else if _, ok := foldable(ds, l.i); ok {
			out[k] = headOpen
		}
	}
	return out
}

// foldColW is the width of the gutter's fold column, right of the marker
// column: 0 in an editor that does not fold.
// A pane narrower than foldColMin characters has no fold column: its text
// keeps every cell (a comment box's head, testrig h5-limit), and folds are
// made and opened by key only; their "⋯ N lines" still shows.
func (e *Editor) foldColW() float32 {
	if !e.foldTab() || e.size.X < foldColMin*e.charW {
		return 0
	}
	return e.Theme.Space.Mark + e.Theme.Space.Unit // narrow: a 360 px tab keeps its comment box whole (TestR75A…)
}

const foldColMin = 48

// foldColX is the left edge of the fold column.
func (e *Editor) foldColX() float32 { return e.numRight() + max(0, e.Theme.Space.MarkerCol) }

// paintFoldCaret draws a line's gutter caret: down for a head that is
// open, right for a folded one.
func (e *Editor) paintFoldCaret(c port.Canvas, h foldHead, top, rowH float32) {
	if h == headNone || e.foldColW() == 0 {
		return
	}
	col := e.Theme.Tertiary
	if h == headClosed {
		col = e.Theme.Secondary
	}
	Chevron(c, &e.Theme, port.Point{X: e.snapPx(e.foldColX() + e.foldColW()/2), Y: top + rowH/2}, h == headOpen, col)
}

// foldTail is the mark after a folded head's text: the ellipsis and how
// many lines are hidden, painted via paintTails (decor.go).
func foldTail(n int) string { return "⋯ " + strconv.Itoa(n) + " lines" }

// foldPress handles a press on the fold column: on a head it folds or
// opens. It reports whether the press was the fold column's.
func (e *Editor) foldPress(h port.Host, ev port.PointerEvent) bool {
	if !e.foldOK() || e.foldColW() == 0 || ev.Mods != 0 || ev.Pos.X < e.foldColX() || ev.Pos.X >= e.gutterW() {
		return false
	}
	line, ok := e.lineAt(ev.Pos, false)
	if !ok {
		return false
	}
	if _, ok := e.folded(line); ok {
		e.unfoldHead(line)
	} else if d, ok := foldable(e.foldDecls(false), line); ok && e.paintedOpen(line) {
		e.foldDecl(d)
	} else {
		return false
	}
	h.Invalidate()
	return true
}

// foldCaretAt reports whether p is on a gutter caret as the editor is now.
func (e *Editor) foldCaretAt(p port.Point) bool {
	if !e.foldOK() || e.foldColW() == 0 || p.X < e.foldColX() || p.X >= e.gutterW() {
		return false
	}
	line, ok := e.lineAt(p, false)
	if !ok {
		return false
	}
	if _, ok := e.folded(line); ok {
		return true
	}
	_, ok = foldable(e.foldDecls(false), line)
	return ok
}

// paintedOpen reports whether the last frame painted head unchanged with
// its next line under it: a click folds only what was seen open, never a
// fold an unseen change opened since (an agent's edit inside, rule 3).
func (e *Editor) paintedOpen(head int) bool {
	ls := e.text.LineStart(head)
	was, seen := e.seenLines(ls, ls, 1)
	if !seen {
		return false
	}
	for i, pl := range e.aimLines {
		if pl.Line == was {
			return i+1 == len(e.aimLines) || e.aimLines[i+1].Line == was+1
		}
	}
	return false
}

// foldDecl folds d: rule 5, then rule 1's moves, then the tree.
func (e *Editor) foldDecl(d godecl.Decl) bool {
	if d.End <= d.Line || d.End >= e.tree.Count() || e.hiddenTo(d.Line) >= 0 || e.hiddenTo(d.Line+1) >= 0 {
		return false
	}
	if al := e.pt(e.anchorOff).Line; al > d.Line && al <= d.End {
		e.placeAnchor(e.text.LineStart(d.Line), 0)
	}
	e.keepOut(d.Line, d.End)
	if !e.treeEdit(e.tree.Fold(d.Line, d.End)) {
		return false
	}
	e.gen++
	return true
}

// openAt opens the fold line is hidden under, if any.
func (e *Editor) openAt(line int) {
	if e.hiddenTo(line) >= 0 && e.treeEdit(e.tree.Unhide(line)) {
		e.gen++
	}
}

// unfoldHead opens the fold under head.
func (e *Editor) unfoldHead(head int) bool {
	if e.hiddenTo(head+1) < 0 {
		return false
	}
	if !e.treeEdit(e.tree.Unhide(head + 1)) {
		return false
	}
	e.gen++
	return true
}

// keepOut moves every selection end on lines head+1..last to the end of
// head (rule 1, before a fold).
func (e *Editor) keepOut(head, last int) {
	lo, hi := e.text.LineStart(head+1), e.text.LineEnd(last)
	to := e.text.LineEnd(head)
	rs := e.sel.Ranges()
	moved := false
	for i, r := range rs {
		a, h := r.Anchor, r.Head
		if a >= lo && a <= hi {
			a = to
		}
		if h >= lo && h <= hi {
			h = to
		}
		if a != r.Anchor || h != r.Head {
			rs[i], moved = selection.Range{Anchor: a, Head: h}, true
		}
	}
	if moved {
		e.setSel(e.sel.MainIndex(), rs...)
		e.goalsOK = false
	}
}

// keepUnfolded opens every fold a selection end is on (rule 1), and the
// one a place to reveal is in (RevealOffset). settle calls it before
// anything reads the caret's row.
//
// A tab with no fold costs nothing here, however many cursors it has
// (TestR110UndoLargeGroupFrameCost: 20,000): folds are made only where
// foldOK holds (foldDecl), and soft wrap turning on opens them all
// (syncWrap). Without wrapped rows, a hidden line is the only way the tree
// has fewer rows than lines.
func (e *Editor) keepUnfolded() {
	if e.tree.Err() != nil || e.windowed() || !e.foldTab() || e.wrapW > 0 || e.tree.Rows() >= e.tree.Count() {
		return
	}
	if e.revealOn && !e.embedded { // a place shown without the caret (RevealOffset: a find hit)
		if line := e.pt(e.clipReveal()).Line; e.hiddenTo(line) >= 0 && e.treeEdit(e.tree.Unhide(line)) {
			e.gen++
		}
	}
	prev := -1
	for _, r := range e.rs {
		for _, off := range [2]int{r.Anchor, r.Head} {
			line := e.pt(min(off, e.text.Len())).Line
			if line == prev {
				continue
			}
			prev = line
			if e.hiddenTo(line) >= 0 && e.treeEdit(e.tree.Unhide(line)) {
				e.gen++
			}
		}
	}
}

// openTouched is rule 3 for one change of the text (in the coordinates of
// the editor's text): a fold it touches opens before the tree follows it.
// del and ins are the lines it removes and adds.
func (e *Editor) openTouched(p0, p1 rope.Point, del, ins int) {
	last := p1.Line
	if del > 0 || ins > 0 {
		last++ // lines added or removed on a head line: its fold opens
	}
	for line := p0.Line; line <= last && line < e.tree.Count(); line++ {
		if h := e.hiddenTo(line); h >= 0 {
			if e.treeEdit(e.tree.Unhide(line)) {
				e.gen++
			}
			line = h
		}
	}
}

// openTouchedAll is openTouched for each edit of cs (in the coordinates
// of the editor's text), before spliceTree splices any.
func (e *Editor) openTouchedAll(cs change.Set, pts [][2]rope.Point) {
	for i, ed := range cs.Edits() {
		del := pts[i][1].Line - pts[i][0].Line
		ins := 0
		for j := 0; j < len(ed.Text); j++ {
			if ed.Text[j] == '\n' {
				ins = 1
				break
			}
		}
		e.openTouched(pts[i][0], pts[i][1], del, ins)
	}
}

// ---------------------------------------------------------------- commands

// Fold folds the top-level declaration the main caret is in. It reports
// whether it did.
func (e *Editor) Fold() bool {
	if e.inFrame || !e.foldOK() {
		return false
	}
	e.sync()
	ds := e.foldDecls(true)
	d, in := godecl.Enclosing(ds, e.caretLine())
	if !in {
		return false
	}
	if d, ok := foldable(ds, d.Line); ok && e.foldDecl(d) {
		e.needReveal = true
		return true
	}
	return false
}

// Unfold opens the fold under the main caret's line. It reports whether
// it did.
func (e *Editor) Unfold() bool {
	if e.inFrame {
		return false
	}
	e.sync()
	return e.unfoldHead(e.caretLine())
}

// FoldAll folds every top-level declaration that spans more than one line.
// It reports whether any was folded.
func (e *Editor) FoldAll() bool {
	if e.inFrame || !e.foldOK() {
		return false
	}
	e.sync()
	ds := e.foldDecls(true)
	any := false
	for _, d := range ds {
		if d, ok := foldable(ds, d.Line); ok && e.foldDecl(d) {
			any = true
		}
	}
	if any {
		e.needReveal = true
	}
	return any
}

// UnfoldAll opens every fold. It reports whether there was one.
func (e *Editor) UnfoldAll() bool {
	if e.inFrame {
		return false
	}
	e.sync()
	return e.unfoldAll()
}

// unfoldAll opens every fold: one pass, since folds never nest here (a
// splice never makes a line deeper than both its neighbours).
func (e *Editor) unfoldAll() bool {
	if e.tree.Err() != nil || e.tree.Count() < 2 {
		return false
	}
	u := e.tree.Unfold(0, e.tree.Count()-1)
	if u.Err() != nil || u.Rows() == e.tree.Rows() {
		return false
	}
	e.tree = u
	e.gen++
	return true
}

// Folded reports how many lines are hidden under line (0: it is not a
// folded head), for a test or a host.
func (e *Editor) Folded(line int) int {
	n, _ := e.folded(line)
	return n
}
