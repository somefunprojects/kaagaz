package ui

import (
	"strings"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// ---------------------------------------------------------------- the right-click menu
//
// A secondary press (the right button; ctrl-click on macOS, giosurface) on
// the file pane's text opens a short menu of commands that apply there, at
// the pointer. It is the dropdown (crumbs.go) holding commands: one popup at
// a time, painted by paintDrop. A row runs on the release of a press on it;
// a wheel does nothing; every other gesture closes it and does nothing else.

// The text view's clipboard commands, run by their keys (menuRun).
const (
	menuCopy  = "clipboard.copy"
	menuPaste = "clipboard.paste"
)

func (d *dirList) isMenu() bool { return d.open() && d.menu }

// menuPress is a pointer press: one while the menu is open is the menu's;
// a secondary press on the file pane's text opens it. False: the press goes
// on as it would have.
func (w *Workspace) menuPress(h port.Host, e port.PointerEvent) bool {
	if d := w.dropdown; d.open() { // the crumbs' list too, at a secondary press (secondary)
		// the menu as painted: a primary press on a row arms it; every
		// other press, any button, anywhere, closes it and is taken whole,
		// to its release (menuRelease)
		d.armed = -1
		if i := int((e.Pos.Y - w.lay.dropRows.Min.Y) / w.th.Space.NoticeRow); e.Button == port.ButtonPrimary && in(w.lay.dropRows, e.Pos) && i < len(d.rows) {
			d.armed = i // it runs on its release there
		} else if e.Button != port.ButtonPrimary || !in(w.lay.dropR, e.Pos) {
			w.closeDrop(h)
			w.menuPressHeld = true
		}
		return true
	}
	if e.Button != port.ButtonSecondary {
		return false
	}
	q, r := w.sideAt(e.Pos)
	tg, ok := w.textTargetAt(e.Pos)                                                              // the code of the review, results and tours, as cmd-click finds it
	if s := w.sideOf(q); s != nil && s.cur != nil && s.cur.kind == kindFile && s.cur.ed != nil { // a file's: as before
		tg = textTarget{ed: s.cur.ed, tab: s.cur.file, at: port.Point{X: e.Pos.X - r.Min.X, Y: e.Pos.Y - r.Min.Y}}
		ok = !(w.comp != nil && in(w.lay.compBox, e.Pos) || w.inp != nil && (in(w.lay.inputBox, e.Pos) || w.inp.open != nil && in(w.lay.quick, e.Pos) || (w.inp.symFile != nil || w.inp.symWS != nil) && in(w.lay.sym, e.Pos)))
	}
	if !ok || tg.tab == nil || !w.HasFile() || w.modal != nil || in(w.lay.dropR, e.Pos) {
		return true // no code, or the list as last painted (closed since: frame.go): the press does nothing
	}
	ed, at := tg.ed, tg.at
	_, _, onBox := ed.BoxAt(at)
	_, onMark := ed.MarkAt(at)
	_, inGutter := ed.GutterAt(at)
	off, ok := ed.OffsetAt(at)
	if !ok || onBox || onMark || inGutter {
		return true
	}
	to, ok := ed.Aim(at) // on what the latest frame painted there (R84), decided before anything changes
	if !ok {
		w.say("Line changed or off screen — try again")
		h.Invalidate() // the words show now
		return true
	}
	off, _ = ed.OffsetAt(to)
	_, _, _, on := nameUnder(ed, to) // past: on no glyph of a name, though the caret may touch one
	past, m, keep := !on, selection.Caret(off), inSelection(ed.Selections(), off)
	if keep {
		m, past = ed.Selections().Main(), false // the caret stays: the lookups ask at it
	}
	rows := w.menuRows(tg, m, past)
	if len(rows) == 0 {
		return true // nothing applies: nothing happens
	}
	// from here on the press is the menu's, never the text's
	w.cancelUndo() // as any press (pointer); Event's undo.Act never sees it
	w.pressEndsAim(e.Pos)
	w.jumped = false
	if w.inp != nil {
		w.closeInput(h, false) // as any press outside the box
	}
	w.dropdown = nil // the crumbs' list, or the rest of a click that closed one
	parked := w.comp != nil
	if parked { // as a press in the text: the box closes, its words kept as a draft
		w.pressClosed = w.editingDraft()
		w.parkComposer(h)
	}
	w.focusSide(h, q)
	if tg.list != nil {
		tg.list.FocusItem(paneHost{h}, tg.item) // the pressed excerpt takes the keys, as a press on it
	}
	if !keep {
		ed.SelectRange(paneHost{h}, off, off)
	}
	w.dropdown = &dirList{menu: true, at: e.Pos, size: w.size, rows: rows, armed: -1, side: q, ed: ed}
	w.lay.dropR, w.lay.dropRows = port.Rect{}, port.Rect{} // until painted, a press is elsewhere
	w.syncFocus(h)
	h.Invalidate()
	return true
}

// secondary takes a lone secondary button's press (menuPress), drags and release before anything
// sees them (Event); during a primary gesture its press is ignored whole. True: taken.
func (w *Workspace) secondary(h port.Host, e port.PointerEvent) bool {
	if e.Kind == port.PointerPress {
		if w.menuPressHeld = e.Button == port.ButtonSecondary && w.capture == paneNone && !w.dragSplit && !(w.dropdown.isMenu() && w.dropdown.armed >= 0) && !(w.modal != nil && w.modal.down >= 0); w.menuPressHeld {
			w.guard("menu", func() { w.menuPress(h, e) })
		}
		return e.Button == port.ButtonSecondary
	}
	took := w.menuPressHeld && (e.Kind == port.PointerDrag || e.Kind == port.PointerRelease)
	w.menuPressHeld = w.menuPressHeld && e.Kind != port.PointerRelease
	return took
}

// menuLost: d is a menu on a list's code whose side lost the keys or whose
// excerpt is no longer the list's focused one (overSides, paintDrop, menuRelease).
func (w *Workspace) menuLost(d *dirList) bool {
	if !d.isMenu() || w.listOf(d.side) == nil {
		return false
	}
	_, ed := w.listOf(d.side).Focused()
	return w.kside != d.side || ed != d.ed
}

// inSelection reports whether off is in one of the selections (its ends
// too); a caret is none.
func inSelection(s selection.Set, off int) bool {
	for _, r := range s.Ranges() {
		if !r.Empty() && off >= r.From() && off <= r.To() {
			return true
		}
	}
	return false
}

// menuRows is what applies at ed's caret and selection: the lookups where
// a name is (references and implementations, in code; implementations, in
// Go), comment and copy with a selection, paste where the text takes it.
func (w *Workspace) menuRows(tg textTarget, m selection.Range, past bool) []dirRow {
	var rows []dirRow
	add := func(id, title, key string) { rows = append(rows, dirRow{name: id, text: title, key: key}) }
	clip := func(cmd string) string { // none where the host keeps it
		if s, ok := w.textKey(cmd); ok && !w.reservedKey(s) {
			return KeyString(s)
		}
		return ""
	}
	ed, path := tg.ed, tg.tab.path
	tv := ed.TextView()
	if name, s, ok := nameAt(tv.Text, m.Head); ok && !past && w.def() != nil && !isDefKeyword(path, name) {
		add(CmdDefinition, "Go to definition", w.keyHint(CmdDefinition))
		if inCode(path, tv.Text, s) {
			add(CmdReferences, "Find references", w.keyHint(CmdReferences))
			if strings.HasSuffix(path, ".go") { // gopls alone answers it
				add(CmdImplementations, "Find implementations", w.keyHint(CmdImplementations))
			}
		}
	}
	if tg.list == nil { // a list's code is no file tab: renameWhy's first refusal
		if _, _, why := w.renameWhy(tg.tab, ed, m.Head); why == "" && !past {
			add(CmdRename, "Rename symbol", w.keyHint(CmdRename))
		}
	} else if tg.list == w.rv.code.list && oldWhy(w.rv.code.src.Current().ItemOf(tg.item)) == "" { // the pressed item's
		add(CmdOpenOld, "Open Old Version", w.keyHint(CmdOpenOld))
	}
	if !m.Empty() && (tg.list == nil || commentWhy(tg.tab, tv, m.From(), m.To()) == "" && ed.SeenAsIs(m.From(), m.To(), true)) { // where the comment key comments (beginComment); a file tab's as before
		add(CmdComment, "Comment on selection", w.keyHint(CmdComment))
	}
	if !m.Empty() {
		add(menuCopy, "Copy", clip(menuCopy))
	}
	if tg.list == nil || ed.Doc.ReadOnlyReason() == "" && ed.Locked == "" { // where the text takes it
		add(menuPaste, "Paste", clip(menuPaste))
	}
	return rows
}

// textKey is the live text view's key for its command cmd.
func (w *Workspace) textKey(cmd string) (port.Stroke, bool) {
	for _, b := range w.keymap().Text().Bindings {
		if f := strings.Fields(b.Keys); len(f) == 1 && b.Command == cmd {
			return ParseKey(viewToKey(f[0]))
		}
	}
	return port.Stroke{}, false
}

// menuRelease is a pointer drag or release while the menu is open: the
// release of a press on a row runs it there; elsewhere it runs nothing.
func (w *Workspace) menuRelease(h port.Host, e port.PointerEvent) bool {
	d := w.dropdown
	if !d.isMenu() {
		return false
	}
	if e.Kind != port.PointerRelease || d.armed < 0 {
		return e.Kind != port.PointerMove // a move hovers as before (frame.go)
	}
	i := d.armed
	d.armed = -1
	if w.menuLost(d) {
		w.closeDrop(h) // never a row on another excerpt
	} else if in(w.lay.dropRows, e.Pos) && int((e.Pos.Y-w.lay.dropRows.Min.Y)/w.th.Space.NoticeRow) == i {
		w.menuRun(h, d.rows[i].name)
	}
	return true
}

// menuRun closes the menu and runs id as its key would at this moment: the
// clipboard's by its key, the workspace's commands by id (Run), as a key.
func (w *Workspace) menuRun(h port.Host, id string) {
	w.closeDrop(h)
	if s, ok := w.textKey(id); ok {
		w.event(h, s)
		return
	}
	w.touch()
	w.keys++ // a key's doing: what waited on the last key has been moved on from
	w.movedOn()
	w.Run(h, id)
}

// menuEvent is an event before the workspace takes it: any key and the
// window's focus going close the menu, a wheel is only taken, and each does
// nothing else. Nothing is held after it: a key's repeats act (front
// ruling 2026-11-24). True: the event is taken.
func (w *Workspace) menuEvent(h port.Host, e port.Event) bool {
	if e == (port.FocusEvent{}) {
		w.menuPressHeld = false // a release that never came
	}
	d := w.dropdown
	if !d.isMenu() {
		return false
	}
	if _, wheel := e.(port.ScrollEvent); w.modal != nil || wheel && w.menuLost(d) { // a lost menu's wheel closes it and scrolls
		w.closeDrop(h) // the close modal takes the keys and the pointer (R95)
		return false
	}
	switch e := e.(type) {
	case port.Stroke:
		if e.Key == port.KeyNone {
			return false // a modifier alone
		}
		w.closeDrop(h)
		return true
	case port.ScrollEvent:
		return true
	case port.FocusEvent:
		if !e.Focused {
			w.closeDrop(h)
		}
	}
	return false
}

// menuText is typed or composed text (the input method's): replacing a..b
// with text, or marking a..b (marked). While the menu is open it closes it
// and is taken, that event alone. True: taken. A composition the menu's
// press ended is the gate's to drop (view/imegate.go): its commit lands
// nowhere, as after any press.
func (w *Workspace) menuText(a, b int, text string, marked bool) (taken bool) {
	if !w.dropdown.isMenu() {
		return false
	}
	w.closeDrop(nopHost{})
	w.wakeUp()
	return true
}

// menuBox is where the menu is painted: at its point, flipped left or up
// where the window has no room, inside the window.
func (w *Workspace) menuBox(face port.FontSpec) port.Rect {
	d, sp := w.dropdown, &w.th.Space
	title, key := float32(0), float32(0)
	for _, r := range d.rows {
		title = max(title, w.cache.Get(w.shaper, r.text, face).Width)
		if r.key != "" {
			key = max(key, w.cache.Get(w.shaper, r.key, face).Width+3*sp.Gap)
		}
	}
	W, H := w.size.X, w.size.Y
	wide := min(title+key+sp.Pad+max(sp.Pad, sp.Lane)+2*sp.Divider, W)
	high := min(float32(len(d.rows))*sp.NoticeRow+2*sp.Divider, H)
	x, y := d.at.X, d.at.Y
	if x+wide > W {
		x -= wide
	}
	if y+high > H {
		y -= high
	}
	x, y = max(0, min(x, W-wide)), max(0, min(y, H-high))
	return port.R(x, y, x+wide, y+high)
}
