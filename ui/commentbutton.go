package ui

import (
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// The comment button in the file pane's gutter (ruling R47.7; the button
// itself is the text view's: view/commentbutton.go). Its click, or a drag
// down the gutter from it, opens the comment box (R33) on what it names, as
// the comment key does on the selection or the caret's line. The window and
// the embedded view (package embed) are both this workspace, so both have it.

// commentButton is the file pane editor's OnComment and CommentReady for
// tab t: no button while a comment box is open. The button is a comment
// gesture (commentHere), as in an excerpt of the multibuffer.
func (w *Workspace) commentButton(t *tab) (view.CommentHandler, func() bool) {
	return func(h port.Host, tv view.TextView, from, to int) {
			if !w.codeMoved(h, t.ed, from, to) {
				w.commentHere(h, t, tv, from, to, 0)
			}
		}, func() bool {
			return w.comp == nil && !t.doc.Buf.Snapshot().Fixed() // an outside file takes no comment
		}
}

// hoverButton tells every open file editor where the pointer is (q, r: the
// side under it and its body rect, or noSide), or that it is not over it.
func (w *Workspace) hoverButton(h port.Host, q paneID, r port.Rect, e port.PointerEvent) {
	hoveredEd := (*view.Editor)(nil)
	if q != noSide {
		hoveredEd, _ = w.viewOf(q)
	}
	for p := range w.sides {
		for _, v := range w.sides[p].tabs {
			if v.kind == kindFile && v.ed != nil && v.ed != hoveredEd {
				v.ed.PointerGone(paneHost{h})
			}
		}
	}
	if hoveredEd != nil {
		ev := e
		ev.Pos = port.Point{X: e.Pos.X - r.Min.X, Y: e.Pos.Y - r.Min.Y}
		hoveredEd.Event(paneHost{h}, ev)
	}
}

// CommentButton is where the file pane's comment button was painted in the
// last frame, in window coordinates, and the line it is on (from 1). sel
// says it is the button of a selection.
func (w *Workspace) CommentButton() (line int, at port.Point, sel, ok bool) {
	if w.cur == nil || w.cur.ed == nil {
		return 0, port.Point{}, false, false
	}
	l, p, sel, ok := w.cur.ed.CommentButton()
	fr := w.bodyOf(w.fileSide())
	return l + 1, port.Point{X: p.X + fr.Min.X, Y: p.Y + fr.Min.Y}, sel, ok
}

// ComposerLines are the lines (from 1) the open comment box is on.
func (w *Workspace) ComposerLines() (first, last int, ok bool) {
	if w.comp == nil {
		return 0, 0, false
	}
	return w.comp.first, w.comp.last, true
}
