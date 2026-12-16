package ui

import (
	"errors"
	"slices"
	"strings"

	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/rope"
	"github.com/somefunprojects/kaagaz/text/selection"
	"github.com/somefunprojects/kaagaz/view"
)

// ---------------------------------------------------------------- back and forward through jumps (nav.back, nav.forward)
//
// DECISIONS.md, "Back and forward through jumps". One history per window
// of the places the caret jumped from: every jump (go to line, a
// definition, find's next and previous, a place opened at lines, a
// comment selected, a file shown by tab, quick open, a crumb or a host's
// Open, results shown, a file entered from them, back and forward
// themselves) records the place it leaves: leave (show calls it for a
// file switch, jumpTo for every ui jump; a file shown and then a place
// selected in it record once, quietly). Back takes the newest place left
// and keeps where the caret is now for forward; forward the other way. A
// new jump drops what forward had. The arrival is where the caret is when
// back is pressed, so a place moved within by arrows is the one forward
// returns to (JetBrains does the same; VS Code records a caret move of
// more than a few lines as well: not here, the simpler rule).
//
// Offsets are stamped with the buffer's revision and carried through the
// edits made since (Snapshot.Resolve through the buffer's log, stamp.at),
// by the person or an agent; a file closed since is shown again (read
// again from disk: a deleted one is skipped), its offsets clamped to the
// text read.

// navCap is how many places the history keeps, back and forward together;
// the oldest goes first.
const navCap = 100

// navPlace is a place the caret was: the side with the keys and the tab it
// showed, there the file's selection or the list's place; for a file, the
// results the list side showed beside it.
type navPlace struct {
	side paneID // paneLeft or paneRight
	kind tabKind
	// a file's
	path string
	view *vtab          // the file's view (a file may show in both sides): back returns to it while it is one
	buf  *buffer.Buffer // the document st is of; nil (the file let go since): st's numbers, clamped
	st   stamp
	flip bool // the head is before the anchor
	// results beside the file (the list side's tab then), shown again if
	// still a tab and covered since
	beside *mbPane
	// a list's: the results' tab and its list then (nil: the review as
	// code), how many times their entries were set, the code item entered
	// from in place (mbEnterHere; 0 none), the reader's place. Entries
	// replaced since (a lookup or dt show again, same title): back shows
	// the tab as it is, the place in the old entries is gone
	tab     *vtab
	res     *mbPane
	sets    int
	entered view.ItemID
	list    view.Place
	// the list's item with the keys and its selection: what makes two
	// places of a list one (samePlace)
	item    view.ItemID
	itemBuf *buffer.Buffer
	itemSel stamp
	// asked: left by a definition (the click), not by a list merely shown
	// over the file: the results' key line offers back for those
	// (navListBack)
	asked bool
}

// navState is the window's history (UI goroutine).
type navState struct {
	back, fwd []navPlace
	quiet     int // > 0: the place left is recorded already (quietly), or back is moving
	// hostRun: the last place recorded was a host's or agent's Open's, at
	// hostAt of the person's inputs (w.touches): Opens with no input of
	// the person's between are one step (the ruling on agent floods)
	hostRun bool
	hostAt  uint64
	// closed is the file tabs closed, newest last (tab.reopen);
	// reopening, a reopen's read under way, and more, the presses made
	// meanwhile: each waits for the one before, so none supersedes another
	closed     []closedTab
	reopening  *place
	reopenMore int
}

// ---------------------------------------------------------------- reopen the closed tab (tab.reopen)

// closedCap is how many closed tabs reopen remembers.
const closedCap = 20

// closedTab is a file tab as it was closed: its side, its file, its caret
// (offsets, clamped to the text read again: the tab's unsaved edits, if a
// close discarded them, are never part of it).
type closedTab struct {
	side paneID
	path string
	a, b int
}

// noteClosed records t's tab, closed from side p (closeTabNow: every file
// tab's close ends there, a close the prompt discarded too).
func (w *Workspace) noteClosed(p paneID, t *tab, ed *view.Editor) {
	if ed == nil {
		ed = t.ed
	}
	m := ed.Selections().Main()
	w.nav.closed = append(w.nav.closed, closedTab{p, t.path, m.Anchor, m.Head})
	if over := len(w.nav.closed) - closedCap; over > 0 {
		w.nav.closed = append([]closedTab(nil), w.nav.closed[over:]...)
	}
}

// reopenTab opens the newest closed tab again at its caret, read from the
// disk; one open again since is passed over, one deleted since is skipped
// with one line and the next reopened. The tab goes to the side it closed
// from if that side is still there, else the first.
func (w *Workspace) reopenTab(h port.Host) {
	if p := w.nav.reopening; p != nil {
		if !w.ended(p) {
			w.nav.reopenMore++ // key repeat, a press before the read landed
			return
		}
		w.nav.reopening, w.nav.reopenMore = nil, 0 // ended (a tab only, cancelled): the presses waiting go too
	}
	for len(w.nav.closed) > 0 {
		n := len(w.nav.closed)
		c := w.nav.closed[n-1]
		w.nav.closed = w.nav.closed[:n-1]
		if t := w.tabs[c.path]; t != nil && w.fileTab(t) != nil {
			continue // a tab again already
		}
		was := w.tabs[c.path] != nil // held by results: its document stays
		var p *place
		landed := false
		p = w.openThen(h, c.path, func(h port.Host, t *tab, err error) {
			landed = true
			if w.nav.reopening == p {
				w.nav.reopening = nil
			}
			defer w.reopenNext(h)
			if err == nil && !was && !t.doc.OnDisk() {
				if w.fileTab(t) == nil {
					w.letGo(t)
				}
				err = errors.New("file no longer exists on disk")
			}
			if err != nil {
				w.say("%s not reopened: %s", shortPath(c.path), err)
				w.nav.reopenMore++ // skipped: the next one instead
				return
			}
			if c.side == paneRight && !w.twoSides() {
				c.side = paneLeft // its side went: the first
			}
			w.leave() // the place left, before the keys change sides
			w.nav.quiet++
			defer func() { w.nav.quiet-- }()
			w.keysMoved()
			if w.viewIn(t, c.side) == nil {
				if v := w.fileTab(t); v != nil && !was {
					w.carry(v, c.side) // land() placed the new tab on the default side; move it to its closed side
				} else if v == nil { // a new tab in its side, whatever that side shows
					w.addTab(c.side, &vtab{kind: kindFile, file: t, ed: t.ed, order: w.nextOrder()})
				}
			}
			w.kside = c.side
			w.opened(t.path)
			w.showIn(t, c.side)
			w.focusSide(h, c.side)
			text := t.doc.Buf.Snapshot().Text()
			a := text.ClipOffset(max(0, min(c.a, text.Len())), rope.Left)
			b := text.ClipOffset(max(0, min(c.b, text.Len())), rope.Left)
			w.quietly(func() { t.ed.Jump(paneHost{h}, a, b) })
			h.Invalidate()
		})
		if p != nil && !landed && !w.ended(p) {
			w.nav.reopening = p // still reading
		}
		return
	}
	if w.nav.reopenMore == 0 {
		w.say("no closed tab to reopen")
	}
	w.nav.reopenMore = 0
}

// reopenNext is a press made while a reopen read: the next one now.
func (w *Workspace) reopenNext(h port.Host) {
	if w.nav.reopenMore > 0 && w.nav.reopening == nil {
		w.nav.reopenMore--
		w.reopenTab(h)
	}
}

// quietly runs fn, a jump whose place left is recorded already: nothing in
// it records.
func (w *Workspace) quietly(fn func()) {
	w.nav.quiet++
	defer func() { w.nav.quiet-- }()
	fn()
}

// listAt fills p's list part from l.
func (p *navPlace) listAt(l *view.List) {
	p.list = l.Place()
	id, ed := l.Focused()
	p.item = id
	if ed != nil {
		tv, m := ed.TextView(), ed.Selections().Main()
		p.itemBuf, p.itemSel = ed.Doc.Buf, stamp{rev: tv.Rev, a: m.Anchor, b: m.Head}
	}
}

// here is the place the caret is now; false before a file is shown.
func (w *Workspace) here() (navPlace, bool) {
	if w.cur == nil {
		return navPlace{}, false
	}
	side := w.kside // the side with the keys; the comment box's, the side of the role it is over
	if s := w.composerBackSide(); s != noSide {
		side = s
	} // a slot's (find, search, quick open): the side the keys were in, not its role's (the review's search box is over the file's side)
	s := w.sideOf(side)
	if s == nil || s.cur == nil {
		return navPlace{}, false
	}
	v := s.cur
	if v.kind != kindFile && v.kind != kindResults && v.kind != kindReview { // the Keys tab: the file behind it
		if v = w.viewIn(w.cur, side); v == nil {
			return navPlace{}, false
		}
	}
	p := navPlace{side: side, kind: v.kind}
	switch v.kind {
	case kindFile:
		t, ed := v.file, v.ed
		if ed == nil {
			ed = v.file.ed
		}
		tv, m := ed.TextView(), ed.Selections().Main()
		p.path, p.view, p.buf, p.flip = t.path, v, t.doc.Buf, m.Head < m.Anchor
		p.st = stamp{rev: tv.Rev, a: min(m.Anchor, m.Head), b: max(m.Anchor, m.Head)}
		if o := w.sideOf(other(side)); o != nil && o.cur != nil && o.cur.kind == kindResults {
			p.beside = o.cur.res
		}
	case kindResults:
		p.tab, p.res, p.sets = v, v.res, v.res.sets
		if v.res.m.Entered() != "" {
			p.entered = v.res.entered
		}
		p.listAt(v.res.list)
	case kindReview:
		if l := w.listOfTab(v); l != nil {
			p.listAt(l)
		}
	}
	return p, true
}

// hostLeave is leave for a host's or agent's Open: a run of them with no
// key, click or scroll of the person's between records only the first
// place left, the person's, so one back after an agent's run returns there.
func (w *Workspace) hostLeave() {
	if w.nav.quiet > 0 {
		return
	}
	if w.nav.hostRun && w.nav.hostAt == w.touches {
		return
	}
	w.leave()
	w.nav.hostRun, w.nav.hostAt = true, w.touches
}

// leave records the place the caret is leaving; inside quietly, nothing.
func (w *Workspace) leave() {
	if w.nav.quiet > 0 {
		return
	}
	if p, ok := w.here(); ok {
		w.departed(p)
	}
}

// departed records p, a place left (taken when the jump was asked: a
// definition's click).
func (w *Workspace) departed(p navPlace) {
	if w.nav.quiet > 0 || p.kind == kindFile && p.path == "" { // no place: nothing was shown yet
		return
	}
	w.nav.hostRun = false // hostLeave sets it again after a host's Open
	if n := len(w.nav.back); n > 0 && w.samePlace(w.nav.back[n-1], p) {
		w.nav.back[n-1] = p
	} else {
		w.nav.back = append(w.nav.back, p)
	}
	w.nav.fwd = nil // a new jump: forward's places are gone
	if over := len(w.nav.back) - navCap; over > 0 {
		w.nav.back = append([]navPlace(nil), w.nav.back[over:]...)
	}
}

// jumpTo is every ui jump: [a, b) of ed's text selected and shown by the
// one rule of a jump (Editor.Jump), the place left recorded.
func (w *Workspace) jumpTo(h port.Host, ed *view.Editor, a, b int) {
	w.leave()
	ed.Jump(paneHost{h}, a, b)
}

// samePlace reports whether a and b are one place: the same side and tab,
// and there the same selection.
func (w *Workspace) samePlace(a, b navPlace) bool {
	if a.side != b.side || a.kind != b.kind {
		return false
	}
	if a.kind != kindFile {
		return a.tab == b.tab && a.res == b.res && a.sets == b.sets && a.entered == b.entered && a.item == b.item && a.itemBuf == b.itemBuf && sameAt(a.itemBuf, a.itemSel, b.itemSel)
	}
	return a.path == b.path && a.buf == b.buf && a.flip == b.flip && sameAt(a.buf, a.st, b.st)
}

// sameAt reports whether x and y, stamped ranges of buf, are one range now.
func sameAt(buf *buffer.Buffer, x, y stamp) bool {
	if buf == nil || x == y {
		return x == y
	}
	snap := buf.Snapshot()
	x1, x2, ok1 := x.at(snap)
	y1, y2, ok2 := y.at(snap)
	return ok1 && ok2 && x1 == y1 && x2 == y2
}

// tabLive reports whether results tab v is still a tab.
func (w *Workspace) tabLive(v *vtab) bool {
	return v != nil && w.whereIs(v) != paneNone
}

// navLive reports whether back (forward) has a place to go to that may
// still be there.
func (w *Workspace) navLive(forward bool) bool {
	s := w.nav.back
	if forward {
		s = w.nav.fwd
	}
	return slices.ContainsFunc(s, func(p navPlace) bool {
		switch p.kind {
		case kindFile:
			return w.fileOpen(p.path)
		case kindResults:
			return w.tabLive(p.tab)
		}
		return true
	})
}

// navListBack reports whether a results tab's key line offers back: a file
// entered in place, or the newest place is a list's or a definition's
// click (results just shown from the file leave their key line to their
// own keys, R66: save among them).
func (w *Workspace) navListBack() bool {
	if mb := w.listResults(); mb != nil && mb.m.Entered() != "" {
		return true
	}
	n := len(w.nav.back)
	return n > 0 && (w.nav.back[n-1].kind != kindFile || w.nav.back[n-1].asked) && w.navLive(false)
}

// navStep is back (forward: forward): the newest place that is still
// there, the place the caret is now kept for the other way. A place gone
// is skipped and dropped; with none left one line says so, and it
// reports false.
func (w *Workspace) navStep(h port.Host, forward bool) bool {
	from, to := &w.nav.back, &w.nav.fwd
	if forward {
		from, to = to, from
	}
	here, ok := w.here()
	var passed []navPlace // places in files closed since: passed over, kept (reopen brings them back)
	for len(*from) > 0 {
		n := len(*from)
		p := (*from)[n-1]
		*from = (*from)[:n-1]
		if ok && w.samePlace(p, here) {
			continue // the caret is there already
		}
		if p.kind == kindFile && !w.fileOpen(p.path) {
			passed = append(passed, p)
			continue
		}
		if !w.navTo(h, p) {
			continue
		}
		if ok {
			*to = append(*to, here)
		}
		*to = append(*to, passed...) // the other way meets them first, nearest last
		if len(passed) > 0 {
			w.say("%s", w.skippedLine(passed)) // the surprise wins: the files passed over
		} else if line := w.landedLine(p, forward); line != "" {
			w.say("%s", line)
		}
		return true
	}
	for i := len(passed) - 1; i >= 0; i-- { // nothing to land on: they stay where they were
		*from = append(*from, passed[i])
	}
	if mb := w.listResults(); !forward && len(passed) == 0 && w.mbBack(h, mb) { // no history: the file entered in place, as its head's back
		w.say("back to %s", resultsWhere(mb))
		return true
	}
	none := "no earlier place to go back to"
	if forward {
		none = "no later place to go forward to"
	}
	if len(passed) > 0 {
		none += "; " + w.skippedLine(passed)
	}
	w.say("%s", none)
	return false
}

// landedLine says where a step landed, read from p, the place just taken:
// "forward to tour: <title>", "back to results: <name>", "back to the
// review". A file says nothing ("": its tab, crumbs and caret show it, and
// a note would push R82's crumbs out of the header). Names are escaped and
// cut (mbPane.name): a tour title is an agent's text.
func (w *Workspace) landedLine(p navPlace, forward bool) string {
	way := "back to "
	if forward {
		way = "forward to "
	}
	switch p.kind {
	case kindFile:
		return ""
	case kindResults:
		if p.tab != nil && p.tab.res != nil {
			return way + resultsWhere(p.tab.res)
		}
	}
	return way + "the review"
}

// resultsWhere names results r for landedLine: a tour by its title (no
// stop number: List.Restore moves the caret at the next frame, so the stop
// is not known yet, and the rows say "N of M"), others by their tab's name;
// a file entered in place by its name too.
func resultsWhere(r *mbPane) string {
	if e := r.m.Entered(); e != "" {
		return display.SafeLine(shortPath(e)) + " whole, in " + r.name()
	}
	if r.by == byTour {
		return "tour: " + r.name()
	}
	return "results: " + r.name()
}

// fileOpen reports whether path is a file tab now: back and forward never
// read a file from disk (the ruling after rev-keys-nav2); a place in a
// file closed since is passed over, and reopen brings it back.
func (w *Workspace) fileOpen(path string) bool {
	t := w.tabs[path]
	return t != nil && w.fileTab(t) != nil
}

// skippedLine says which closed files a press passed over, and the key
// that reopens them (none under a keymap without one).
func (w *Workspace) skippedLine(passed []navPlace) string {
	var names []string
	for _, p := range passed {
		if n := shortPath(p.path); !slices.Contains(names, n) {
			names = append(names, n)
		}
	}
	line := "skipped " + strings.Join(names, ", ") + ", closed"
	if ks := w.keymap().Keys(CmdTabReopen); len(ks) > 0 {
		it := "it"
		if len(names) > 1 {
			it = "them"
		}
		line += "; " + KeyString(ks[0]) + " reopens " + it
	}
	return line
}

// navTo shows p by the one rule of a jump; false if it is gone (its
// results closed, or a file no longer a tab).
func (w *Workspace) navTo(h port.Host, p navPlace) bool {
	w.nav.quiet++
	defer func() { w.nav.quiet-- }()
	if p.kind != kindFile {
		var v *vtab
		var l *view.List
		exact := true
		switch {
		case p.kind == kindResults && w.tabLive(p.tab):
			v, l = p.tab, p.tab.res.list
			exact = p.tab.res == p.res && p.res.sets == p.sets
		case p.kind == kindReview:
			v = w.reviewTab()
			l = w.listOfTab(v)
		}
		at := w.whereIs(v)
		if v == nil || at == paneNone {
			return false
		}
		w.jumpLands(h)
		w.keysMoved()
		w.setCur(at, v)
		if v.kind == kindResults {
			v.res.m.Rebuild() // what landed while it was not shown
		}
		if r := p.res; r != nil && exact {
			switch {
			case p.entered == 0 && r.m.Entered() != "":
				r.m.Back()
				r.back = nil
			case p.entered != 0 && r.m.Entered() == "":
				if _, ok := r.m.Enter(p.entered); !ok {
					return false // the excerpt entered from is gone
				}
				r.entered = p.entered
			}
		}
		if l != nil && exact {
			l.Restore(p.list)
		}
		w.focusSide(h, at)
		h.Invalidate()
		return true
	}
	if v := w.resultsTab(p.beside); v != nil {
		if at := w.whereIs(v); w.sides[at].cur != v { // covered since: shown again, not reopened
			w.setCur(at, v)
			p.beside.m.Rebuild()
		}
	}
	t := w.tabs[p.path]
	if t == nil || w.fileTab(t) == nil {
		return false
	}
	w.navFile(h, t, p)
	return true
}

// navFile shows p's file and selection in the file side.
func (w *Workspace) navFile(h port.Host, t *tab, p navPlace) {
	w.nav.quiet++
	defer func() { w.nav.quiet-- }()
	w.jumpLands(h)
	if at := w.whereIs(p.view); at != paneNone && p.view.file == t {
		w.keysMoved()
		w.kside = at // that view, with the keys
		w.showIn(t, at)
		w.focusSide(h, at)
	} else {
		w.show(t) // the view went: the file, where it is
		w.setFocus(h, paneLeft)
	}
	snap := t.doc.Buf.Snapshot()
	st := p.st
	a, b, ok := 0, 0, false
	if t.doc.Buf == p.buf {
		a, b, ok = st.at(snap)
	}
	if !ok { // read again since, or not placeable: the offsets, within the text
		text := snap.Text()
		a = text.ClipOffset(max(0, min(p.st.a, text.Len())), rope.Left)
		b = max(a, text.ClipOffset(max(0, min(p.st.b, text.Len())), rope.Right))
	}
	if p.flip {
		a, b = b, a
	}
	if sel, err := selection.New(0, selection.Range{Anchor: a, Head: b}); err == nil {
		t.ed.SelectFrom(paneHost{h}, sel, true) // the jump rule, its direction kept
	} else {
		t.ed.Jump(paneHost{h}, a, b)
	}
	h.Invalidate()
}

// navSweep drops the places of results no longer a tab (their list places
// hold documents) and the results beside a file that are gone.
func (w *Workspace) navSweep() {
	for _, s := range []*[]navPlace{&w.nav.back, &w.nav.fwd} {
		*s = slices.DeleteFunc(*s, func(p navPlace) bool { return p.kind == kindResults && !w.tabLive(p.tab) })
		for i := range *s {
			p := &(*s)[i]
			if p.beside != nil && w.resultsTab(p.beside) == nil {
				p.beside = nil
			}
			if p.tab != nil && p.res != nil && p.tab.res != p.res { // entries replaced by a list of their own: let go of the old
				p.res, p.list, p.itemBuf = nil, view.Place{}, nil
			}
		}
	}
}

// navReleased lets go of buf, a closed file's: its places keep their
// offsets as they are now, as numbers (the file read again clamps them).
func (w *Workspace) navReleased(buf *buffer.Buffer) {
	snap := buf.Snapshot()
	for _, s := range [][]navPlace{w.nav.back, w.nav.fwd} {
		for i := range s {
			p := &s[i]
			if p.buf == buf {
				if a, b, ok := p.st.at(snap); ok {
					p.st.a, p.st.b = a, b
				}
				p.buf, p.view = nil, nil // the view's tab and editor go with the file
			}
			if p.itemBuf == buf {
				p.itemBuf = nil
			}
		}
	}
}
