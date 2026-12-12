package ui

import (
	"fmt"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/decor"
)

// ---------------------------------------------------------------- comments in a multibuffer
//
// Comments in the excerpts of a multibuffer (note 06 plan, step 5) work as
// in the file's tab, because an excerpt is a window on the file's own
// document: a comment is made on the file's text (offsets of the file's
// buffer, which the excerpt's editor shows whole), stored per file, and
// placed in every view of the file through its anchor, so one made in the
// tab shows in the excerpts and the other way round.
//
//   - The gutter's comment button (R47.7): hover or tap a line, click, or
//     drag down the gutter; with a selection, the selection's button. cmd-K
//     with the caret in an excerpt does the same. The comment box (the one
//     composer, as in a tab) opens in the excerpt itself, under the last
//     line of the range it shows (step 6); the file is not made a tab, and
//     the keys come back to the multibuffer when it closes.
//   - Marks: every excerpt that shows a line of a comment's range has its
//     mark, on the first of those lines (a range across the excerpt's top
//     edge has it on the excerpt's first line).
//   - Boxes (R33): under the last line of the range the excerpt shows. A
//     range two excerpts show has its box under the first of them only (the
//     plan's open question 2, default); the other shows the mark, which
//     opens and closes the same box. Which boxes are open is the
//     workspace's: the file's tab shows the same.
//   - The highlight of commented ranges, as in the tab.

// mbComments sets on the multibuffer's list what comments add to an
// excerpt. Each hook finds the file's record when asked: a record that is
// closed and read again is another document, and an item over the old one
// gets nothing from it.
func (w *Workspace) mbComments(p *mbPane, l *view.List) {
	tabOf := func(it *view.TextItem) *tab {
		if t := w.tabs[it.Path]; t != nil && it.Path != "" && it.Doc == t.doc {
			return t
		}
		return nil // a read-only copy past the cap is not the file
	}
	l.LaneKey = w.listLaneKey
	if p.by == byTour { // its change ticks: a diff landed is asked again
		l.LaneKey = func() any { return tourLaneKey{w.listLaneKey(), w.chgLanded()} }
	}
	l.Decor = func(it *view.TextItem) func(*buffer.Snapshot, int, int) []decor.Span {
		return func(snap *buffer.Snapshot, from, to int) []decor.Span {
			var out []decor.Span
			if t := tabOf(it); t != nil {
				if p.by == byTour { // the changes first, as in the file's tab
					out = tourChanges(w.changeMarks(t, snap, from, to), it, snap)
				}
				out = append(out, w.fileDecor(t)(snap, from, to)...)
			}
			out = w.withFind(out, w.findSpans(paneRight, nil, w.findItem(l, it), snap, from, to))
			if sp, ok := w.defHoverSpan(nil, l, it, snap, from, to); ok {
				out = append(out, sp)
			}
			return out
		}
	}
	l.Marks = func(id view.ItemID, it *view.TextItem) func(*buffer.Snapshot, int, int) []decor.Mark {
		return func(snap *buffer.Snapshot, from, to int) []decor.Mark {
			if t := tabOf(it); t != nil {
				return w.marksOf(t, w.mbMarkIn(p, id))(snap, from, to)
			}
			return nil
		}
	}
	l.Boxes = func(id view.ItemID, it *view.TextItem) func(*buffer.Snapshot, float32) []view.Box {
		return func(snap *buffer.Snapshot, width float32) []view.Box {
			t := tabOf(it)
			if t == nil {
				return nil
			}
			out := w.boxesOf(t, paneRight, w.mbBoxIn(p, t, id), id)(snap, width)
			if c := w.comp; c != nil && c.tab == t && c.mb == p && c.mbItem == id && w.shaper != nil {
				// the comment box begun in this excerpt: under the last
				// line of its range this excerpt shows
				if b, ok := w.composeBox(snap, w.mbMarkIn(p, id)); ok {
					out = append(out, b)
				}
			}
			return out
		}
	}
	l.OnGutter = func(h port.Host, id view.ItemID, ed *view.Editor, _ int, mark string) bool {
		if mark == "" {
			return false // the press goes on to the text: the comment button, or the caret
		}
		// as in the file pane: the mark opens or closes the comment's box.
		// The box may be in another excerpt (the first that shows the
		// range): the row pressed stays where it is all the same.
		l.Hold()
		w.pressMark(h, ed, comments.ID(mark), id)
		return true
	}
	l.OnBox = func(h port.Host, id view.ItemID, at port.Point) bool {
		return w.boxPress(h, w.whereIs(w.resultsTab(p)), id, id, at)
	}
	l.OnHover = func(mark string) { w.hoverComment = comments.ID(mark) }
	l.OnComment = func(id view.ItemID, it *view.TextItem) view.CommentHandler {
		if it.Path == "" || it.Locked != "" {
			return nil // a read-only copy: its button would comment on no file
		}
		return func(h port.Host, tv view.TextView, from, to int) {
			t := tabOf(it)
			if t == nil {
				w.noComment(h, "Excerpt stale — comment in the file tab")
				return
			}
			if !w.codeMoved(h, l.EditorOf(id), from, to) {
				w.commentHere(h, t, tv, from, to, id)
			} // in the excerpt; the file is not made a tab
		}
	}
	// no button where the comment key opens the tour's box instead
	// (tourCommentHere): its click would comment where the key does not
	l.CommentReady = func() bool { return w.comp == nil && !p.tourBoxRules() }
}

// placeComposer puts the comment box begun in an excerpt where this frame
// painted it, in window coordinates (paneAt routes the pointer by it); a
// box out of view has no place.
func (w *Workspace) placeComposer() {
	c := w.comp
	if c == nil || c.mbItem == 0 {
		return
	}
	w.lay.comp, w.lay.compBox = port.Rect{}, port.Rect{}
	mb := c.mb
	if mb == nil {
		mb = w.listResults()
	}
	ms := w.whereIs(w.resultsTab(mb))
	rev := w.bodyOf(ms)
	if mb == nil || ms == noSide || w.sides[ms].cur == nil || w.sides[ms].cur.res != mb || !visible(rev) || c.local.Dy() <= 0 {
		return
	}
	vt, ok := mb.list.TextOrigin(c.mbItem)
	if !ok {
		return
	}
	o := port.Point{X: rev.Min.X, Y: rev.Min.Y + vt}
	w.lay.comp = offset(c.local, o)
	w.lay.compBox = intersect(offset(c.localBox, o), rev)
}

// mbMarkIn is the excerptIn of item id of a multibuffer for marks: every
// excerpt that shows a line of the range has its mark.
func (w *Workspace) mbMarkIn(p *mbPane, id view.ItemID) excerptIn {
	return func(snap *buffer.Snapshot, a, b int) (int, int, bool) {
		first, last := rangeLines(snap.Text(), a, b)
		wf, wl, ok := p.m.Shown(id, snap)
		return wf, wl, ok && wl >= first && wf <= last
	}
}

// mbBoxIn is the excerptIn of item id of a multibuffer for boxes: the box
// is in the first excerpt that shows a line of the range (mbuf.MB.BoxHome).
func (w *Workspace) mbBoxIn(p *mbPane, t *tab, id view.ItemID) excerptIn {
	return func(snap *buffer.Snapshot, a, b int) (int, int, bool) {
		first, last := rangeLines(snap.Text(), a, b)
		home, wf, wl, ok := p.m.BoxHome(t.path, snap, first, last)
		return wf, wl, ok && home == id
	}
}

// mbCaret is the excerpt editor with the caret in the multibuffer, and its
// file's record; nil if the caret is in none (or in a read-only copy).
func (w *Workspace) mbCaret() (*view.Editor, *tab) {
	mb := w.listResults()
	if mb == nil {
		return nil, nil
	}
	id, fe := mb.list.Focused()
	if fe == nil {
		return nil, nil
	}
	if t := w.tabs[mb.m.PathOf(id)]; t != nil && fe.Doc == t.doc {
		return fe, t
	}
	return nil, nil
}

// ---------------------------------------------------------------- for scripts and scenarios

// MultibufferCommentButton is where the multibuffer's comment button was
// painted in the last frame, in window coordinates: the excerpt (from 1,
// among its text items), the line (from 1), and whether it is a
// selection's.
func (w *Workspace) MultibufferCommentButton() (excerpt, line int, at port.Point, sel, ok bool) {
	mb := w.listResults()
	if mb == nil {
		return 0, 0, port.Point{}, false, false
	}
	id, l, p, sel, ok := mb.list.CommentButton()
	if !ok {
		return 0, 0, port.Point{}, false, false
	}
	rev := w.bodyOf(w.listSide())
	return w.mbExcerptNo(id), l + 1, port.Point{X: p.X + rev.Min.X, Y: p.Y + rev.Min.Y}, sel, true
}

// MultibufferMark is a gutter mark the multibuffer painted in the last
// frame: the excerpt (from 1), the line (from 1), the comment, and a point
// on it in window coordinates.
type MultibufferMark struct {
	Excerpt, Line int
	ID            comments.ID
	At            port.Point
}

// MultibufferMarks are the gutter marks the multibuffer painted in the last
// frame, excerpt by excerpt, line by line.
func (w *Workspace) MultibufferMarks() []MultibufferMark {
	mb := w.listResults()
	if mb == nil {
		return nil
	}
	var out []MultibufferMark
	for _, m := range mb.list.PaintedMarks() {
		out = append(out, MultibufferMark{Excerpt: w.mbExcerptNo(m.Item), Line: m.Line + 1, ID: comments.ID(m.ID),
			At: port.Point{X: m.At.X + w.bodyOf(w.listSide()).Min.X, Y: m.At.Y + w.bodyOf(w.listSide()).Min.Y}})
	}
	return out
}

// mbExcerptNo is the number (from 1) of text item id among the
// multibuffer's text items; 0 if it is none.
func (w *Workspace) mbExcerptNo(id view.ItemID) int {
	snap := w.listResults().m.Snapshot()
	k := 0
	for i := 0; i < snap.Len(); i++ {
		it := snap.Item(i)
		if it.Kind != view.TextWindow {
			continue
		}
		k++
		if it.ID == id {
			return k
		}
	}
	return 0
}

// CommentLines are the lines (from 1) comment id's range is on in its
// file's open document now, as every view of the file places it.
func (w *Workspace) CommentLines(id comments.ID) (first, last int, ok bool) {
	list := w.commentList()
	for i := range list {
		v := &list[i]
		if v.ID != id {
			continue
		}
		t := w.tabs[v.Path]
		if t == nil {
			return 0, 0, false
		}
		snap := t.doc.Buf.Snapshot()
		a, b, ok := w.place(v, snap)
		if !ok {
			return 0, 0, false
		}
		f, l := rangeLines(snap.Text(), a, b)
		return f + 1, l + 1, true
	}
	return 0, 0, false
}

// MultibufferCaret says where the multibuffer's caret is, "PATH:LINE"
// (line from 1, of the file), or "none": the excerpt that has it, named by
// its file, which reads the same whichever excerpts are still loading.
func (w *Workspace) MultibufferCaret() string {
	mb := w.listResults()
	if mb == nil {
		return "none"
	}
	id, ed := mb.list.Focused()
	if ed == nil {
		return "none"
	}
	snap := mb.m.Snapshot()
	for i := 0; i < snap.Len(); i++ {
		it := snap.Item(i)
		if it.ID != id || it.Text == nil || it.Text.Doc == nil {
			continue
		}
		p := it.Text.Doc.Buf.Snapshot().Text().OffsetToPoint(ed.Selections().Main().Head)
		return fmt.Sprintf("%s:%d", it.Text.Path, p.Line+1)
	}
	return "none"
}

// tourLaneKey is a tour's LaneKey: the list's, and the file diffs landed.
type tourLaneKey struct {
	list   any
	landed uint64
}

// tourChanges is a tour stop's share of its file's change marks (the
// file tab's, t.chg): those meeting the lines its excerpt shows (all of
// them for a file entered whole), cut to them. No removed-lines triangle and no clickable bar: a results list
// has no removed-lines block to open (removedlines.go).
func tourChanges(fs []decor.Span, it *view.TextItem, snap *buffer.Snapshot) []decor.Span {
	if len(fs) == 0 {
		return nil
	}
	text := snap.Text()
	ws, we := 0, text.Len() // no window: the file shown whole (entered)
	if it.Window != nil {
		win, ok := it.Window(snap)
		if !ok || win.Hide || win.Last < win.First {
			return nil
		}
		ws = text.LineStart(win.First)
		if win.Last+1 < text.LineCount() {
			we = text.LineStart(win.Last + 1) // past the last line's end: a blank last line is met (view meets)
		}
	}
	out := fs[:0]
	for _, s := range fs {
		if s.From == s.To || s.To <= ws || s.From >= we { // lines only removed: no block to open here
			continue
		}
		s.From, s.To, s.BarKey, s.Dot, s.DotOpen = max(s.From, ws), min(s.To, we), 0, 0, false // a replaced range: wash and bar, no triangle
		out = append(out, s)
	}
	return out
}
