package view

import (
	"errors"
	"fmt"
	"slices"
	"sort"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/history"
	"github.com/somefunprojects/kaagaz/text/rope"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// Undo is scoped by the view it is asked in (R51, R52, R110): a file view
// undoes the person's next group of its file; a List with ViewUndo (a
// multibuffer or review pane) the person's group with the highest sequence
// (history GroupInfo.Seq, one counter across documents) among its files,
// through that file's own history. There is no second log: every view reads
// the same stacks, so nothing is undone twice, and no group spans files.
//
// Under R110 cmd-Z and cmd-shift-Z act on the first press, always, in every
// pane: the undo (redo) is applied immediately, the view scrolls to the
// change, and only what the undo touched is highlighted (Tints.UndoTarget)
// until the person's next action. No show-first step, no timers, no animation.

// ---------------------------------------------------------------- the group an undo takes

// pickGroup is the one place that chooses (R52(1)): of docs, the one whose
// next person group for an undo (redo) has the highest sequence. ok is false
// when none has one.
func pickGroup(docs []*Document, redo bool) (*Document, bool) {
	var pick *Document
	var best uint64
	for _, d := range docs {
		id, _, err := d.Hist.PreviewTop(Human, redo)
		if err != nil {
			continue
		}
		if g, ok := groupOf(d, id, redo); ok && (pick == nil || g.Seq > best) {
			pick, best = d, g.Seq
		}
	}
	return pick, pick != nil
}

// groupOf is group id of d's person undo (redo) stack.
func groupOf(d *Document, id history.GroupID, redo bool) (history.GroupInfo, bool) {
	u, r := d.Hist.Groups(Human)
	st := u
	if redo {
		st = r
	}
	for _, g := range st {
		if g.ID == id {
			return g, true
		}
	}
	return history.GroupInfo{}, false
}

// undoTarget previews the group an undo (or redo) of d would revert next:
// the head it was mapped to, the change it would make there (sorted,
// disjoint), and the conflicts that refuse it.
func (d *Document) undoTarget(redo bool) (head *buffer.Snapshot, eds []change.Replace, conflicts []buffer.Conflict, err error) {
	_, p, err := d.Hist.PreviewTop(Human, redo)
	if err != nil {
		return nil, nil, nil, err
	}
	head = d.Buf.Snapshot()
	cs := p.Changes
	if head.Rev() != p.Base {
		since, err := head.ChangesSince(p.Base)
		if err != nil {
			return nil, nil, nil, err
		}
		cs = cs.Map(since, false)
	}
	return head, cs.Edits(), p.Conflicts, nil
}

// linesOf is the first and last line of head the edits touch.
func linesOf(head *buffer.Snapshot, eds []change.Replace) (first, last int) {
	text := head.Text()
	n := text.Len()
	return text.OffsetToPoint(min(eds[0].Start, n)).Line, text.OffsetToPoint(min(eds[len(eds)-1].End, n)).Line
}

func pathName(d *Document) string {
	if d.Path == "" {
		return "another file"
	}
	return d.Path
}

func undoName(redo bool) string {
	if redo {
		return "redo"
	}
	return "undo"
}

// ---------------------------------------------------------------- post-undo highlight

// undoState is what an Editor keeps for undo beyond the document's history.
type undoState struct {
	// Aside is retired under R110 (show-first is gone); kept so existing
	// reviewer tests compile without edits.
	Aside bool
	// viewUndo, if set, is what cmd-Z (or redo) does instead of this
	// file's undo: the List's undo across its files.
	viewUndo func(redo bool) bool
	// slot is the window's one post-undo highlight owner (UndoSlot): this
	// editor's own until a List or workspace shares theirs.
	slot *UndoSlot
	// mark is the range(s) highlighted as what the last undo/redo changed.
	mark *undoMark
}

// UndoSlot owns the window's single post-undo highlight (R110): when an
// undo or redo lands in any view, its highlight replaces any earlier one
// and clears on the person's next non-undo action in any pane. Every view
// of a window shares one slot (ShareUndo); a standalone view has its own.
type UndoSlot struct {
	ed  *Editor
	gen uint64
}

// Cancel clears the active post-undo highlight, if any.
func (s *UndoSlot) Cancel() {
	if s.ed != nil {
		s.ed.mark = nil
		s.ed = nil
	}
}

// set installs m as the active post-undo highlight on ed, replacing any
// earlier highlight in the window.
func (s *UndoSlot) set(ed *Editor, m *undoMark) {
	if s.ed != nil && s.ed != ed {
		s.ed.mark = nil
	}
	ed.mark = m
	s.ed = ed
	s.gen++
}

// Pending always reports false under R110 (undo acts on the first press,
// never waiting for a second). Kept for byte-identical retired tests.
func (s *UndoSlot) Pending() bool { return false }

// Act is told of each input event before anything handles it; any action
// of the person's other than an undo/redo that installs a new highlight
// clears the previous highlight.
func (s *UndoSlot) Act(ev port.Event) func() {
	switch ev := ev.(type) {
	case port.Stroke:
		if ev.Key == port.KeyNone {
			return func() {}
		}
		gen := s.gen
		return func() {
			if s.gen == gen {
				s.Cancel()
			}
		}
	case port.PointerEvent:
		if ev.Kind == port.PointerMove || ev.Kind == port.PointerLeave {
			return func() {}
		}
	case port.KeyRelease:
		return func() {}
	}
	s.Cancel()
	return func() {}
}

// dirtyBy clears the post-undo highlight when the person types through
// text input or IME.
func (s *UndoSlot) dirtyBy(_ *Editor) { s.Cancel() }

// ShareUndo makes s the editor's undo highlight slot.
func (e *Editor) ShareUndo(s *UndoSlot) { e.slot = s }

// ShareUndo makes s the List's undo highlight slot, and its items' editors'.
func (l *List) ShareUndo(s *UndoSlot) {
	l.slot = s
	for _, le := range l.eds {
		le.ed.slot = s
	}
}

func (e *Editor) undoAct(ev port.Event) func() { return e.slot.Act(ev) }
func (l *List) undoAct(ev port.Event) func()   { return l.slot.Act(ev) }

// CancelUndo clears the window's active post-undo highlight.
func (e *Editor) CancelUndo() { e.slot.Cancel() }

// CancelUndo clears the window's active post-undo highlight.
func (l *List) CancelUndo() { l.slot.Cancel() }

// UndoPending always reports false under R110 (kept for retired tests).
func (e *Editor) UndoPending() bool { return false }

// UndoPending always reports false under R110 (kept for retired tests).
func (l *List) UndoPending() bool { return false }

// markRange is one sorted, disjoint byte range in undoMark's revision.
// join distinguishes a zero-width deletion/join point created by the undo
// itself from restored text (!join, from < to): if an agent later deletes
// restored text it is dropped rather than becoming a join mark, and if an
// agent inserts inside restored text the range splits around the agent's
// bytes so only what the undo put there stays highlighted.
type markRange struct {
	from, to int
	join     bool
}

// undoMark holds the sorted, disjoint byte ranges in the post-undo text at
// rev that the undo/redo changed.
type undoMark struct {
	rev buffer.Rev
	rs  []markRange
}

// changedRanges computes the post-change byte ranges in applied's result
// text for each edit of applied (sorted, disjoint).
func changedRanges(applied change.Set) []markRange {
	eds := applied.Edits()
	if len(eds) == 0 {
		return nil
	}
	rs := make([]markRange, 0, len(eds))
	delta := 0
	for _, ed := range eds {
		a := ed.Start + delta
		b := a + len(ed.Text)
		rs = append(rs, markRange{from: a, to: b, join: a == b})
		delta += len(ed.Text) - (ed.End - ed.Start)
	}
	return rs
}

// setUndoMark highlights what applied changed at rev, replacing any earlier
// highlight in the window.
func (e *Editor) setUndoMark(rev buffer.Rev, applied change.Set) {
	rs := changedRanges(applied)
	if len(rs) == 0 {
		e.slot.Cancel()
		return
	}
	e.slot.set(e, &undoMark{rev: rev, rs: rs})
}

// syncMark advances e.mark's ranges to e.snap if another writer edited the
// buffer while the highlight is shown, replaying each log entry since m.rev
// so the surviving marks are independent of how many frames painted between
// foreign revisions. Restored-text ranges are trimmed or split around foreign
// edits (never highlighting foreign bytes, never turning a deleted span into
// a join mark), and join marks crossed by a single foreign deletion are
// dropped. Edits after the last mark return in O(1).
func (e *Editor) syncMark() *undoMark {
	m := e.mark
	if m == nil || e.snap == nil {
		return nil
	}
	if e.snap.Rev() == m.rev {
		return m
	}
	if e.snap.Rev() < m.rev {
		e.slot.Cancel()
		return nil
	}
	rs := m.rs
	for ent := range e.snap.Entries(m.rev) {
		if len(rs) == 0 {
			break
		}
		rs = applyEditsToMarks(rs, ent.Changes.Edits())
	}
	if len(rs) == 0 {
		e.slot.Cancel()
		return nil
	}
	m.rs, m.rev = rs, e.snap.Rev()
	return m
}

func applyEditsToMarks(rs []markRange, eds []change.Replace) []markRange {
	if len(eds) == 0 || len(rs) == 0 {
		return rs
	}
	firstStart := eds[0].Start
	if last := rs[len(rs)-1]; (!last.join && last.to <= firstStart) || (last.join && last.from < firstStart) {
		return rs
	}
	keep := sort.Search(len(rs), func(i int) bool {
		if rs[i].join {
			return rs[i].from >= firstStart
		}
		return rs[i].to > firstStart
	})
	next := make([]markRange, keep, len(rs))
	copy(next, rs[:keep])
	ei, delta := 0, 0
	for _, r := range rs[keep:] {
		if r.join {
			p := r.from
			for ei < len(eds) && (eds[ei].End < p || (eds[ei].End == p && eds[ei].Start < p)) {
				delta += len(eds[ei].Text) - (eds[ei].End - eds[ei].Start)
				ei++
			}
			if ei < len(eds) && eds[ei].Start < p && p < eds[ei].End {
				continue // foreign edit crossed the join: drop it
			}
			next = append(next, markRange{from: p + delta, to: p + delta, join: true})
			continue
		}
		for ei < len(eds) && eds[ei].End <= r.from {
			delta += len(eds[ei].Text) - (eds[ei].End - eds[ei].Start)
			ei++
		}
		cur := r.from
		for ei < len(eds) && eds[ei].Start < r.to {
			ed := eds[ei]
			if cur < ed.Start {
				next = append(next, markRange{from: cur + delta, to: ed.Start + delta})
			}
			if ed.End >= r.to {
				cur = r.to
				break
			}
			cur = ed.End
			delta += len(ed.Text) - (ed.End - ed.Start)
			ei++
		}
		if cur < r.to {
			next = append(next, markRange{from: cur + delta, to: r.to + delta})
		}
	}
	return next
}

// paintUndoMarksPart paints post-undo highlights falling inside one visible
// laid-out part [ps, pe) of a line, after selection backgrounds (so restored
// text stays visibly highlighted even when a selection is restored over it)
// and before text glyphs, using ll directly so long unwrapped lines never
// shape off-screen pieces mid-paint:
//   - restored text (!join): Bg Tints.UndoTarget over the changed bytes;
//   - mid-line deletion/join (join, from < le): a Theme.Removed vertical bar
//     placed right beside the caret ([x+1, x+1+bar]) so the caret never
//     covers it.
func (e *Editor) paintUndoMarksPart(c port.Canvas, ll *LineLayout, ox float32, lb, ps, pe, le int, top, rowH float32) {
	m := e.mark
	if m == nil || len(m.rs) == 0 || ps >= pe {
		return
	}
	lo := sort.Search(len(m.rs), func(k int) bool { return m.rs[k].to >= ps })
	bar := e.Theme.Space.Bar
	for _, r := range m.rs[lo:] {
		if r.from >= pe {
			break
		}
		if !r.join {
			a, b := max(r.from, ps)-lb, min(r.to, pe)-lb
			if a < b {
				e.spans = ll.SelSpans(a, b, e.spans[:0])
				for _, sp := range e.spans {
					c.Fill(port.R(ox+sp[0], top, ox+sp[1], top+rowH), e.Theme.Tints.UndoTarget)
				}
			}
			continue
		}
		if r.from >= ps && r.from < le {
			x := e.snapPx(ox + ll.CaretX(r.from-lb))
			c.Fill(port.R(x+1, top, x+1+bar, top+rowH), e.Theme.Removed)
		}
	}
}

// paintUndoMarksEOL paints post-undo highlight marks at the end of a line's
// last visible row (after selected line-break cells):
//   - a restored line break (!join, from <= le && to > le): one cell of
//     Tints.UndoTarget right after l.endX() (same geometry as a selected break);
//   - a deletion/join point at line end (join, from == le): the same
//     Theme.Removed bar beside the caret ([x+1, x+1+bar]) as mid-line joins,
//     touching no character of the line.
func (e *Editor) paintUndoMarksEOL(c port.Canvas, l lineRef, ls, le int, top, rowH, out float32) {
	m := e.mark
	if m == nil || len(m.rs) == 0 {
		return
	}
	lo := sort.Search(len(m.rs), func(k int) bool { return m.rs[k].to >= ls })
	bar := e.Theme.Space.Bar
	for _, r := range m.rs[lo:] {
		if r.from > le {
			break
		}
		if !r.join && r.from <= le && r.to > le {
			x := e.contentLeft() - out + float32(l.endX()-e.scrollX)
			c.Fill(port.R(x, top, x+e.charW, top+rowH), e.Theme.Tints.UndoTarget)
		} else if r.join && r.from == le {
			x := e.snapPx(e.contentLeft() - out + float32(l.endX()-e.scrollX))
			c.Fill(port.R(x+1, top, x+1+bar, top+rowH), e.Theme.Removed)
		}
	}
}

// ---------------------------------------------------------------- the List's undo

// ForgetPainted drops what its items' editors last painted (Editor.ForgetPainted).
func (l *List) ForgetPainted() {
	l.lane.settling = false // till a frame paints the lane again
	for _, le := range l.eds {
		le.ed.ForgetPainted()
	}
}

// ForgetAim says the latest frame did not paint its items' editors.
func (l *List) ForgetAim() {
	for _, le := range l.eds {
		le.ed.ForgetAim()
	}
}

// undo is cmd-Z (or redo) in a List, asked in the item whose editor is
// from (R51, R52, R110). Of the documents the List shows (ViewUndo; else
// from's file), pickGroup chooses. The first press finds or opens the item
// showing the change (growing an excerpt via Reveal or entering the file
// via EnterFile when needed), undoes it immediately, scrolls to it, and
// highlights what changed.
func (l *List) undo(from *Editor, redo bool) bool {
	h := from.host
	if h == nil {
		h = listHost{}
	}
	name := undoName(redo)
	l.take()
	docs := []*Document{from.Doc}
	for i := 0; i < l.snap.Len() && l.ViewUndo; i++ {
		if it := l.snap.Item(i); it.Kind == TextWindow && it.Text != nil && it.Text.Doc != nil && !slices.Contains(docs, it.Text.Doc) {
			docs = append(docs, it.Text.Doc)
		}
	}
	doc, ok := pickGroup(docs, redo)
	if !ok {
		from.msg = "nothing to " + name
		return false
	}
	head, eds, conflicts, err := doc.undoTarget(redo)
	switch {
	case errors.Is(err, history.ErrNothing):
		from.msg = "nothing to " + name
		return false
	case err != nil:
		from.msg = name + " failed: " + err.Error()
		return false
	}
	if len(eds) == 0 || len(conflicts) > 0 {
		idx, folded := -1, false
		for i := 0; i < l.snap.Len(); i++ {
			if it := l.snap.Item(i); it.Kind == TextWindow && it.Text != nil && it.Text.Doc == doc {
				if it.Folded {
					folded = true
				} else if idx < 0 || it.ID == l.focusID {
					idx = i
				}
			}
		}
		switch {
		case idx >= 0:
			return l.undoIn(h, from, idx, redo)
		case len(conflicts) > 0:
			from.msg = refusedMsg(name, conflicts)
			return false
		case folded:
			from.msg = fmt.Sprintf("Cannot %s: %s is folded — unfold it first", name, pathName(doc))
			return false
		}
		return l.undoIn(h, from, idx, redo)
	}
	first, last := linesOf(head, eds)
	idx := l.showing(doc, head, first, last)
	if idx < 0 {
		if r := l.nearest(doc, head, first, last); r >= 0 && l.snap.Item(r).Text.Reveal(head, first, last) {
			l.settle(h)
			idx = l.showing(doc, head, first, last)
		}
	}
	if idx < 0 && l.Unfold != nil {
		for i := 0; i < l.snap.Len() && idx < 0; i++ {
			if it := l.snap.Item(i); it.Folded && l.holds(it, doc, head, first, last) && l.Unfold(h, it.ID) {
				l.settle(h)
				idx = l.showing(doc, head, first, last)
			}
		}
	}
	if idx < 0 && l.EnterFile != nil {
		for i := 0; i < l.snap.Len() && idx < 0; i++ {
			if it := l.snap.Item(i); it.Kind == TextWindow && it.Text != nil && it.Text.Doc == doc && l.EnterFile(h, it.ID) {
				l.settle(h)
				idx = l.showing(doc, head, first, last)
			}
		}
	}
	if idx < 0 {
		from.msg = fmt.Sprintf("Cannot %s: change is at %s:%d (not shown in this view)", name, pathName(doc), first+1)
		return false
	}
	return l.undoIn(h, from, idx, redo)
}

// undoIn makes the undo in item idx (the item gets the keys; the next frame
// scrolls to the change by the jump rule and paints its highlight).
func (l *List) undoIn(h port.Host, from *Editor, idx int, redo bool) bool {
	if idx < 0 {
		from.msg = "nothing to undo here"
		return false
	}
	it := l.snap.Item(idx)
	ted := l.editor(it)
	if ted == nil {
		from.msg = "View not ready yet"
		return false
	}
	ted.sync()
	ted.syncWindow(false, 0)
	ted.host, ted.msg = h, ""
	ok := ted.undoNow(redo)
	if ted != from {
		from.msg = ted.msg
		if ok {
			// setFocus sends FocusEvent to old and new editors, which
			// would clear the highlight undoNow just installed; keep it.
			m := ted.mark
			l.setFocus(h, it.ID)
			if m != nil {
				ted.slot.set(ted, m)
			}
		}
	}
	if ok {
		ted.touched(h, ted.keyMargin())
		ted.revealJump = true
	}
	return ok
}

// showing is the item that shows lines first..last of doc in head (any
// item of doc when first < 0 is not asked: -1): the item with the keys if
// it does, else one in view, else the nearest to the keys. -1 for none.
func (l *List) showing(doc *Document, head *buffer.Snapshot, first, last int) int {
	if first < 0 {
		return -1
	}
	fi, hasF := l.at(l.focusID)
	inView := map[ItemID]bool{}
	for _, v := range l.vis {
		if v.text && v.vh > 0 {
			inView[v.id] = true
		}
	}
	pick, rank, dist := -1, 3, 0
	for i := 0; i < l.snap.Len(); i++ {
		it := l.snap.Item(i)
		if it.Kind != TextWindow || it.Text == nil || it.Text.Doc != doc {
			continue
		}
		if w := it.Text.Window; w != nil {
			win, ok := w(head)
			if !ok || win.Hide || first < win.First || last > win.Last {
				continue
			}
		}
		if it.Folded {
			continue // no editor shows it: an undo unfolds it first (Unfold, nearest, Reveal)
		}
		r, d := 2, i
		if hasF {
			d = abs(i - fi)
		}
		switch {
		case hasF && i == fi:
			r = 0
		case inView[it.ID]:
			r = 1
		}
		if r < rank || (r == rank && d < dist) {
			pick, rank, dist = i, r, d
		}
	}
	return pick
}

// holds reports whether text item it of doc has lines first..last in
// its window (folded or not).
func (l *List) holds(it Item, doc *Document, head *buffer.Snapshot, first, last int) bool {
	if it.Kind != TextWindow || it.Text == nil || it.Text.Doc != doc || it.Text.Window == nil {
		return false
	}
	win, ok := it.Text.Window(head)
	return ok && !win.Hide && win.First <= first && last <= win.Last
}

// nearest is the item of doc that can be grown to show lines first..last
// (TextItem.Reveal) and is nearest to them in lines, the nearest to the
// keys of two as near. -1 for none.
//
// An item shows no line that the text items just before it on the same
// document show (a multibuffer's clip, note 06 plan §1): one whose run of
// such items above shows line first already cannot show it however it
// grows, and is not a candidate. The first of a run always is.
func (l *List) nearest(doc *Document, head *buffer.Snapshot, first, last int) int {
	fi, hasF := l.at(l.focusID)
	pick, best, bestD := -1, 0, 0
	runLast := -1 // the last line the text items just above, on doc, show
	for i := 0; i < l.snap.Len(); i++ {
		it := l.snap.Item(i)
		if it.Kind == Header {
			continue
		}
		if it.Kind != TextWindow || it.Text == nil || it.Text.Doc != doc || it.Text.Window == nil {
			runLast = -1
			continue
		}
		win, ok := it.Text.Window(head)
		if !ok {
			runLast = -1
			continue
		}
		above := runLast
		if win.Last < above {
			above = -1 // above the run's lines (excerpts of one file listed out of order): no clip of the run's
		}
		runLast = max(runLast, win.Last)
		if it.Text.Reveal == nil || first <= above {
			continue
		}
		gap := 0
		switch {
		case last < win.First:
			gap = win.First - last
		case first > win.Last:
			gap = first - win.Last
		}
		d := i
		if hasF {
			d = abs(i - fi)
		}
		if pick < 0 || gap < best || (gap == best && d < bestD) {
			pick, best, bestD = i, gap, d
		}
	}
	return pick
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// ---------------------------------------------------------------- places (enter a file, and back)

// Place is where the reader is in a List: the first row wholly in view and
// where it is on the screen, and the item with the keys with its
// selection. Its positions are stamped: edits made meanwhile, by anyone,
// move them as they move the text.
type Place struct {
	row *listHold
	sel *pendSel
}

// pendSel is a selection for an item, installed at the next settle (the
// item's editor may not exist yet).
type pendSel struct {
	id    ItemID
	buf   *buffer.Buffer
	rev   buffer.Rev
	main  int
	first int
	rs    []selectionRange
}

type selectionRange struct{ anchor, head int }

// Place returns where the reader is now (as the last frame painted it).
func (l *List) Place() Place {
	var p Place
	for i := range l.vis {
		v := &l.vis[i]
		if v.top+v.h <= 0 || v.top >= l.size.Y {
			continue
		}
		if hd := l.rowOf(v, max(v.top, 0), true); hd != nil {
			p.row = hd
			break
		}
	}
	if ed := l.focusEd(); ed != nil {
		p.sel = selOf(l.focusID, ed)
	}
	return p
}

func selOf(id ItemID, ed *Editor) *pendSel {
	ed.sync()
	s := &pendSel{id: id, buf: ed.Doc.Buf, rev: ed.rev, main: ed.sel.MainIndex(), first: ed.sel.FirstIndex()}
	for _, r := range ed.sel.Ranges() {
		s.rs = append(s.rs, selectionRange{r.Anchor, r.Head})
	}
	return s
}

// Restore puts the reader back at p from the next frame on: the row where
// it was on the screen, the keys and the selection in the item they were
// in. A part whose item left is skipped.
func (l *List) Restore(p Place) {
	l.CancelUndo()
	if p.row != nil {
		r := *p.row
		l.hold = &r
	}
	l.pend = p.sel
}

// Carry moves the reader from item from to item to, which shows the same
// document (an excerpt and its whole file): from the next frame on, the
// caret (if from has the keys) is in to at the same offsets and its row
// where it was on the screen; else the first line from shows is, with the
// caret at its start, and to has the keys.
func (l *List) Carry(from, to ItemID) {
	l.CancelUndo()
	l.OffText = false
	var v *visItem
	for i := range l.vis {
		if l.vis[i].id == from {
			v = &l.vis[i]
		}
	}
	le := l.eds[from]
	if le == nil {
		l.pend = &pendSel{id: to}
		return
	}
	ed := le.ed
	if from == l.focusID {
		l.HoldCaret()
		if l.hold != nil && l.hold.id == from {
			l.hold.id = to
		}
		s := selOf(to, ed)
		l.pend = s
		return
	}
	if v != nil {
		if hd := l.rowOf(v, max(v.top, 0), true); hd != nil {
			hd.id = to
			l.hold = hd
			if hd.text {
				off, err := ed.snap.Resolve(hd.at)
				if err == nil {
					l.pend = &pendSel{id: to, buf: ed.Doc.Buf, rev: ed.snap.Rev(), rs: []selectionRange{{off, off}}}
					return
				}
			}
		}
	}
	s0, _ := ed.bounds()
	ed.sync()
	l.pend = &pendSel{id: to, buf: ed.Doc.Buf, rev: ed.rev, rs: []selectionRange{{s0, s0}}}
}

// applyPend installs a pending selection (Restore, Carry) once its item has
// an editor, and gives that item the keys.
func (l *List) applyPend(h port.Host) {
	p := l.pend
	if p == nil {
		return
	}
	idx, ok := l.at(p.id)
	if !ok {
		l.pend = nil
		return
	}
	if l.shaper == nil {
		return // before the first frame: kept until there is an editor
	}
	ed := l.editor(l.snap.Item(idx))
	l.pend = nil
	if ed == nil {
		return
	}
	l.setFocus(h, p.id)
	if p.buf == nil || p.buf != ed.Doc.Buf || len(p.rs) == 0 {
		return
	}
	ed.sync()
	ed.syncWindow(false, 0)
	var cs change.Set
	mapped := ed.rev != p.rev
	if mapped {
		var err error
		if cs, err = ed.snap.ChangesSince(p.rev); err != nil || p.rev > ed.rev {
			return
		}
	}
	rs := make([]selection.Range, 0, len(p.rs))
	for _, r := range p.rs {
		a, b := r.anchor, r.head
		if mapped {
			if a > cs.LenBefore() || b > cs.LenBefore() {
				return
			}
			a, _ = cs.MapPos(a, rope.Left, change.Simple)
			b, _ = cs.MapPos(b, rope.Left, change.Simple)
		}
		rs = append(rs, selection.Range{Anchor: a, Head: b})
	}
	ed.setSelFirst(min(p.main, len(rs)-1), min(p.first, len(rs)-1), slices.Clip(rs)...)
	ed.snapSelection(false)
	ed.keepShown()
	ed.winMoved = ""
	ed.goalsOK = false
}

// caretAtChange reports whether the main caret is on a line the change
// applied (from the revision before the head to the head) wrote or touched:
// the view, which follows the caret, then shows what was undone. A
// selection's end at the start of a line is on the line before it (the
// last line it touches, as selectedLines counts); a change at the start of
// a line touches the line before it too (taking out a whole line is taking
// out the break that ends the line before: the undo of a copied or moved
// line, keys-lines).
func (e *Editor) caretAtChange(applied change.Set, redo bool) bool {
	eds := applied.Edits()
	if len(eds) == 0 || e.text.Len() != applied.LenAfter() {
		return true
	}
	m := e.sel.Main()
	p := e.text.OffsetToPoint(min(m.Head, e.text.Len()))
	line := p.Line
	if m.Head == m.To() && !m.Empty() && p.Col == 0 && line > e.text.OffsetToPoint(m.From()).Line {
		line--
	}
	l0, l1 := line, line
	f := e.text.OffsetToPoint(min(m.From(), e.text.Len())).Line
	tp := e.text.OffsetToPoint(min(m.To(), e.text.Len()))
	t := tp.Line
	if !m.Empty() && tp.Col == 0 && t > f {
		t--
	}
	if !redo || e.lineH > 0 && float32((e.heights().Top(t)+e.heights().Height(t)-e.heights().Top(f)).Px()) <= e.viewH() {
		l0, l1 = f, t
	}
	delta := 0
	for _, ed := range eds {
		a := ed.Start + delta
		b := a + len(ed.Text)
		pa := e.text.OffsetToPoint(a)
		la := pa.Line
		if pa.Col == 0 && la > 0 {
			la--
		}
		if l1 >= la && l0 <= e.text.OffsetToPoint(b).Line {
			return true
		}
		delta += len(ed.Text) - (ed.End - ed.Start)
	}
	return false
}
