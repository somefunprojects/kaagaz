package ui

import (
	"slices"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// ---------------------------------------------------------------- free sides (everything is a tab, job D)
//
// Any tab may be in either side: ctrl-cmd-right moves the shown tab to the
// second side, ctrl-cmd-left to the first, making the side if there is
// none; cmd-\ shows a file in the other side too (a second view of the one
// document, its own caret, selection and scroll), and moves a tab of which
// there is one (the review, results). Moving is never a close: the tab and
// its view go as they are. At most two sides, nothing nests; a side whose
// last tab goes goes (roles). The second side is to the right if both
// halves keep about 80 columns of code, else below (bottom); "Turn the
// split" swaps them.

// focusSide gives side p the keys at its shown tab (a press, a tab key,
// cmd-alt-\): the roles follow, and entering a list refreshes the tree (R61).
func (w *Workspace) focusSide(h port.Host, p paneID) {
	s := w.sideOf(p)
	if s == nil || s.cur == nil {
		return
	}
	if s.cur.kind != kindFile && w.keysRole() != paneRight {
		w.lookAtTree() // R61
	}
	w.moveFocus(h, p)
}

// moveFocus is the single side-based focus writer: it gives side p the keys
// without triggering a tree refresh (used by focusSide, and when returning
// keys after a box closes or releasing a hold).
func (w *Workspace) moveFocus(h port.Host, p paneID) {
	s := w.sideOf(p)
	if s == nil || s.cur == nil {
		return
	}
	fs, ls := w.fileSide(), w.listSide()
	w.kside, w.keysOff, w.placed = p, false, true
	w.settle()
	if (fs != w.fileSide() || ls != w.listSide()) && w.shaper != nil {
		w.relayout() // the roles moved between sides: what a press is aimed at follows now
	}
	w.syncFocus(h)
}

// holdOff holds the keys off all code (the R84 hold); clearAgain also drops
// any pending comment-key retry.
func (w *Workspace) holdOff(clearAgain bool) {
	w.keysOff = true
	if clearAgain {
		w.again = false
	}
}

// unholdKeys releases the R84 hold on a second comment key ("press again"):
// a keysOff hold returns to the file side if one is shown, else stays on
// kside; a list hold clears its OffText/Refused flags.
func (w *Workspace) unholdKeys(h port.Host) {
	if w.isHeldOff() {
		if fs := w.fileSide(); fs != noSide {
			w.moveFocus(h, fs)
		} else {
			w.moveFocus(h, w.kside)
		}
	} else if l := w.focusedList(); l != nil && w.keysRole() == paneRight {
		l.OffText, l.Refused = false, false
	}
	w.hold = false
	w.syncFocus(h)
}

// sideFor is the side t shows in: the one with the keys if it has a view
// of t, else the one that has; else where a new tab opens (openSide). No
// second view is made but by cmd-\.
func (w *Workspace) sideFor(t *tab) paneID {
	for _, p := range []paneID{w.kside, w.fileSide(), other(w.kside)} {
		if w.viewIn(t, p) != nil {
			return p
		}
	}
	return w.openSide()
}

// newSide is the second side, made (empty, to be given a tab at once) if
// there is none, turned right or bottom by the room (orient).
func (w *Workspace) newSide() paneID {
	if !w.twoSides() {
		w.bottom = !w.roomRight()
	}
	return paneRight
}

// roomRight: side by side, both halves keep about 80 columns of code at
// the text size now (the gutter as a pane's least room says it).
func (w *Workspace) roomRight() bool {
	col := 0.6 * w.th.Code.Size // a code face's advance, until a shaper says
	if w.shaper != nil {
		if g := w.cache.Get(w.shaper, "0", w.th.Code).Width; g > 0 {
			col = g
		}
	}
	half := (w.size.X - w.th.Space.Divider) / 2
	return w.size.X <= 0 || half >= 80*col+2*w.th.Space.Side
}

// moveTab is ctrl-cmd-right (to the second side) and ctrl-cmd-left (to the
// first): the shown tab of the side with the keys goes to the other side
// with the keys, as it is. A side's only tab with no other side, or a
// tab already there, stays. A file that side shows already is shown
// there: this view goes, as one of two views closes (nothing is lost).
func (w *Workspace) moveTab(h port.Host, to paneID) {
	from := w.kside
	s := &w.sides[from]
	v := s.cur
	if v == nil || from == to || len(s.tabs) == 1 && !w.twoSides() {
		return
	}
	if v.kind == kindFile {
		if o := w.viewIn(v.file, other(from)); o != nil { // the side has it already: shown there, one view
			w.closeOneView(h, from, v)
			w.switchTo(h, w.whereIs(o), o)
			return
		}
	}
	if w.capture != paneNone {
		w.endPress() // what it was on moves from under it
	}
	v = w.carry(v, to)
	w.focusSide(h, w.whereIs(v))
	w.forgetPainted(true) // laid out anew: what was seen must be painted again (R84)
	h.Invalidate()
}

// carry moves v to side to (the second made if none), shown there, and
// returns it. The keys go with it if they were in its side; a side left
// with no tab goes (roles).
func (w *Workspace) carry(v *vtab, to paneID) *vtab {
	from := w.whereIs(v)
	s := &w.sides[from]
	if to == paneRight {
		to = w.newSide()
	}
	if v.kind == kindReview {
		w.reviewAt = to
	}
	s.tabs = deleteTab(s.tabs, v)
	if s.cur == v {
		s.cur = w.neighbourIn(s.tabs, v)
		s.crumbBack = 0
	}
	v.order = w.nextOrder() // last in its new side's strip
	w.addTab(to, v)
	if cur := w.whereIs(v); cur != paneNone {
		to = cur
	}
	if w.kside == from {
		w.kside = to
	}
	w.setCur(to, v) // roles: a first side left empty takes the second's place
	return v
}

// splitTab is cmd-\: the file the keys are in shows in the other side too,
// a second view of its document with the keys (the side made if there is
// none); a view there already is given the keys. A tab of which there is
// one (the review, results) moves instead.
func (w *Workspace) splitTab(h port.Host) {
	from := w.kside
	v := w.sides[from].cur
	if v == nil {
		return
	}
	if v.kind != kindFile {
		w.moveTab(h, other(from))
		return
	}
	t := v.file
	if o := w.viewIn(t, other(from)); o != nil {
		w.switchTo(h, other(from), o)
		return
	}
	if w.capture != paneNone {
		w.endPress()
	}
	nv := w.secondView(t, v, other(from))
	w.kside = w.whereIs(nv)
	w.setCur(w.kside, nv)
	w.focusSide(h, w.kside)
	w.forgetPainted(true)
	h.Invalidate()
}

// secondView makes a view of t in side to (the second made if none), from
// v's place: its caret, selection and top line, its own from then on.
func (w *Workspace) secondView(t *tab, v *vtab, to paneID) *vtab {
	if to == paneRight {
		to = w.newSide()
	}
	ed := w.newEditor(t.doc)
	w.dressEditor(t, ed)
	raw := t.rawMarkdown
	if v != nil {
		raw = v.rawMarkdown
		if view.IsMarkdown(t.path) {
			ed.Prose = !raw
		}
		sel := v.ed.Selections()
		ed.PutBack(sel.Main().Head, v.ed.TopLine()) // where the first view is, from now on its own
		if !sel.Main().Empty() {
			ed.SelectFrom(nopHost{}, sel, false) // its direction kept
		}
	}
	nv := &vtab{kind: kindFile, file: t, ed: ed, order: w.nextOrder(), rawMarkdown: raw}
	w.addTab(to, nv)
	if w.sides[to].cur == nil {
		w.setCur(to, nv)
	}
	return nv
}

// turnSplit is "Turn the split": the second side to the right or below.
func (w *Workspace) turnSplit(h port.Host) {
	if !w.twoSides() {
		w.say("Only one pane open — press %s to split", w.keyName(CmdTabSplit))
		return
	}
	w.bottom = !w.bottom
	w.forgetPainted(true) // every view lays out anew: what was seen must be painted again (R84)
	h.Invalidate()
}

// neighbourIn is the tab shown when v left tabs (v's place in it by order).
func (w *Workspace) neighbourIn(tabs []*vtab, v *vtab) *vtab {
	for _, t := range tabs {
		if t.order > v.order {
			return t
		}
	}
	if len(tabs) > 0 {
		return tabs[len(tabs)-1]
	}
	return nil
}

func deleteTab(tabs []*vtab, v *vtab) []*vtab {
	out := tabs[:0]
	for _, t := range tabs {
		if t != v {
			out = append(out, t)
		}
	}
	return out
}

// overSides is the one place that keeps what is open over a side with its
// side when the sides change (roles, after every change of sides, tabs or
// keys): the input slot and the close prompt are renumbered with their side
// (roles) and, their side gone, laid over the side with the keys
// (slotSide); the crumbs' or outline's dropdown, which is of the file
// role's header, closes the moment that header is another side's or
// another view's; the comment box is parked when its view is not shown
// (hostComposer, at the next settle of the keys).
func (w *Workspace) overSides() {
	if d := w.dropdown; d.open() && (w.menuLost(d) || w.listOf(d.side) == nil && (w.fileSide() != d.side || w.cur == nil || w.cur.ed != d.ed)) {
		w.closeDrop(nopHost{})
	}
}

// slotSide is the side a slot is laid out over (the input slot of find, go
// to line, quick open, search, the close prompt): at, if that side has tabs
// and (laid out: outer, non-empty when known) is on the screen, else the
// side with the keys. The one guard against a slot laid out nowhere: a
// role with no side, a side gone, the other side hidden when narrow.
// openInput, ask and doLayout all go through it.
func (w *Workspace) slotSide(at paneID, outer [2]port.Rect) paneID {
	s := w.sideOf(at)
	if s == nil || len(s.tabs) == 0 {
		return w.kside
	}
	if laid := outer[0].Dx() > 0 || outer[1].Dx() > 0; laid && outer[at].Dx() <= 0 {
		return w.kside
	}
	return at
}

// shownBy reports whether t is shown in an open tab other than skip: a
// view of it in a side (not counted when files is false: the close of t
// closes them all), or an open list tab that holds it (the review's tab,
// a results tab). The one rule of what "shown in a tab" is (R85b per
// document): a holder that is no open tab (the review's buffers while its
// tab is closed) shows nothing.
func (w *Workspace) shownBy(t *tab, files bool, skip *vtab) bool {
	for p := range w.sides {
		for _, v := range w.sides[p].tabs {
			switch {
			case v == skip:
			case v.kind == kindFile:
				if files && v.file == t {
					return true
				}
			case v.kind == kindResults:
				if v.res.bufs.held[t.path] {
					return true
				}
			case v.kind == kindReview:
				if b := w.rv.code.bufs; b != nil && b.held[t.path] {
					return true
				}
			}
		}
	}
	return false
}

// onlyIn is the files with unsaved text that the list tab v alone shows
// (shownBy, and no comment box on them): closing v would leave them in no
// tab, so the close asks.
func (w *Workspace) onlyIn(v *vtab) []string {
	var held map[string]bool
	switch v.kind {
	case kindResults:
		held = v.res.bufs.held
	case kindReview:
		if b := w.rv.code.bufs; b != nil {
			held = b.held
		}
	}
	var out []string
	for name := range held {
		if t := w.tabs[name]; t != nil && (w.comp == nil || w.comp.tab != t) && closeAsks(t.doc.CloseState()) && !w.shownBy(t, true, v) {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

// closingView is the view a close of the file name is about: the one
// shown in the side with the keys, else in the other, else any.
func (w *Workspace) closingView(name string) *vtab {
	t := w.tabs[name]
	if t == nil {
		return nil
	}
	for _, p := range []paneID{w.kside, other(w.kside)} {
		if v := w.viewIn(t, p); v != nil && w.sides[p].cur == v {
			return v
		}
	}
	return w.fileTab(t)
}

// viewOf is what side p paints: its file view's editor, or its list.
func (w *Workspace) viewOf(p paneID) (*view.Editor, *view.List) {
	s := w.sideOf(p)
	if s == nil || s.cur == nil {
		return nil, nil
	}
	if s.cur.kind == kindFile {
		return s.cur.ed, nil
	}
	return nil, w.listOfTab(s.cur)
}

// fileEditors is every view's editor of t: its tabs' in both sides, and its
// active one.
func (w *Workspace) fileEditors(t *tab) []*view.Editor {
	out := []*view.Editor{t.ed}
	for p := range w.sides {
		if v := w.viewIn(t, paneID(p)); v != nil && v.ed != t.ed {
			out = append(out, v.ed)
		}
	}
	return out
}

// lastResults is the results tab opened last, nil if none.
func (w *Workspace) lastResults() *vtab {
	var last *vtab
	for p := range w.sides {
		for _, v := range w.sides[p].tabs {
			if v.kind == kindResults && (last == nil || v.order > last.order) {
				last = v
			}
		}
	}
	return last
}
