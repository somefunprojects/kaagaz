package ui

import (
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// Side accessors (roles retirement, step 1; notes/roles-map.md §6): what the
// role cache (w.fs, w.ls, w.mb, w.cur, w.focus) says, answered from the
// sides alone (w.sides, w.kside and the tabs' kinds). No caller reads them
// yet; a test checks after every event of the sweeps that they agree with
// the cache (sideaccess_test.go). They assume settled sides (roles has run
// since the sides last changed), as every reader of the cache does.

// fileSide is the side the file role is in: the side with the keys if it
// shows a file (or the Keys tab over its file tabs: shows), else the other
// side if it does, else noSide. It is roles' pick: its "prev" stickiness
// never decides with two sides (a prev that shows a file and is not kside
// is the other side).
func (w *Workspace) fileSide() paneID { return w.sideShowing(true) }

// listSide is the side the list role is in: as fileSide, for a side that
// shows the review, results, or the Keys tab over no file tab.
func (w *Workspace) listSide() paneID { return w.sideShowing(false) }

// sideShowing is the side with the keys if it shows a file (file) or a list
// (!file), else the other side if it does, else noSide.
func (w *Workspace) sideShowing(file bool) paneID {
	for _, p := range []paneID{w.kside, other(w.kside)} {
		if w.shows(p, file) {
			return p
		}
	}
	return noSide
}

// focusedTab is the tab the side with the keys shows, nil if none. While
// the comment box or the input slot is open it still names the tab under
// them (target says who types).
func (w *Workspace) focusedTab() *vtab {
	if s := w.sideOf(w.kside); s != nil {
		return s.cur
	}
	return nil
}

// focusedKind is the kind of focusedTab; ok is false while there is none.
// The Keys tab is kindKeys here, whichever role it stands in for (shows).
func (w *Workspace) focusedKind() (k tabKind, ok bool) {
	if v := w.focusedTab(); v != nil {
		return v.kind, true
	}
	return 0, false
}

// focusedRole is the role the side with the keys is in: paneLeft if it
// shows a file (or the Keys tab over its file tabs), else paneRight. It is
// w.focus whenever the keys are not held (keysHeld).
func (w *Workspace) focusedRole() paneID {
	if w.shows(w.kside, true) || w.onEmpty() {
		return paneLeft
	}
	return paneRight
}

// keysRole is the role of the side with the keys (paneLeft for a file side,
// paneRight for a list side), or paneNone while keys are held off (R84:
// w.keysOff).
func (w *Workspace) keysRole() paneID {
	if w.keysOff {
		return paneNone
	}
	return w.focusedRole()
}

// isHeldOff reports whether the keys are held off all code (the R84 hold).
func (w *Workspace) isHeldOff() bool { return w.keysOff }

// keysHeld is held (the R84 hold) with the list side read from the sides:
// the keys held off any code (isHeldOff), or a refusal holding the list the
// side with the keys shows.
func (w *Workspace) keysHeld() bool {
	if w.isHeldOff() {
		return true
	}
	if !w.hold || w.focusedRole() != paneRight {
		return false
	}
	l := w.listOf(w.listSide())
	return l != nil && l.OffText && l.Refused
}

// What the side with the keys shows, by kind (roles retirement, step 2).
// The callers keep their gate on the keys' role (w.focus or target() ==
// paneRight: not held, no box, the list role has the keys); behind that
// gate the list role's side is the side with the keys, so each of these
// answers what w.mb, paneList() or codeList() answered there.

// focusIs reports whether the side with the keys shows a tab of kind k.
func (w *Workspace) focusIs(k tabKind) bool {
	got, ok := w.focusedKind()
	return ok && got == k
}

// focusedResults is the results the side with the keys shows, nil if it
// shows none (w.mb, behind the gate).
func (w *Workspace) focusedResults() *mbPane {
	if v := w.focusedTab(); v != nil && v.kind == kindResults {
		return v.res
	}
	return nil
}

// focusedList is the list the side with the keys shows: results, or the
// review as code; nil for a file, the Keys tab, or the review with no
// document (paneList(), behind the gate).
func (w *Workspace) focusedList() *view.List { return w.listOfTab(w.focusedTab()) }

// focusedCode is the review's code list if the side with the keys shows
// the review with a document, else nil (codeList(), behind the gate).
func (w *Workspace) focusedCode() *view.List {
	if w.focusIs(kindReview) && !w.gitUp() {
		return w.listOfTab(w.focusedTab())
	}
	return nil
}

// What the side with the keys shows for a file or Keys tab (roles retirement,
// step 3). As in step 2, callers keep their gate on w.focus / w.target() so
// the R84 hold (paneNone) and open boxes (paneComposer, paneInput) stay gated.

// focusedFile is the file tab the side with the keys shows, nil if it shows
// none (a list, or the Keys tab).
func (w *Workspace) focusedFile() *tab {
	if v := w.focusedTab(); v != nil && v.kind == kindFile {
		return v.file
	}
	return nil
}

// focusedEditor is the editor of the file tab the side with the keys shows,
// nil if it shows none (a list, or the Keys tab: matches editorOf(paneLeft)
// behind the gate).
func (w *Workspace) focusedEditor() *view.Editor {
	if v := w.focusedTab(); v != nil && v.kind == kindFile {
		return v.ed
	}
	return nil
}

// focusedKeys is the Keys tab the side with the keys shows, nil if it shows
// none.
func (w *Workspace) focusedKeys() *keysPane {
	if v := w.focusedTab(); v != nil && v.kind == kindKeys {
		return v.keys
	}
	return nil
}

// targetEditor is the editor that currently has the keyboard: the comment
// box's, the input slot's, or the focused file tab's (nil when keys are held,
// on a list, or on a Keys tab). It is editorOf(w.target()) read from the
// sides instead of w.fs.
func (w *Workspace) targetEditor() *view.Editor {
	switch w.target() {
	case paneComposer:
		if w.comp != nil {
			return w.comp.ed
		}
	case paneInput:
		if w.inp != nil {
			return w.inp.ed
		}
	case paneLeft:
		return w.focusedEditor()
	}
	return nil
}

// Role-side accessors (roles retirement, step 5a): what the list/file role
// shows even when keys are elsewhere, answered from the sides alone
// (w.sides, w.kside, tab kinds) rather than w.fs, w.ls, w.mb.

// listResults is the results pane shown in the list side, nil if none
// (replaces w.mb reads).
func (w *Workspace) listResults() *mbPane {
	if s := w.sideOf(w.listSide()); s != nil && s.cur != nil && s.cur.kind == kindResults {
		return s.cur.res
	}
	return nil
}

// listView is the list shown in the list side (results or review code view),
// nil if none (replaces paneList()).
func (w *Workspace) listView() *view.List { return w.listOf(w.listSide()) }

// reviewCode is the review's code list when the list side shows the review
// with a document, else nil (replaces codeList()).
func (w *Workspace) reviewCode() *view.List {
	cv := &w.rv.code
	if s := w.sideOf(w.listSide()); s != nil && s.cur != nil && s.cur.kind == kindReview && cv.doc != nil && cv.list != nil && !w.gitUp() {
		return cv.list
	}
	return nil
}

// sideAt returns the physical side whose laid-out body holds pt and that
// body's rect, or (noSide, zero) if pt is in neither side's body or the tab
// currently shown on that side was not the one painted there (R36).
func (w *Workspace) sideAt(pt port.Point) (paneID, port.Rect) {
	for p := range w.sides {
		if cur := w.sides[p].cur; cur != nil && cur == w.lay.tab[p] && visible(w.lay.body[p]) && in(w.lay.body[p], pt) {
			return paneID(p), w.lay.body[p]
		}
	}
	return noSide, port.Rect{}
}

// bodyOf returns the laid-out body rect of side p, or zero if p is noSide.
func (w *Workspace) bodyOf(p paneID) port.Rect {
	if p == paneLeft || p == paneRight {
		return w.lay.body[p]
	}
	return port.Rect{}
}

// headOf returns the laid-out header rect of side p, or zero if p is noSide.
func (w *Workspace) headOf(p paneID) port.Rect {
	if p == paneLeft || p == paneRight {
		return w.lay.head[p]
	}
	return port.Rect{}
}

// headAt returns the physical side whose laid-out header holds pt, or noSide.
func (w *Workspace) headAt(pt port.Point) paneID {
	for p := range w.sides {
		if w.sides[p].cur != nil && in(w.lay.head[p], pt) {
			return paneID(p)
		}
	}
	return noSide
}

// captureRect is the laid-out rect of capture target p: a physical side's
// body, or the composer / input box's text rect.
func (w *Workspace) captureRect(p paneID) port.Rect {
	switch p {
	case paneLeft, paneRight:
		if s := w.sideOf(p); s != nil && s.cur != nil {
			return w.lay.body[p]
		}
	case paneComposer:
		return w.lay.comp
	case paneInput:
		return w.lay.inputText
	}
	return port.Rect{}
}

// captureView is the editor or list of capture target p (physical side or box).
func (w *Workspace) captureView(p paneID) (*view.Editor, *view.List) {
	switch p {
	case paneLeft, paneRight:
		return w.viewOf(p)
	case paneComposer:
		if w.comp != nil {
			return w.comp.ed, nil
		}
	case paneInput:
		if w.inp != nil {
			return w.inp.ed, nil
		}
	}
	return nil, nil
}
