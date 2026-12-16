package ui

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strconv"
	"strings"

	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/selection"
	"github.com/somefunprojects/kaagaz/ui/mbuf"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// ---------------------------------------------------------------- results: a multibuffer as a tab
//
// A plain multibuffer (note 06 plan, step 2): excerpts of several files in
// one scroll, each a windowed editor on the file's own document, shown as
// a results tab of the list side (R47.2: a second view to the side; tabs.go)
// until that tab is closed. A search, a lookup with several answers and a
// Show each open one, titled by what was asked; asking the same again
// shows and refreshes that tab. Typing in an excerpt edits the file.
// Undo is the view's (R51, R52): cmd-Z undoes the person's latest edit among
// the multibuffer's files; one out of sight is gone to first (an excerpt
// grown a little, or the file entered in place) and highlighted, and a
// second press undoes it. Double-click an excerpt's head (or mb.enterFile)
// shows its file in its file tab at the same position; back (cmd-alt-left)
// returns to the results tab. Comments work in an excerpt as in the file's
// tab (step 5, mbcomments.go). The reader grows, shrinks, zooms and folds
// an excerpt from its head's cells or by key (step 6).

// mbPane is one results tab's multibuffer.
type mbPane struct {
	m     *mbuf.MB
	list  *view.List
	bufs  *wsBuffers
	title string      // what was asked (the search's text, the name looked up): the tab's name
	by    string      // who asked (byOpen, bySearch, byLookup, byShow+program): with title, the tab's identity
	n     int         // excerpts
	xs    []mbExcerpt // as opened
	// back: where the reader was in the multibuffer when undo entered a
	// file in place (view.List.EnterFile), to go back to (mbBack); nil
	// when none is
	back *view.Place
	// entered is the code item a file was entered from in place, for
	// forward to enter it again; sets, how many times the entries were
	// set: a place in older ones is gone (nav.go)
	entered view.ItemID
	sets    int
	// target is where the caret starts (R59): the first excerpt, decided
	// at open from the entries, before any read lands. Until its rows
	// land the caret is in the first excerpt that has (KeepCaret); when
	// they land it goes there once, unless the person acted since open
	// (any input: w.touches moved past touches). Then 0: nothing but the
	// person moves the caret, whatever order the files are read in.
	target  view.ItemID
	touches uint64
	// aim is the head the caret is on, after its excerpt folded away or a
	// click on the head (results.go), where the fold keys act; 0 once the
	// caret is in an excerpt again or anything is pressed.
	aim view.ItemID
	// from is the side a lookup or the search box was asked from (job E),
	// asked whether one was (not dt show nor OpenMultibuffer): entering a
	// file from these results opens it there and esc gives the keys back
	// there (readerSide). Kept from the ask to the tab's close; noSide
	// once that side went (roles).
	from  paneID
	asked bool
	// stops: a tour's (tour.go), each stop as the keys of its sentence's
	// row, its file's head and its excerpt, in order; nil for other
	// results. The tour's state (design 22 §3), set with the entries, gone
	// with the tab: with each stop the one hash of its lines (tourMarks).
	stops []tourStop
	// old: an old version's (oldversion.go), nil for other results
	old      *oldText
	searched map[string]filestore.Hash // a search's: each held file's disk hash as its excerpts were made
}

// resultsSide is where a new results tab goes that no one asked from code
// (dt show, OpenMultibuffer: job D's place): the list role's side, else a
// side with the review or results, else a second side. A lookup's and the
// search box's go to the other side from the asker's (openResultsFrom).
func (w *Workspace) resultsSide() paneID {
	if ls := w.listSide(); ls != noSide {
		return ls
	}
	for _, v := range []*vtab{w.reviewTab(), w.lastResults()} {
		if v != nil {
			return w.whereIs(v)
		}
	}
	return w.newSide()
}

// readerSide is the side p's lookup was asked from, if it is still there;
// else the side that is not p's, else the one side.
func (w *Workspace) readerSide(p *mbPane) paneID {
	switch {
	case p.from == paneLeft || p.from == paneRight && w.twoSides():
		return p.from
	case w.twoSides():
		if at := w.whereIs(w.resultsTab(p)); at != paneNone {
			return other(at)
		}
	}
	return paneLeft
}

// name is what the results' tab says.
func (p *mbPane) name() string {
	t := p.title
	if len(t) > 40 {
		t = t[:cutAt(t, 40)] + "…"
	}
	return display.SafeLine(t)
}

// resultsTitle is the title of results asked with no words of their own:
// OpenMultibuffer, or a Show with no Title. They are one tab, replaced by
// the next such ask (R62).
const resultsTitle = "Results"

// OpenMultibuffer shows excerpts of files in one scroll, as the results
// tab titled "Results", and gives it the keys. Each spec is PATH:L1-L2
// (lines from 1, inclusive; several ranges joined by commas are one
// excerpt, and PATH alone is the whole file). A second call replaces the
// entries: an excerpt named the same keeps its item, caret and place.
func (w *Workspace) OpenMultibuffer(h port.Host, specs []string) error {
	xs := make([]mbExcerpt, 0, len(specs))
	for _, s := range specs {
		p, ranges, err := parseSpec(s)
		if err != nil {
			return err
		}
		xs = append(xs, mbExcerpt{spec: s, path: p, ranges: ranges})
	}
	return w.openResults(h, byOpen, resultsTitle, xs, false)
}

// Who asks for results: with the title, what makes two asks one tab (a
// search for "Helper" and a lookup of Helper are two).
const (
	byOpen   = "open"   // OpenMultibuffer
	byLookup = "lookup" // a definition with several answers
	byShow   = "show:"  // Control.Show, then the asking program's name (the search box's: "search")
)

// mbExcerpt is one excerpt asked for: the file, its lines, and the spec
// that named it (its items' key).
type mbExcerpt struct {
	spec   string
	path   string
	ranges []mbuf.Lines
	hit    bool                                             // a lookup's hit (wire.ShowRequest.Hits): grouped (hitEntries)
	gen    bool                                             // hit: its file has Go's generated header (classHits)
	text   bool                                             // hit: every hit on its line is in a comment or a string (classHits)
	check  func(doc *view.Document, copied [32]byte) string // mbuf.Code.Check (definitions)
}

// openResults shows xs as the results tab titled title, asked by by, and
// gives it the keys: a new tab at the end of the list side, or the one of
// that title asked the same way,
// whose entries xs replace (OpenMultibuffer's rule; fresh: in a multibuffer
// of their own, no earlier list's binds or folds). Excerpts already read:
// a spec, or a checked reference from the control channel (control.go,
// "several references"). An error opens nothing.
func (w *Workspace) openResults(h port.Host, by, title string, xs []mbExcerpt, fresh bool) error {
	return w.openResultsFrom(h, by, title, xs, fresh, false)
}

// readerNow is the side the person reads as an answer lands (the
// manager's ruling, round 1): the side with the keys then, not when asked
// (a click elsewhere while a lookup is pending moves it); via, the results
// tab shown there if the keys are in one (asked in results: they join it).
func (w *Workspace) readerNow() (side paneID, via *mbPane) {
	side = w.kside
	if v := w.sides[side].cur; v != nil && v.kind == kindResults {
		via = v.res
	}
	return side, via
}

// openResultsFrom is openResults asked from code (job E) if asked (a
// lookup's, the search box's), else a program's (job D's place). Asked,
// the tab goes to the side other than the reader's (readerNow; made if
// none: right or below by the room, newSide), joining the results there;
// the same question again shows its tab where it is unless that is the
// reader's side: it moves to the other (same tab), so the side read never
// changes. Asked in a results tab, they join it in its side (the code
// beside them stays), asked from where it was. Every ask records its
// reader's side on the tab (mbPane.from). The keys go to the results' side.
func (w *Workspace) openResultsFrom(h port.Host, by, title string, xs []mbExcerpt, fresh, asked bool) error {
	es, n, err := mbEntries(xs, w.rel)
	if err != nil {
		return err
	}
	w.openEntries(h, by, title, xs, es, n, fresh, asked)
	return nil
}

// openEntries is openResultsFrom with the entries made (es, n excerpts of
// xs): a tour's (tour.go) are its own. It returns the results shown.
func (w *Workspace) openEntries(h port.Host, by, title string, xs []mbExcerpt, es []mbuf.Entry, n int, fresh, asked bool) *mbPane {
	if !w.rv.oldQuiet {
		w.leave() // results shown (a search's, several references): back is where the caret was
	}
	var v *vtab
	for _, p := range w.results() {
		if p.title == title && p.by == by {
			v = w.resultsTab(p)
		}
	}
	from := paneNone
	var via *mbPane // asked in results: the new ones join them, asked from where those were
	if by == byOrder || by == byOld {
		// The Order list and an old version always sit beside the review,
		// however opened, so clicking a stop (toReview) never covers the list.
		if rv := w.reviewTab(); rv != nil {
			from = w.whereIs(rv)
		} else if w.reviewAt == paneLeft {
			from = paneLeft
		} else {
			from = paneRight
		}
	} else if asked {
		from, via = w.readerNow()
	}
	made := !w.twoSides()
	to := paneNone // asked: where the results go (ruling (b): whatever path asked, never the side read)
	switch {
	case via != nil:
		to = from // results stay together, the code read beside them
	case from != paneNone:
		to = other(from)
	}
	if v != nil && to != paneNone && w.whereIs(v) != to {
		v = w.carry(v, to) // elsewhere (the side read among them): shown where it goes, as it is
	}
	switch {
	case v == nil:
		v = &vtab{kind: kindResults, res: w.newResults(by, title), order: w.nextOrder()}
		switch {
		case to == paneNone:
			to = w.resultsSide()
		case to == paneRight:
			to = w.newSide()
		}
		w.addTab(to, v)
	case fresh:
		old := v.res
		if w.comp != nil && w.comp.mbItem != 0 && w.comp.mb == old {
			w.parkComposer(h) // its item is old's
		}
		v.res = w.newResults(by, title)
		v.res.from, v.res.asked = old.from, old.asked
		if via == old {
			via = v.res
		}
		defer old.close() // after the new one holds the files: none closes in between
		w.setCur(w.whereIs(v), v)
	}
	switch {
	case via != nil && via != v.res:
		v.res.from, v.res.asked = via.from, via.asked
		if via.asked {
			v.res.from = w.readerSide(via)
		}
	case via == nil && from != paneNone:
		v.res.from, v.res.asked = from, true // the latest asker's side
	}
	p := v.res
	if s := w.whereIs(v); w.sides[s].cur != v {
		w.setCur(s, v)
	}
	if made && w.twoSides() {
		w.forgetPainted(true) // laid out anew: what was seen must be painted again (R84)
	}
	w.fill(p, xs, es, n)
	w.navSweep() // places in a list replaced let go of it
	if w.rv.oldQuiet {
		return p // placed beside the review; the keys stay where they are (oldFollowStep)
	}
	held := w.isHeldOff() || p.list.OffText && p.list.Refused
	w.focusSide(h, w.whereIs(v)) // the results' side, whatever the roles
	if held || w.isHeldOff() {   // a box was left by it or before: the keys stay off the code
		if w.isHeldOff() {
			w.moveFocus(h, w.whereIs(v))
		}
		p.target = 0
		p.list.OffText, p.list.Refused = true, true
	}
	return p
}

// newResults makes the multibuffer of a results tab titled title.
func (w *Workspace) newResults(by, title string) *mbPane {
	p := &mbPane{title: title, by: by}
	p.bufs = w.newBuffers(func() {
		if w.resultsTab(p) != nil { // shown or not: switched to, it is as its files are
			p.m.Rebuild()
			p.tourMarks()    // a tour's stop read now: its hash is of this text (hand-over)
			w.searchMoved(p) // a search's file read now: its disk hash
			w.wakeUp()
		}
	})
	p.m = mbuf.New(p.bufs)
	p.m.Say = func(note string) { w.say("%s", note); w.wakeUp() }
	p.m.Edges = true // the expand control's counts: expanding where the reader reads (FASTLANE 2)
	l := view.NewList(p.m, w.th.Code)
	l.SetTheme(w.th)
	l.ShareUndo(&w.undo)
	l.Wrap = true
	l.Syntax = w.syntax
	l.TabMarks = &w.cfg.TabMarks
	l.Keys = w.fileKeys
	l.KeepCaret = true                                                                      // given the keys, it has a caret (focus and caret are one decision)
	l.ViewUndo = true                                                                       // cmd-Z is the view's: the latest edit among its files (R51, R52, R110)
	l.EnterFile = func(h port.Host, id view.ItemID) bool { return w.mbEnterHere(h, p, id) } // undo's: in place
	l.Say = func(note string) { w.say("%s", note); w.wakeUp() }
	l.OnAction = func(h port.Host, id view.ItemID, action string) { w.mbActionOn(h, p, id, action) }
	l.OnPathClick = func(h port.Host, id view.ItemID, _ bool) { w.mbOpenHead(h, p, id) }
	l.OnLineNumDouble = func(h port.Host, id view.ItemID, ed *view.Editor, line int) bool {
		return w.mbOpenLine(h, p, id, ed, line)
	}
	l.OnExpand = func(h port.Host, id view.ItemID, above bool) { p.m.ExpandEdge(id, above) } // what its hint counts, never a neighbour's lines (mbuf, piece 9)
	l.OnHeadDouble = func(h port.Host, id view.ItemID) bool { return w.mbEnter(h, p, id) }
	l.OnHeadPress = func(h port.Host, id view.ItemID) bool { return w.mbHeadPress(h, p, id, false) }
	l.OnFocus = func() { p.setAim(0) }

	w.mbComments(p, l)
	if fn := w.wake.Load(); fn != nil {
		l.SetWake(*fn)
	}
	p.list = l
	return p
}

// fill sets xs (es, n of them) as p's entries, the caret placed by R59.
func (w *Workspace) fill(p *mbPane, xs []mbExcerpt, es []mbuf.Entry, n int) {
	if p.m.Back() { // a list asked for now is not left behind an entered file
		p.back = nil
	}
	// where the caret is now, as its excerpt (before Set: an excerpt
	// dropped by Set has no entry after)
	cur, _ := p.list.Focused()
	cur, _ = p.m.CodeOf(cur)
	pending := p.target != 0 && w.touches == p.touches // placed at open, not yet
	p.n, p.xs = n, xs
	p.bufs.retry() // opening again is the retry of a failed read
	p.m.Set(es)
	p.sets++
	if p.by == byShow+"search" {
		p.searched = map[string]filestore.Hash{} // asked again: its files as they are now
	}
	w.searchMoved(p)
	// R59: the caret's place is decided once per list. Opened again after
	// the caret was placed (or the person acted), it stays where it is
	// while its excerpt is still shown; otherwise (its excerpt gone, or
	// not placed yet) the new first excerpt is the target, decided now,
	// before any read lands, so the order the files land in decides
	// nothing and an old target never takes the caret.
	kept := func(id view.ItemID) bool {
		for _, e := range es {
			if got, _ := p.m.ID(e.Key); e.Code != nil && id != 0 && got == id {
				return true
			}
		}
		return false
	}
	switch {
	case !pending && kept(cur):
		p.target = 0
	default:
		p.target = 0
		for _, e := range es {
			if e.Code != nil {
				p.target, _ = p.m.ID(e.Key)
				p.touches = w.touches
				break
			}
		}
	}
}

// CloseMultibuffer closes the results tab shown, as its × does.
func (w *Workspace) CloseMultibuffer(h port.Host) {
	if s := w.sideOf(w.listSide()); s != nil && s.cur.kind == kindResults {
		v := s.cur
		w.closeResults(h, v, false)
	}
	w.syncFocus(h)
}

// closeResults closes the results tab v (cmd-W, its ×), unless it shows
// the only view of unsaved text: then the close modal asks, and it closes
// once that text is clean (R95). discard (the prompt's Discard all, every
// file it alone shows named at the revision the person saw) drops those
// files' text first, before anything moves (dropText), and no other's: a
// file the comment box shows was not named, and stays shown as a tab
// (sweep). The side shows the neighbour; a refusal's hold goes with the
// keys there (R84).
func (w *Workspace) closeResults(h port.Host, v *vtab, discard bool) {
	p := v.res
	if w.modal != nil {
		return // the close modal is up: it is answered first
	}
	if names := w.onlyHere(p); len(names) > 0 {
		if !discard {
			w.askTabClose(h, names, func(h port.Host, drops []Drop) {
				if v := w.resultsTab(p); v != nil {
					// Discard all: it closes now, without that text, unless a
					// file it alone shows turned unsaved since (the prompt asks)
					w.closeResults(h, v, w.allDropped(w.onlyHere(p), drops))
				}
			})
			return
		}
		for _, n := range names {
			t := w.tabs[n]
			dropText(t, t.holds > 1) // p holds it: another hold is a hidden holder's
		}
	}
	if w.comp != nil && w.comp.mbItem != 0 && w.comp.mb == p {
		w.parkComposer(h) // its item is p's
	}
	s := w.whereIs(v)
	w.dropTab(s, v)
	defer w.navSweep() // its places are gone: what they hold is let go
	if l := w.listOf(s); l != nil {
		l.OffText, l.Refused = l.OffText || p.list.OffText, l.Refused || p.list.Refused
	}
	p.close()
	w.syncFocus(h)
	h.Invalidate()
}

// onlyHere is the files with unsaved text that the results p alone shows:
// no file tab, no other list, no comment box. Closing p would leave them
// in no view.
func (w *Workspace) onlyHere(p *mbPane) []string {
	if v := w.resultsTab(p); v != nil {
		return w.onlyIn(v)
	}
	return nil
}

// close lets go of p.
func (p *mbPane) close() {
	p.list.Close()
	p.m.Close()
	if p.old != nil {
		p.old.doc.Close()
	}
}

// Multibuffer is the multibuffer shown, or nil; its List is MultibufferList.
func (w *Workspace) Multibuffer() *mbuf.MB {
	if mb := w.listResults(); mb != nil {
		return mb.m
	}
	return nil
}

// MultibufferList is the view of the multibuffer shown, or nil.
func (w *Workspace) MultibufferList() *view.List {
	if mb := w.listResults(); mb != nil {
		return mb.list
	}
	return nil
}

// mbEntries makes the entries of specs: per spec a file head and an
// excerpt, named by the spec and how many times it came before (a second
// call with the same specs names the same items). Each path is the
// workspace's name of the file (name), decided here once: "./a.go" is
// a.go in the head and in the excerpt.
func mbEntries(xs []mbExcerpt, name func(string) (string, error)) ([]mbuf.Entry, int, error) {
	if len(xs) > 0 && xs[0].hit {
		es, err := hitEntries(xs, name)
		return es, len(xs), err
	}
	var es []mbuf.Entry
	seen := map[string]int{}
	for _, x := range xs {
		s, ranges := x.spec, x.ranges
		p, err := name(x.path)
		if err != nil {
			return nil, 0, err
		}
		key := s + "#" + strconv.Itoa(seen[s])
		seen[s]++
		if x.check != nil { // whose lines is part of the identity: never bound or kept as the disk's
			key += "|counted"
		}
		dir, base := path.Split(p)
		var parts []string
		for _, r := range ranges {
			parts = append(parts, fmt.Sprintf("%d-%d", r.First, r.Last))
		}
		place := "lines " + strings.Join(parts, ", ")
		var cells []view.HeadCell
		// a file's name is untrusted text (a cloned tree, an agent's
		// file): escaped for the head the person reads
		if dir != "" {
			cells = append(cells, view.HeadCell{Role: view.CellDir, Text: display.SafeLine(dir), Action: mbuf.ActOpenPath})
		}
		cells = append(cells, view.HeadCell{Role: view.CellPath, Text: display.SafeLine(base), Action: mbuf.ActOpenPath}, view.HeadCell{Role: view.CellPlace, Text: place})
		es = append(es,
			mbuf.Entry{Key: "head|" + key, Head: &view.HeadRow{Kind: view.HeadFile, Cells: cells}, Of: "code|" + key},
			mbuf.Entry{Key: "code|" + key, Code: &mbuf.Code{Path: p, Ranges: ranges, Check: x.check}})
	}
	if len(es) == 0 {
		return nil, 0, fmt.Errorf("no excerpts: give PATH:L1-L2")
	}
	return es, len(xs), nil
}

// parseSpec reads PATH[:L1-L2[,L3-L4...]].
func parseSpec(s string) (string, []mbuf.Lines, error) {
	p, rs, ok := strings.Cut(s, ":")
	if p == "" || !ok {
		return "", nil, fmt.Errorf("bad excerpt %q: want PATH:L1-L2", s)
	}
	var out []mbuf.Lines
	for _, r := range strings.Split(rs, ",") {
		a, b, two := strings.Cut(r, "-")
		first, err1 := strconv.Atoi(a)
		last, err2 := first, error(nil)
		if two {
			last, err2 = strconv.Atoi(b)
		}
		if err1 != nil || err2 != nil || first < 1 || last < first {
			return "", nil, fmt.Errorf("bad lines %q in %q: want L1-L2, from 1", r, s)
		}
		out = append(out, mbuf.Lines{First: first, Last: last})
	}
	return p, out, nil
}

// mbAction is a press on a header cell of the multibuffer: an excerpt's
// expand, shrink, zoom and fold (the row pressed stays where it is), or
// Open on a read-only copy, which opens the file.
func (w *Workspace) mbAction(h port.Host, id view.ItemID, action string) {
	w.mbActionOn(h, w.listResults(), id, action)
}

func (w *Workspace) mbActionOn(h port.Host, mb *mbPane, id view.ItemID, action string) {
	if mb != nil && mb.by == byOrder && w.orderAction(h, mb, action) {
		return
	}
	if mb != nil && action == mbuf.ActOpenPath {
		w.mbOpenHead(h, mb, id)
		return
	}
	if mb != nil && action == mbuf.ActBack {
		if mb.m.Entered() != "" {
			w.leave() // the head's back is a jump too: forward enters again
		}
		w.mbBack(h, mb)
		return
	}
	if mb != nil && strings.HasPrefix(action, mbuf.ActFold) {
		if id, ok := mb.m.ID(strings.TrimPrefix(action, mbuf.ActFold)); ok {
			w.mbHeadPress(h, mb, id, true)
		}
		h.Invalidate()
		return
	}
	if mb != nil && strings.HasPrefix(action, "mbuf.") && !strings.HasPrefix(action, mbuf.ActOpen) {
		if code, below, ok := mb.m.Grows(action); ok {
			mb.list.HoldLine(code, below) // the lines read stay put, not the control pressed (FASTLANE 2)
		} else {
			mb.list.Hold()
		}
		mb.m.Action(action)
		h.Invalidate()
		return
	}
	if p, ok := strings.CutPrefix(action, mbuf.ActOpen); ok {
		res, was := mb, w.isFileTab(p)
		w.openThen(h, p, func(h port.Host, t *tab, err error) {
			if err != nil {
				w.say("%v", err)
				return
			}
			w.showEntered(h, res, t, was)
		})
	}
}

// showFrom shows t entered from results p, with the keys: asked from
// code (job E), in the side asked from (readerSide), a second view made
// there if t is a tab in the other side only; else where a file shows.
func (w *Workspace) showFrom(h port.Host, p *mbPane, t *tab) {
	if p == nil || !p.asked {
		w.show(t)
		w.setFocus(h, paneLeft)
		return
	}
	r := w.readerSide(p)
	if o := w.fileTab(t); o != nil && w.viewIn(t, r) == nil {
		w.secondView(t, o, r)
	}
	w.showIn(t, r)
	w.focusSide(h, r)
}

// isFileTab reports whether the file named is a file tab now (before an
// open: besideTour moves a tab only the open made).
func (w *Workspace) isFileTab(name string) bool {
	if n, err := w.rel(name); err == nil {
		name = n
	}
	t := w.tabs[name]
	return t != nil && w.fileTab(t) != nil
}

// showEntered shows t, opened from results p: every way into a file from
// results (mbEnter: its key and a head's double-click; a head's Open
// button). From a tour in LayoutSplit, beside the tour (besideTour); else
// as results enter (showFrom). LayoutFile shows one side at a time, so
// beside would hide the tour as surely as covering it: in place there,
// and back returns.
func (w *Workspace) showEntered(h port.Host, p *mbPane, t *tab, was bool) {
	w.opened(t.path)
	if v := w.resultsTab(p); v != nil && p.by == byTour && w.cfg.Layout != LayoutFile && w.whereIs(v) != paneNone {
		w.besideTour(h, v, t, was)
		return
	}
	w.showFrom(h, p, t)
}

// besideTour shows t, entered from tour tab v, in the side v is not in
// (the second made if there is none), with the keys: the tour stays shown
// in its side, at its place (ruling 2026-11-29). A view of t in the tour's
// side moves over if mbEnter made it (was: t was no tab before), else t
// gets a second view there.
func (w *Workspace) besideTour(h port.Host, v *vtab, t *tab, was bool) {
	at := w.whereIs(v)
	r := other(at)
	split := !w.twoSides()
	if r == paneRight {
		r = w.newSide()
	}
	if w.capture != paneNone {
		w.endPress() // a head's double-click: the tour's press ends as the keys leave it
	}
	if w.viewIn(t, r) == nil {
		if o := w.viewIn(t, at); o != nil {
			if was {
				w.secondView(t, o, r)
			} else {
				w.carry(o, r)
			}
		}
	}
	w.showIn(t, r)
	if w.sides[at].cur != v {
		w.setCur(at, v)
	}
	w.focusSide(h, r)
	if split {
		w.forgetPainted(true) // laid out anew, as every split (R84)
	}
	h.Invalidate()
}

// mbEnter shows the file of excerpt id (a code item, or the head row of
// one; 0: the excerpt with the caret) in its file tab, made one if it is
// not, with the caret at the same offsets and the keys; from a tour in
// LayoutSplit, in the side the tour is not in (showEntered). Back
// (cmd-alt-left) returns to the results tab as it was. It reports whether
// there was an excerpt to enter.
func (w *Workspace) mbEnter(h port.Host, p *mbPane, id view.ItemID) bool {
	return w.mbEnterAt(h, p, id, false)
}

// mbOpenHead is a single primary click on a results file header's path: opens
// the file as a tab at its first excerpt/hit (even if folded or multi-hit),
// or reports deleted on the status line if the file is gone from disk.
func (w *Workspace) mbOpenHead(h port.Host, p *mbPane, id view.ItemID) {
	v := w.resultsTab(p)
	if p == nil || v == nil {
		return
	}
	w.jumped = true // a double-click on the path never opens twice
	if ent := p.m.Entered(); ent != "" {
		from, _ := w.here()
		was := w.isFileTab(ent)
		w.openExistingThen(h, ent, func(h port.Host, t *tab, err error) {
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					w.say("%s is deleted", display.SafeLine(ent))
					return
				}
				w.say("%v", err)
				return
			}
			w.departed(from)
			w.nav.quiet++
			defer func() { w.nav.quiet-- }()
			w.showEntered(h, p, t, was)
			w.say("%s in its tab · %s goes back", shortPath(t.path), w.keyName(CmdNavBack))
		})
		return
	}
	w.mbEnterAt(h, p, id, true)
}

// mbOpenLine is a plain primary double-click on a results excerpt's line
// number: opens the file as a tab at that 0-based line.
func (w *Workspace) mbOpenLine(h port.Host, p *mbPane, id view.ItemID, ed *view.Editor, line int) bool {
	v := w.resultsTab(p)
	if p == nil || v == nil {
		return false
	}
	path := p.m.PathOf(id)
	if path == "" {
		if tp, _, ok := p.m.TargetOf(id); ok {
			path = tp
		}
	}
	if path == "" {
		return false
	}
	w.jumped = true
	from, _ := w.here()
	was := w.isFileTab(path)
	w.openExistingThen(h, path, func(h port.Host, t *tab, err error) {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				w.say("%s is deleted", display.SafeLine(path))
				return
			}
			w.say("%v", err)
			return
		}
		w.departed(from)
		w.nav.quiet++
		defer func() { w.nav.quiet-- }()
		w.showEntered(h, p, t, was)
		off := lineStartClamped(t.doc.Buf.Snapshot().Text(), line)
		t.ed.Jump(paneHost{h}, off, off)
		w.say("%s in its tab · %s goes back", shortPath(t.path), w.keyName(CmdNavBack))
	})
	h.Invalidate()
	return true
}

func (w *Workspace) mbEnterAt(h port.Host, p *mbPane, id view.ItemID, atFirst bool) bool {
	v := w.resultsTab(p)
	if p == nil || v == nil || p.m.Entered() != "" {
		return false
	}
	code := w.mbCode(p, id)
	if code == 0 {
		return false
	}
	openFn := func(h port.Host, path string, fn func(port.Host, *tab, error)) {
		if atFirst {
			w.openExistingThen(h, path, fn)
		} else {
			w.openThen(h, path, fn)
		}
	}
	// where it goes: the caret, if it is in this result (its selections,
	// their direction kept) and atFirst is false; else the result's first
	// focus (never line 1 by default). A copy's offsets are carried into the
	// tab's text, which may have moved since the copy was read.
	doc, at, ok := p.m.Place(code)
	if !ok {
		// Still loading, or failed/deleted: open by entry path and first line.
		path, line1, has := p.m.TargetOf(code)
		if !has || path == "" {
			return false
		}
		from, _ := w.here()
		was := w.isFileTab(path)
		openFn(h, path, func(h port.Host, t *tab, err error) {
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					w.say("%s is deleted", display.SafeLine(path))
					return
				}
				w.say("%v", err)
				return
			}
			w.departed(from)
			w.nav.quiet++
			defer func() { w.nav.quiet-- }()
			w.showEntered(h, p, t, was)
			off := lineStartClamped(t.doc.Buf.Snapshot().Text(), max(0, line1-1))
			t.ed.Jump(paneHost{h}, off, off)
			w.say("%s in its tab · %s goes back", shortPath(t.path), w.keyName(CmdNavBack))
		})
		h.Invalidate()
		return true
	}
	var sel *selection.Set
	if !atFirst {
		if fid, ed := p.list.Focused(); fid == code && ed != nil && ed.Doc == doc {
			s := ed.Selections()
			sel = &s
		}
	}
	shown := doc.Buf.Snapshot() // a copy's document may be closed by the time the file is open
	path := p.m.PathOf(code)
	from, _ := w.here() // the results, for back
	was := w.isFileTab(path)
	openFn(h, path, func(h port.Host, t *tab, err error) {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				w.say("%s is deleted", display.SafeLine(path))
				return
			}
			w.say("%v", err)
			return
		}
		w.departed(from)
		w.nav.quiet++ // recorded: the show and the place are one
		defer func() { w.nav.quiet-- }()
		w.showEntered(h, p, t, was)
		switch {
		case sel != nil && t.doc == doc: // the excerpt's document: its offsets are the tab's
			t.ed.SelectFrom(h, *sel, true) // its direction kept; shown by the one rule of a jump
		case t.doc == doc:
			t.ed.Jump(h, at, at)
		default: // a copy: the same text, or carried into the tab's
			from := at
			if sel != nil {
				from = sel.Main().Head // the caret in the copy
			}
			was, now := shown.Text().String(), t.doc.Buf.Snapshot().Text().String()
			a := mbuf.Carry(was, now, from)
			t.ed.Jump(h, a, a)
		}
		w.say("%s in its tab · %s goes back", shortPath(t.path), w.keyName(CmdNavBack))
	})
	h.Invalidate()
	return true
}

// mbCode is the code item of excerpt id (a code item or its head; 0: the
// excerpt with the caret, or the aimed folded head for keyboard parity), 0
// for none.
func (w *Workspace) mbCode(p *mbPane, id view.ItemID) view.ItemID {
	from := id
	if from == 0 {
		if p.aim != 0 {
			from = p.aim
		} else {
			from, _ = p.list.Focused()
		}
	}
	if c, ok := p.m.FirstCodeOf(from); ok {
		return c
	}
	return from
}

// mbEnterHere is undo's way to a change no excerpt can show (view.List
// EnterFile): the file whole in the results' place, at the same position
// (R51(4), R52); mbBack (the head's "back", cmd-alt-left) returns.
func (w *Workspace) mbEnterHere(h port.Host, p *mbPane, id view.ItemID) bool {
	if p == nil || p.m.Entered() != "" {
		return false
	}
	code := w.mbCode(p, id)
	if code == 0 {
		return false
	}
	place := p.list.Place()
	w.leave() // the excerpts, for back
	fid, ok := p.m.Enter(code)
	if !ok {
		return false
	}
	p.back, p.entered = &place, code
	p.list.Carry(code, fid)
	w.setFocus(h, paneRight)
	w.say("%s whole · %s goes back", shortPath(p.m.Entered()), w.keyName(CmdNavBack))
	h.Invalidate()
	return true
}

// mbBack shows the multibuffer again after mbEnter, at the exact place the
// reader left it: the same row at the same height, the caret where it was
// (moved only by edits made meanwhile). It reports whether a file was
// entered.
func (w *Workspace) mbBack(h port.Host, p *mbPane) bool {
	if p == nil || !p.m.Back() {
		return false
	}
	if p.back != nil {
		p.list.Restore(*p.back)
		p.back = nil
	}
	w.setFocus(h, paneRight)
	h.Invalidate()
	return true
}

// cancelUndo clears the window's active post-undo highlight (R110).
func (w *Workspace) cancelUndo() { w.undo.Cancel() }

// keyName is the first key of command id in the keymap the workspace uses,
// as the key strip spells it, or the command's name if it has none.
func (w *Workspace) keyName(id string) string { return keyNameIn(w.keymap(), id) }

// keyNameIn is keyName in the keymap k, on any goroutine.
func keyNameIn(k Keymap, id string) string {
	if ks := k.Keys(id); len(ks) > 0 {
		return KeyString(ks[0])
	}
	return id
}

// MultibufferNotePoint is a point on the first note row of the
// multibuffer that holds needle, as the last frame painted it (window
// coordinates).
func (w *Workspace) MultibufferNotePoint(needle string) (port.Point, bool) {
	mb := w.listResults()
	if mb == nil {
		return port.Point{}, false
	}
	p, ok := mb.list.NotePoint(func(_ view.ItemID, _ uint64, text string) bool { return strings.Contains(text, needle) })
	rev := w.bodyOf(w.listSide())
	return port.Point{X: p.X + rev.Min.X, Y: p.Y + rev.Min.Y}, ok
}

// mbPainted runs after a frame: a read-only copy in view becomes live if
// the cap allows (mbuf.MB.Seen).
func (w *Workspace) mbPainted(h port.Host) {
	for p := paneLeft; p <= paneRight; p++ {
		s := w.sideOf(p)
		if s == nil || s.cur == nil || s.cur.kind != kindResults || !visible(w.lay.body[p]) {
			continue
		}
		mb := s.cur.res
		if mb.m.Seen(mb.list.Visible()) {
			mb.m.Rebuild()
			h.Invalidate()
		}
		if mb.target != 0 && (w.touches != mb.touches || mb.list.EnterItem(paneHost{h}, mb.target)) {
			if ed := mb.list.EditorOf(mb.target); mb.old != nil && ed != nil && w.touches == mb.touches {
				ed.SelectRange(paneHost{h}, mb.old.at, mb.old.at) // at the item's first base line
				mb.list.RevealOffset(mb.target, mb.old.at)
			}
			mb.target = 0 // placed, or the person acted first: the caret is his
			h.Invalidate()
		}
	}
}

// mbTitle is the right side of the list role's multibuffer title bar.
func (w *Workspace) mbTitle() string { return w.mbTitleOf(w.listResults()) }

// mbTitleOf is the right side of mb's title bar.
func (w *Workspace) mbTitleOf(mb *mbPane) string {
	if mb == nil {
		return ""
	}
	if mb.by == byOrder {
		return w.orderTabTitle()
	}
	if mb.old != nil {
		return "base · " + oldReadOnly
	}
	_, copies := mb.m.Counts()
	s := fmt.Sprintf("%d excerpts · %d files live", mb.n, len(mb.m.Files()))
	if copies > 0 {
		s += fmt.Sprintf(" · %d not live", copies)
	}
	if w.searchMoved(mb) { // asked before each frame paints the tab, as tourMarks
		s += " · changed since search"
	}
	return s
}

// mbCounterOf is mb's title bar as a header counter: narrowed, the sign is what stays.
func (w *Workspace) mbCounterOf(mb *mbPane) view.Counter {
	k := view.Counter{Text: w.mbTitleOf(mb)}
	if strings.HasSuffix(k.Text, " · changed since search") { // the counts go first, then the name
		k.Alts, k.Warn, k.Dot = []string{"changed since search", "changed"}, true, w.th.NeedsYou // a notice: search again
	}
	return k
}

// searchMoved records each held file's disk hash if none yet and its document is settled
// (StampSure: no disk change waits or lands), and reports whether any file's disk moved
// since or is moving now (written, saved, merged, deleted). Not seen: new files, copies.
func (w *Workspace) searchMoved(p *mbPane) (moved bool) {
	for name := range p.bufs.held {
		if t := w.tabs[name]; t != nil && p.searched != nil {
			_, _, _, _, sure := t.doc.StampSure()
			h, ok := t.doc.SeenHash()
			was, has := p.searched[name]
			if !has && ok && sure {
				p.searched[name], was, has = h, h, true
			}
			moved = moved || !sure || has && h != was // unsettled: the disk is not what the excerpts show
		}
	}
	return moved
}

// MultibufferDump is what the multibuffer showed in the last frame, a row
// per line (view.List.Dump); "" when none is shown.
func (w *Workspace) MultibufferDump() string {
	mb := w.listResults()
	if mb == nil {
		return ""
	}
	return strings.Join(mb.list.Dump(), "\n")
}

// MultibufferGoTo gives the multibuffer the keys and puts the caret at the
// first needle a live excerpt shows, scrolled into view.
func (w *Workspace) MultibufferGoTo(h port.Host, needle string) error {
	mb := w.listResults()
	if mb == nil {
		return fmt.Errorf("no multibuffer is open")
	}
	l := mb.list
	snap := mb.m.Snapshot()
	for i := 0; i < snap.Len(); i++ {
		it := snap.Item(i)
		if it.Kind != view.TextWindow || it.Text == nil || it.Text.Path == "" || it.Text.Window == nil {
			continue
		}
		bs := it.Text.Doc.Buf.Snapshot()
		win, ok := it.Text.Window(bs)
		if !ok {
			continue
		}
		text := bs.Text()
		from, to := text.LineStart(win.First), text.LineEnd(win.Last)
		at := strings.Index(text.Slice(from, to).String(), needle)
		if at < 0 {
			continue
		}
		mb.target = 0 // a caret put somewhere stays there
		l.ScrollToItem(it.ID)
		w.setFocus(h, paneRight)
		l.FocusItem(paneHost{h}, it.ID)
		ed := l.EditorOf(it.ID)
		if ed == nil {
			return fmt.Errorf("the excerpt that shows %q has no editor yet (no frame)", needle)
		}
		ed.SelectRange(paneHost{h}, from+at, from+at)
		return nil
	}
	return fmt.Errorf("no live excerpt of the multibuffer shows %q", needle)
}

// MultibufferCellPoint is a point on the cell that says text in the head of
// the multibuffer's n-th excerpt (from 1, among its text items), as the last
// frame painted it (window coordinates).
func (w *Workspace) MultibufferCellPoint(n int, text string) (port.Point, bool) {
	mb := w.listResults()
	if mb == nil {
		return port.Point{}, false
	}
	snap := mb.list.Painted()
	if snap == nil {
		return port.Point{}, false
	}
	var head view.Item
	k := 0
	for i := 0; i < snap.Len(); i++ {
		it := snap.Item(i)
		if it.Kind == view.Header {
			head = it
			continue
		}
		if it.Kind != view.TextWindow {
			continue
		}
		if k++; k != n || head.Head == nil {
			continue
		}
		for _, c := range head.Head.Cells {
			if c.Text == text && c.Action != "" {
				p, ok := mb.list.ActionPoint(head.ID, c.Action)
				rev := w.bodyOf(w.listSide())
				return port.Point{X: p.X + rev.Min.X, Y: p.Y + rev.Min.Y}, ok
			}
		}
		return port.Point{}, false
	}
	return port.Point{}, false
}

// MultibufferHeadPoint is a point on the head row of the multibuffer's n-th
// excerpt (from 1, among its text items), left of its cells, as the last
// frame painted it (window coordinates).
func (w *Workspace) MultibufferHeadPoint(n int) (port.Point, bool) {
	mb := w.listResults()
	if mb == nil {
		return port.Point{}, false
	}
	snap := mb.list.Painted()
	if snap == nil {
		return port.Point{}, false
	}
	var head view.Item
	k := 0
	for i := 0; i < snap.Len(); i++ {
		it := snap.Item(i)
		if it.Kind == view.Header {
			head = it
			continue
		}
		if it.Kind != view.TextWindow {
			continue
		}
		if k++; k != n || head.Head == nil {
			continue
		}
		r, ok := mb.list.ItemRect(head.ID)
		if !ok {
			return port.Point{}, false
		}
		rev := w.bodyOf(w.listSide())
		if prs := mb.list.PathRects(head.ID); len(prs) > 0 {
			pr := prs[0]
			return port.Point{X: (pr.Min.X+pr.Max.X)/2 + rev.Min.X, Y: (pr.Min.Y+pr.Max.Y)/2 + rev.Min.Y}, true
		}
		return port.Point{X: r.Min.X + 44 + rev.Min.X, Y: r.Min.Y + 2 + rev.Min.Y}, true // on its words: past the divider's grip and the fold chevron in the margin
	}
	return port.Point{}, false
}

// MultibufferEdgePoint is a point on the expand control at the top
// (below: the bottom) of the multibuffer's n-th excerpt (from 1, among its
// text items), in the gutter of its first (last) row, as the last frame
// painted it (window coordinates). ok is false when that excerpt has no
// such control (nothing remains that way) or it was not painted. (It was
// the excerpt's edge row, "↓ 12 more lines", before piece 9.)
func (w *Workspace) MultibufferEdgePoint(n int, below bool) (port.Point, bool) {
	mb := w.listResults()
	if mb == nil {
		return port.Point{}, false
	}
	snap := mb.list.Painted()
	if snap == nil {
		return port.Point{}, false
	}
	k := 0
	for i := 0; i < snap.Len(); i++ {
		it := snap.Item(i)
		if it.Kind != view.TextWindow {
			continue
		}
		if k++; k != n {
			continue
		}
		p, ok := mb.list.ExpandControl(it.ID, !below)
		rev := w.bodyOf(w.listSide())
		return port.Point{X: p.X + rev.Min.X, Y: p.Y + rev.Min.Y}, ok
	}
	return port.Point{}, false
}

// MultibufferMore is how many lines the expand control of the
// multibuffer's n-th excerpt (from 1, among its text items) would show
// above and below (view.Editor.ExpandCount: what its edge rows said before
// piece 9), of the excerpt as the last frame painted it. ok is false when
// that excerpt was not painted.
func (w *Workspace) MultibufferMore(n int) (above, below int, ok bool) {
	mb := w.listResults()
	if mb == nil {
		return 0, 0, false
	}
	snap := mb.list.Painted()
	if snap == nil {
		return 0, 0, false
	}
	k := 0
	for i := 0; i < snap.Len(); i++ {
		it := snap.Item(i)
		if it.Kind != view.TextWindow {
			continue
		}
		if k++; k != n {
			continue
		}
		ed := mb.list.EditorOf(it.ID)
		if ed == nil {
			return 0, 0, false
		}
		return ed.ExpandCount(true), ed.ExpandCount(false), true
	}
	return 0, 0, false
}

// MultibufferReveal scrolls the multibuffer so that its n-th item (from 1;
// 0 or less counts from the end: 0 is the last) is at the top at the next
// frame.
func (w *Workspace) MultibufferReveal(n int) error {
	mb := w.listResults()
	if mb == nil {
		return fmt.Errorf("no multibuffer is open")
	}
	snap := mb.m.Snapshot()
	k := snap.Len()
	i := n - 1
	if n <= 0 {
		i = k - 1 + n
	}
	if i < 0 || i >= k {
		return fmt.Errorf("the multibuffer has no item %d (%d items)", n, k)
	}
	mb.list.ScrollToItem(snap.Item(i).ID)
	return nil
}

// excerptKey is a key for the excerpt with the caret in the review pane's
// place (note 06 plan, step 6): a multibuffer's excerpt grows, shrinks,
// zooms or folds as its head cells do; an excerpt of the review's code view
// grows, shrinks and zooms (its counts only: what the review read stays
// what a mark is of, reviewcomp's byte check). The caret's line stays where
// it is. False: no excerpt has the caret, and the key goes on to the text.
func (w *Workspace) excerptKey(id string) bool {
	if w.keysRole() != paneRight {
		return false
	}
	l := w.focusedList()
	if l == nil {
		return false
	}
	item, ed := l.Focused()
	if ed == nil {
		return false
	}
	return w.excerptStep(w.focusedResults(), l, item, id)
}

// expandCmd is the command the expand control's press is: more lines
// above, or below.
func expandCmd(above bool) string {
	if above {
		return CmdExcerptAbove
	}
	return CmdExcerptBelow
}

// stepOf is the review's step for a control counting more lines (-1: no
// count): never past what it counts, so never onto the empty line after a
// final line break.
func stepOf(more int) int {
	if more < 0 {
		return mbuf.Step
	}
	return min(mbuf.Step, more)
}

// excerptStep is excerptKey's step on item of l, the list of results p
// (nil: the review's code view): the key's, for the excerpt with the
// caret, and in the review the gutter's expand control's (List.OnExpand),
// for the item pressed (results' keys and control are mbuf's ExpandEdge:
// no further than its count). The caret's line stays where it is, unless the List
// already holds another row (the control holds the line beside it).
func (w *Workspace) excerptStep(p *mbPane, l *view.List, item view.ItemID, id string) bool {
	more := -1 // the lines the item's expand control counts that way (-1: no editor to ask)
	if id == CmdExcerptAbove || id == CmdExcerptBelow {
		if ed := l.EditorOf(item); ed != nil && p == nil && ed.Doc != nil {
			// a removed run cut to "⋯ N more removed lines" right above the
			// caret's line (below: right below it) is shown whole first (R117 A)
			snap := ed.Doc.Buf.Snapshot()
			line := snap.Text().OffsetToPoint(clampOff(ed.Selections().Main().Head, snap.Text().Len())).Line
			if w.rv.code.src.OpenRemovedAt(item, snap, line, id == CmdExcerptAbove) {
				l.Rewindow()
				return true
			}
		}
		if ed := l.EditorOf(item); ed != nil {
			more = ed.ExpandCount(id == CmdExcerptAbove)
		}
		if more == 0 {
			return true // no control, or none left that way: the key does nothing (front's ruling 2026-12-02)
		}
	}
	l.HoldCaret()
	if p != nil {
		switch id {
		case CmdExcerptAbove, CmdExcerptBelow:
			// the expand control's step and count (piece 9): only lines no
			// excerpt shows yet; the head's ↑ ↓ still grow into a neighbour
			return p.m.ExpandEdge(item, id == CmdExcerptAbove)
		case CmdExcerptShrink:
			return p.m.ShrinkItem(item)
		case CmdExcerptZoom:
			return p.m.ZoomItem(item)
		}
		return false
	}
	src := w.rv.code.src
	ok := false
	switch id {
	case CmdExcerptAbove: // a step, or what the control counts if fewer
		ok = src.Grow(item, stepOf(more), 0)
	case CmdExcerptBelow:
		ok = src.Grow(item, 0, stepOf(more))
	case CmdExcerptShrink:
		ok = src.Grow(item, -mbuf.Step, -mbuf.Step)
	case CmdExcerptZoom:
		ok = src.Zoom(item)
	}
	if ok {
		l.Rewindow()
	}
	return ok
}
