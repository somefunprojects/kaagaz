package ui

import (
	"cmp"
	"slices"
	"strings"

	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
	"golang.org/x/text/unicode/norm"
)

// ---------------------------------------------------------------- sides and their tabs (R82; everything is a tab, jobs A and D)
//
// The window is at most two sides (paneLeft, paneRight index Workspace.sides:
// the first and the second, to the right or below: Workspace.bottom). One
// side is always sides[0]; a side whose last tab closes or moves away goes
// (roles). Every view is a tab of a side: a file view (its document and
// the view's own editor, vtab.ed), the review, or a results list (mbPane).
// A side keeps its tabs in the order each became one (vtab.order, given
// once: nothing reorders a strip), the one it shows, and its strip's
// scroll. With two or more tabs a side has a strip above its header
// (view.LayoutTabs). Each tab keeps its view, so caret, selection and
// scroll stay per tab. A document may show in both sides (cmd-\): two
// views, one buffer; at most one view of it per side.
//
// The keys are in the shown tab of side kside. Most of the package speaks
// of two roles, not sides: "the file" (paneLeft as a role: w.cur, its
// active editor w.cur.ed, rect w.lay.file) and "the list" (paneRight as a
// role: w.mb or the review, rect w.lay.review). roles binds each to a side
// that shows such a tab, the side with the keys first; w.focus is the role
// of kside (paneNone: held off, R84). When both sides show files (or both
// lists) the one without the keys has no role: it is painted, scrolls and
// hovers by side, and a press on it gives it the keys first.

// tabKind is what a tab shows.
type tabKind uint8

const (
	kindFile    tabKind = iota // a file (tab)
	kindReview                 // the review of the change (Workspace.rv)
	kindResults                // places found: a search, a lookup, dt show (mbPane)
	kindKeys                   // the keys list (keystab.go)
)

// String is the kind's name, as Focus and CaretIn say it.
func (k tabKind) String() string {
	return [...]string{kindFile: "file", kindReview: "review", kindResults: "results", kindKeys: "keys"}[k]
}

// vtab is one tab of a side.
type vtab struct {
	kind        tabKind
	file        *tab         // kindFile
	ed          *view.Editor // kindFile: this view's editor (tab.ed is the document's active one: roles)
	res         *mbPane      // kindResults
	keys        *keysPane    // kindKeys
	order       uint64       // its place in the strip (openTabAt), given once
	rawMarkdown bool         // kindFile: per-view Markdown Prose <-> Raw Source toggle
	// remOpen is the set of open removed-lines blocks in this file tab, keyed
	// by 0-based [start, end) base lines.
	remOpen map[baseRange]uint8
}

// side is one side of the window: its tabs in the strip's order, the one
// shown, and the strip's scroll.
type side struct {
	tabs      []*vtab
	cur       *vtab
	first     int  // the strip's scroll: the first tab of its run
	reveal    bool // the next layout scrolls the strip to cur
	crumbBack int  // how far this side's crumbs were stepped left; 0 is the default
}

// noSide is a role that no side holds (w.fs, w.ls): never a
// target, never an index.
const noSide paneID = 0xff

// shows reports whether side p shows a file (file) or a list (!file).
// The Keys tab stands in for the file role in a side that holds a file
// tab (the file stays w.cur behind it, job C), else for the list role.
func (w *Workspace) shows(p paneID, file bool) bool {
	s := w.sideOf(p)
	if s == nil || s.cur == nil {
		return false
	}
	isFile := s.cur.kind == kindFile || s.cur.kind == kindKeys && len(w.sideFiles(p)) > 0
	return isFile == file
}

// hasFileTabs reports whether any side currently holds a real file tab.
func (w *Workspace) hasFileTabs() bool {
	for p := range w.sides {
		for _, v := range w.sides[p].tabs {
			if v.kind == kindFile && v != w.emptyTab {
				return true
			}
		}
	}
	return false
}

// paneEmpty reports whether side p currently shows the empty pane.
func (w *Workspace) paneEmpty(p paneID) bool {
	s := w.sideOf(p)
	return s != nil && (s.cur == nil || s.cur == w.emptyTab)
}

// onEmpty reports whether the side with the keys currently shows the empty pane.
func (w *Workspace) onEmpty() bool { return w.paneEmpty(w.kside) }

// twoSides reports whether the window has a second side.
func (w *Workspace) twoSides() bool { return len(w.sides[paneRight].tabs) > 0 }

// other is the side that is not p.
func other(p paneID) paneID {
	if p == paneLeft {
		return paneRight
	}
	return paneLeft
}

// viewIn is t's view in side p, nil if p shows none of it.
func (w *Workspace) viewIn(t *tab, p paneID) *vtab {
	if s := w.sideOf(p); s != nil {
		for _, v := range s.tabs {
			if v.kind == kindFile && v.file == t {
				return v
			}
		}
	}
	return nil
}

// roles settles the sides after any change of them or of the keys: an
// empty second side goes, an empty first takes the second's place; the
// file and list roles go to the side with the keys if it shows such a
// tab, else stay, else go to the other side or nowhere; w.cur, its active
// settle keeps the two sides coherent after any tab or side change: collapses
// an empty side 0 (renumbering side-indexed state), zeroes side 1 when only
// one side exists, picks a shown tab on any non-empty side, keeps w.cur/t.ed
// bound to the active file view, cancels stale captureTab, and refreshes
// header layout mirrors and overSides.
func (w *Workspace) settle() {
	hasFile := w.hasFileTabs()
	if w.emptyTab != nil {
		// Remove emptyTab from paneRight always, and from paneLeft whenever
		// any real tab shares paneLeft or a real file exists.
		sr := &w.sides[paneRight]
		if slices.Contains(sr.tabs, w.emptyTab) {
			sr.tabs = slices.DeleteFunc(sr.tabs, func(v *vtab) bool { return v == w.emptyTab })
			if sr.cur == w.emptyTab {
				sr.cur = nil
			}
		}
		sl := &w.sides[paneLeft]
		if hasFile || slices.ContainsFunc(sl.tabs, func(v *vtab) bool { return v != w.emptyTab }) {
			if slices.Contains(sl.tabs, w.emptyTab) {
				sl.tabs = slices.DeleteFunc(sl.tabs, func(v *vtab) bool { return v == w.emptyTab })
				if sl.cur == w.emptyTab {
					sl.cur = nil
				}
			}
		}
	}
	if len(w.sides[paneLeft].tabs) == 0 && w.twoSides() && hasFile { // the first side went: the second is the only one
		w.sides[paneLeft], w.sides[paneRight] = w.sides[paneRight], side{}
		w.lay.body[paneLeft], w.lay.body[paneRight] = w.lay.body[paneRight], port.Rect{}
		w.lay.head[paneLeft], w.lay.head[paneRight] = w.lay.head[paneRight], port.Rect{}
		w.lay.strips[paneLeft], w.lay.strips[paneRight] = w.lay.strips[paneRight], stripLay{}
		w.lay.tab[paneLeft], w.lay.tab[paneRight] = w.lay.tab[paneRight], nil
		w.lay.headTab[paneLeft], w.lay.headTab[paneRight] = w.lay.headTab[paneRight], nil
		w.lay.fileHeads[paneLeft], w.lay.fileHeads[paneRight] = w.lay.fileHeads[paneRight], view.HeaderLayout{}
		w.lay.sideDirs[paneLeft], w.lay.sideDirs[paneRight] = w.lay.sideDirs[paneRight], nil
		w.lay.helpRects[paneLeft], w.lay.helpRects[paneRight] = w.lay.helpRects[paneRight], port.Rect{}
		w.lay.orderBtn[paneLeft], w.lay.orderBtn[paneRight] = w.lay.orderBtn[paneRight], port.Rect{}
		w.lay.layoutBtn[paneLeft], w.lay.layoutBtn[paneRight] = w.lay.layoutBtn[paneRight], port.Rect{}
		swap := func(p *paneID) {
			if *p == paneRight {
				*p = paneLeft
			} else if *p == paneLeft {
				*p = noSide
			}
		}
		swap(&w.reviewAt) // the review's side went: it opens again in a second side (toReview)
		for _, r := range w.results() {
			swap(&r.from) // job E: the side asked from, renumbered or gone
		}
		if in := w.inp; in != nil {
			swap(&in.at) // the slot, the prompt: over the same side, now the first
			swap(&in.from)
		}
		if c := w.comp; c != nil {
			swap(&c.backSide)
		}
		if d := w.dropdown; d.open() {
			swap(&d.side) // the same side, renumbered: not a change of the file's side
		}
		if w.capture == paneRight {
			w.capture = paneLeft
		} else if w.capture == paneLeft {
			w.endPress()
		}
		w.kside = paneLeft
	}
	if !w.twoSides() {
		w.sides[paneRight] = side{}
		w.lay.body[paneRight], w.lay.head[paneRight], w.lay.strips[paneRight], w.lay.tab[paneRight], w.lay.headTab[paneRight] = port.Rect{}, port.Rect{}, stripLay{}, nil, nil
		w.lay.fileHeads[paneRight], w.lay.sideDirs[paneRight], w.lay.helpRects[paneRight], w.lay.orderBtn[paneRight], w.lay.layoutBtn[paneRight] = view.HeaderLayout{}, nil, port.Rect{}, port.Rect{}, port.Rect{}
		w.kside = paneLeft
		if w.capture == paneRight {
			w.endPress()
		}
		if w.reviewAt == paneRight && w.reviewTab() == nil {
			w.reviewAt = noSide // its side went: a second side, made, when it opens again
		}
		for _, r := range w.results() {
			if r.from == paneRight {
				r.from = noSide // the side asked from went (readerSide)
			}
		}
		if c := w.comp; c != nil && c.backSide == paneRight {
			c.backSide = noSide
		}
	}
	for p := range w.sides { // a side shows one of its tabs
		if s := &w.sides[p]; s.cur == nil && len(s.tabs) > 0 {
			s.cur, s.reveal, s.crumbBack = s.tabs[0], true, 0
		}
	}
	w.hasFile.Store(hasFile)
	if !hasFile {
		if w.emptyTab == nil {
			w.emptyTab = w.newEmptyTab()
		}
		if len(w.sides[paneLeft].tabs) == 0 {
			w.sides[paneLeft].tabs = []*vtab{w.emptyTab}
			w.sides[paneLeft].cur = w.emptyTab
		}
		w.noFile = w.emptyTab
		w.cur, w.emptyTab.file.ed = w.emptyTab.file, w.emptyTab.ed
	} else {
		fs := w.fileSide()
		if v := w.sides[min(fs, paneRight)].cur; fs != noSide && v != nil && v.kind == kindFile {
			w.cur, v.file.ed = v.file, v.ed
		} else if v := w.viewIn(w.cur, fs); v != nil { // the Keys tab over the file: the file behind it
			w.cur.ed = v.ed
		} else if fvs := w.sideFiles(min(fs, paneRight)); fs != noSide && len(fvs) > 0 {
			w.cur, fvs[0].file.ed = fvs[0].file, fvs[0].ed
		} else if v := w.fileTab(w.cur); v != nil {
			w.cur.ed = v.ed
		} else if v := w.anyFile(); v != nil {
			w.cur, v.file.ed = v.file, v.ed // the file side's tab went: another file is the file
		}
		w.noFile = nil
		if w.emptyTab != nil {
			w.emptyTab.ed.Close()
			w.emptyTab.file.doc.Close()
			w.emptyTab = nil
		}
	}
	if (w.capture == paneLeft || w.capture == paneRight) && (w.sides[w.capture].cur == nil || w.captureTab != nil && w.sides[w.capture].cur != w.captureTab) {
		w.endPress()
	}
	w.syncHeaderLay()
	w.overSides()
}

// anyFile is a file view of the side with the keys, else of the other.
func (w *Workspace) anyFile() *vtab {
	for _, p := range []paneID{w.kside, other(w.kside)} {
		for _, v := range w.sideOf(p).tabs {
			if v.kind == kindFile && v != w.emptyTab {
				return v
			}
		}
	}
	return nil
}

// sideOf is side p, nil for a pane that is no side.
func (w *Workspace) sideOf(p paneID) *side {
	if p == paneLeft || p == paneRight {
		return &w.sides[p]
	}
	return nil
}

// whereIs is the side v is a tab of, paneNone if none.
func (w *Workspace) whereIs(v *vtab) paneID {
	for p := range w.sides {
		if slices.Contains(w.sides[p].tabs, v) {
			return paneID(p)
		}
	}
	return paneNone
}

// fileTab is the file tab of t, nil while t is no tab (only held by a
// list, or the comment box).
func (w *Workspace) fileTab(t *tab) *vtab {
	for p := range w.sides {
		for _, v := range w.sides[p].tabs {
			if v.kind == kindFile && v.file == t {
				return v
			}
		}
	}
	return nil
}

// resultsTab is the tab of the results p, nil once closed.
func (w *Workspace) resultsTab(p *mbPane) *vtab {
	for i := range w.sides {
		for _, v := range w.sides[i].tabs {
			if v.kind == kindResults && v.res == p {
				return v
			}
		}
	}
	return nil
}

// results is every results list that is a tab, in no order that matters.
func (w *Workspace) results() []*mbPane {
	var out []*mbPane
	for i := range w.sides {
		for _, v := range w.sides[i].tabs {
			if v.kind == kindResults {
				out = append(out, v.res)
			}
		}
	}
	return out
}

// reviewShown reports whether the review is on the screen: its tab open,
// the tab its side shows (not behind a results or file tab), and that side
// laid out (LayoutFile shows one side at a time: the one with the keys,
// doLayout). The one gate of the review's work (2026-11-25, extended to
// any review off the screen 2026-11-26): no load, no composite build, no
// rebuild for a file read, no look at the tree while it is false; poll
// takes up what waits the frame it comes true.
func (w *Workspace) reviewShown() bool {
	v := w.reviewTab()
	if v == nil {
		return false
	}
	p := w.whereIs(v)
	if s := w.sideOf(p); s == nil || s.cur != v {
		return false
	}
	return w.cfg.Layout != LayoutFile || !w.twoSides() || p == w.kside
}

// reviewTab is the review's tab, nil while it is closed (job D).
func (w *Workspace) reviewTab() *vtab {
	for i := range w.sides {
		for _, v := range w.sides[i].tabs {
			if v.kind == kindReview {
				return v
			}
		}
	}
	return nil
}

// listOfTab is the list v shows: a results list, or the review as code
// (nil while the review has no document); nil for a file.
func (w *Workspace) listOfTab(v *vtab) *view.List {
	switch {
	case v == nil:
	case v.kind == kindResults:
		return v.res.list
	case v.kind == kindReview && w.gitUp():
		return w.rv.git.list // git's list: no document, no marks (gitlistpane.go)
	case v.kind == kindReview && w.rv.code.doc != nil:
		return w.rv.code.list
	}
	return nil
}

// listOf is the list side p shows, nil if it shows none.
func (w *Workspace) listOf(p paneID) *view.List {
	if s := w.sideOf(p); s != nil {
		return w.listOfTab(s.cur)
	}
	return nil
}

// setCur makes v the tab side p shows, and p its kind's role unless the
// side with the keys shows that kind (roles). w.cur and w.mb follow: the
// file role's file and the list role's results (nil: the review), named so
// across the package; nothing else sets them.
func (w *Workspace) setCur(p paneID, v *vtab) {
	s := &w.sides[p]
	if old := s.cur; old != v && old != nil && old.kind == kindResults {
		if w.comp != nil && w.comp.mbItem != 0 && w.comp.mb == old.res {
			w.parkComposer(nopHost{}) // its item is old's: another list's numbers are its own
		}
		w.cancelUndo() // no pending undo or paint survives a view change (R60c, R60d)
		old.res.list.ForgetPainted()
	}
	if old := s.cur; old != v {
		s.crumbBack = 0        // another tab on this side: default crumbs (R71)
		w.closeDrop(nopHost{}) // the crumbs' list is of the tab shown before
		if old != nil && v != nil && v.kind == kindFile && v != w.emptyTab {
			w.noteRecent(v.file.path) // quick open's recent files: any way a file comes to the front
		}
	}
	if fs := w.sideOf(w.kside); v != nil && v.kind == kindKeys && fs != nil && fs.cur != v {
		v.keys.back = fs.cur // where the keys come from: a second esc gives them back there
	}
	s.cur, s.reveal = v, true
	w.settle()
}

// addTab puts v in side p at the place its order gives and settles.
func (w *Workspace) addTab(p paneID, v *vtab) {
	if v.kind == kindFile && v.file != nil { // a view opened: blame re-checks HEAD once (blame.go)
		w.blame.openSeq++
		v.file.blameOpen = w.blame.openSeq
	}
	if v.kind == kindReview { // its live excerpts are views of their files: the same, for each
		w.stampReviewBlame()
	}
	s := &w.sides[p]
	i, _ := slices.BinarySearchFunc(s.tabs, v.order, func(t *vtab, n uint64) int { return cmp.Compare(t.order, n) })
	s.tabs = slices.Insert(s.tabs, i, v)
	s.reveal = true
	w.undiscardShown() // shown again (a file tab, the review back, results): the person's
	w.settle()
}

// nextOrder is a new place in the order of opens (tabs and requests share
// the one sequence, w.order).
func (w *Workspace) nextOrder() uint64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.order++
	return w.order
}

// openTab makes t one of the person's tabs, at the end of the strip if it
// was not one.
func (w *Workspace) openTab(t *tab) { w.openTabAt(t, 0) }

// openTabAt is openTab for a request that took place n in the order of
// opens as it arrived (0: now): the tab goes where that moment puts it, so
// opens whose reads land out of order keep the order they were asked in.
func (w *Workspace) openTabAt(t *tab, n uint64) { w.openTabIn(t, n, w.openSide()) }

// openTabIn is openTabAt in side p.
func (w *Workspace) openTabIn(t *tab, n uint64, p paneID) {
	if w.fileTab(t) != nil {
		return
	}
	w.mu.Lock()
	if r, ok := w.kept[t.path]; ok { // a tab a session put back (session.go)
		delete(w.kept, t.path)
		n = r
	}
	if n == 0 {
		w.order++
		n = w.order
	}
	w.mu.Unlock()
	wasEmpty := w.emptyTab != nil
	v := &vtab{kind: kindFile, file: t, ed: t.ed, order: n, rawMarkdown: t.rawMarkdown}
	w.addTab(p, v)
	if w.sides[p].cur == nil {
		w.setCur(p, v)
	}
	if wasEmpty {
		w.syncFocus(nopHost{}) // the keys the empty pane held (a FocusEvent before any file) are the file's now
	}
}

// openSide is the side a file that is no tab yet opens in: the side with
// the keys if it shows a file, else the file role's, else one with file
// tabs, else the side with the keys.
func (w *Workspace) openSide() paneID {
	switch {
	case !w.hasFileTabs() && len(w.sides[paneLeft].tabs) == 0 || !w.hasFileTabs() && w.fileSide() != noSide:
		return paneLeft
	case w.shows(w.kside, true):
		return w.kside
	case w.fileSide() != noSide:
		return w.fileSide()
	}
	for _, p := range []paneID{w.kside, other(w.kside)} {
		if s := w.sideOf(p); s != nil && slices.ContainsFunc(s.tabs, func(v *vtab) bool { return v.kind == kindFile }) {
			return p
		}
	}
	return w.kside
}

// strip is the person's files in tabs, each once: the first side's in
// their order, then the second's that the first has not.
func (w *Workspace) strip() []*tab {
	var out []*tab
	for p := range w.sides {
		for _, v := range w.sides[p].tabs {
			if v.kind == kindFile && v != w.emptyTab && !slices.Contains(out, v.file) {
				out = append(out, v.file)
			}
		}
	}
	return out
}

// sideFiles is side p's file tabs in their order.
func (w *Workspace) sideFiles(p paneID) []*vtab {
	var out []*vtab
	for _, v := range w.sides[p].tabs {
		if v.kind == kindFile && v != w.emptyTab {
			out = append(out, v)
		}
	}
	return out
}

// tabNames is what each tab of ts says: the file's name, with as many of
// its directories as it takes to tell it from another tab's.
func tabNames(ts []*tab) []string {
	parts := make([][]string, len(ts))
	keep := make([]int, len(ts))
	for i, t := range ts {
		parts[i], keep[i] = strings.Split(t.path, "/"), 1
	}
	name := func(i int) string {
		p := parts[i]
		return strings.Join(p[len(p)-min(keep[i], len(p)):], "/")
	}
	for again := true; again; { // every name two tabs share takes one more directory
		again = false
		seen := map[string]int{}
		for i := range ts {
			seen[norm.NFC.String(name(i))]++
		}
		for i := range ts {
			if seen[norm.NFC.String(name(i))] > 1 && keep[i] < len(parts[i]) {
				keep[i], again = keep[i]+1, true
			}
		}
	}
	out := make([]string, len(ts))
	for i := range ts {
		out[i] = display.SafeLine(name(i))
	}
	return out
}

// reviewTabName is what the review's tab says.
const reviewTabName = "Review"

// stripLay is one side's strip as laid out for the frame: what a press is
// aimed at until the next.
type stripLay struct {
	tabs     port.Rect       // the strip, empty with one tab
	tabStrip view.TabsLayout // as laid out, and
	tabsOf   []*vtab         // the tab of each of its indices,
	tabSpecs []view.Tab      // and what each said
}

// layTabs lays side p's strip out in r for the frame (doLayout).
func (w *Workspace) layTabs(p paneID, r port.Rect) {
	s, out := &w.sides[p], &w.lay.strips[p]
	*out = stripLay{tabs: r}
	tabs, n := s.tabs, len(s.tabs)
	if w.lay.onePane {
		tabs = w.paneTabs()
		n = len(tabs)
	}
	if r.Dx() <= 0 || r.Dy() <= 0 || n < 2 {
		return
	}
	var files []*tab
	for _, v := range tabs {
		if v.kind == kindFile {
			files = append(files, v.file)
		}
	}
	names := tabNames(files)
	specs, cur := make([]view.Tab, len(tabs)), 0
	for i, v := range tabs {
		switch v.kind {
		case kindFile:
			specs[i] = view.Tab{Name: names[0], Unsaved: v.file.doc.CloseState().Owed()}
			names = names[1:]
		case kindReview:
			specs[i] = view.Tab{Name: reviewTabName}
		case kindResults:
			specs[i] = view.Tab{Name: v.res.name()}
		case kindKeys:
			specs[i] = view.Tab{Name: keysTitle}
		}
		if v == s.cur {
			cur = i
		}
	}
	l := view.LayoutTabs(&w.th, r.Dx(), specs, cur, s.first, s.reveal, w.width)
	s.first, s.reveal = l.First, false
	out.tabsOf, out.tabStrip, out.tabSpecs = tabs, l, specs
}

// capOnly reports whether the Review cap is the one way to the review on
// screen: one pane, a review tab not shown and not in a strip. Its cap is
// then the last to give way (view.HeaderSpec.KeepButton).
func (w *Workspace) capOnly() bool {
	return w.lay.onePane && len(w.paneTabs()) < 2 && !w.reviewShown()
}

// paneTabs is every tab of both sides in the one-pane strip's order (R113):
// the files, the review, the results, the Keys tab; never the placeholder.
func (w *Workspace) paneTabs() []*vtab {
	var out []*vtab
	for _, k := range []tabKind{kindFile, kindReview, kindResults, kindKeys} {
		for p := range w.sides {
			for _, v := range w.sides[p].tabs {
				if v.kind == k && v != w.emptyTab {
					out = append(out, v)
				}
			}
		}
	}
	return out
}

// paintTabs paints every side's strip as laid out.
func (w *Workspace) paintTabs(c port.Canvas) {
	for p := range w.lay.strips {
		w.paintStrip(c, paneID(p))
	}
}

func (w *Workspace) paintStrip(c port.Canvas, side paneID) {
	sl := &w.lay.strips[side]
	r, l, th := sl.tabs, &sl.tabStrip, &w.th
	if len(l.Tabs) == 0 {
		return
	}
	c.Fill(r, th.Panel)
	c.Fill(port.R(r.Min.X, r.Max.Y-th.Space.Divider, r.Max.X, r.Max.Y), th.Hairline)
	for _, p := range l.Tabs {
		v, spec := sl.tabsOf[p.Of], sl.tabSpecs[p.Of]
		box := port.R(r.Min.X+p.Box.X, r.Min.Y, r.Min.X+p.Box.X+p.Box.W, r.Max.Y)
		col := th.Secondary
		if v == w.sides[side].cur {
			c.Fill(box, th.Canvas)
			bar := th.Secondary
			if t := w.target(); (t == paneLeft || t == paneRight) && w.kside == side {
				bar = th.You
			}
			c.Fill(port.R(box.Min.X, box.Max.Y-th.Space.Bar, box.Max.X, box.Max.Y), bar)
			col = th.Text
		} else {
			c.Fill(port.R(box.Max.X-th.Space.Divider, box.Min.Y+th.Space.Unit, box.Max.X, box.Max.Y-th.Space.Unit), th.Hairline)
		}
		w.label(c, p.Name.Text, r.Min.X+p.Name.X, r.Min.Y, r.Dy(), p.Name.W, col)
		sign, sc := view.CloseTabSign, th.Tertiary
		if spec.Unsaved {
			sign, sc = view.UnsavedTabSign, th.Secondary
		}
		w.label(c, sign, r.Min.X+p.Close.X, r.Min.Y, r.Dy(), p.Close.W, sc)
	}
	mid := func(a view.Arrow) port.Point { return port.Point{X: r.Min.X + a.X + a.W/2, Y: r.Min.Y + r.Dy()/2} }
	step := func(a view.Arrow) port.Color {
		if a.On {
			return th.Secondary
		}
		return th.ControlBorder
	}
	if l.Prev.W > 0 {
		c.Fill(port.R(r.Min.X, r.Min.Y, r.Min.X+l.Prev.W, r.Max.Y-th.Space.Divider), th.Panel)
		c.Fill(port.R(r.Min.X+l.Next.X, r.Min.Y, r.Max.X, r.Max.Y-th.Space.Divider), th.Panel)
		view.ChevronBack(c, th, mid(l.Prev), step(l.Prev))
		view.Chevron(c, th, mid(l.Next), false, step(l.Next))
	}
}

// stripAt is the side whose strip, as the last frame laid it out, is at
// pos; paneNone for none.
func (w *Workspace) stripAt(pos port.Point) paneID {
	for p := range w.lay.strips {
		if in(w.lay.strips[p].tabs, pos) {
			return paneID(p)
		}
	}
	return paneNone
}

// pressTabs is a press on side's strip, as the last frame laid it out: an
// arrow scrolls it, a tab's close slot closes the tab, the rest of a tab
// shows it. Only a click's first press does anything: a double-click on
// a cross closes one tab, and what lies under it next is nobody's.
func (w *Workspace) pressTabs(h port.Host, side paneID, e port.PointerEvent) {
	defer h.Invalidate()
	sl, s := &w.lay.strips[side], &w.sides[side]
	l, x := &sl.tabStrip, e.Pos.X-sl.tabs.Min.X
	on := func(p view.Piece, pad float32) bool { return x >= p.X-pad && x < p.X+p.W+pad }
	switch { // an arrow acts on every press, a quick second one too
	case l.Prev.W > 0 && on(l.Prev.Piece, 0), l.Next.W > 0 && on(l.Next.Piece, 0):
		a, step := l.Prev, -1
		if on(l.Next.Piece, 0) {
			a, step = l.Next, 1
		}
		if a.On && l.Switch { // room for one tab: the arrow shows the one beside it now
			if i := slices.Index(sl.tabsOf, s.cur) + step; i >= 0 && i < len(sl.tabsOf) && w.whereIs(sl.tabsOf[i]) != paneNone {
				w.switchTo(h, w.whereIs(sl.tabsOf[i]), sl.tabsOf[i])
			}
		} else if a.On {
			s.first = l.First + step
		}
		return
	}
	if e.Clicks > 1 {
		return
	}
	for _, p := range l.Tabs {
		if !on(p.Box, 0) {
			continue
		}
		v := sl.tabsOf[p.Of]
		if on(p.Close, w.th.Space.Unit) {
			if q := w.whereIs(v); q == side || q != paneNone && w.lay.onePane { // one pane: a tab of either side (R113)
				w.jumped = true // the rest of this click is nobody's: the strip may be gone under it
				w.closeView(h, q, v)
			}
			return
		}
		if q := w.whereIs(v); q != paneNone { // closed since the frame: nothing
			if v.kind == kindFile {
				w.opened(v.file.path) // the person's pointer on a tab is an act (R124: a restored session warms here)
			}
			w.jumped = w.switchTo(h, q, v)
		} // the rest of this click is nobody's: the strip may be gone under it
		return
	}
}

// switchTo shows v in side p and gives p the keys, the one way a press or
// a key switches tabs: only if v is still a tab there (one closed since
// the frame is not brought back). It reports whether it did.
func (w *Workspace) switchTo(h port.Host, p paneID, v *vtab) bool {
	if w.whereIs(v) != p {
		return false
	}
	if v.kind == kindFile && w.tabs[v.file.path] != v.file {
		return false
	}
	if w.kside != p || w.sides[p].cur != v {
		w.leave() // the place left, before the keys change sides or tabs (nav.go)
	}
	w.nav.quiet++
	defer func() { w.nav.quiet-- }()
	w.keysMoved()
	if v.kind == kindFile {
		t := v.file
		w.kside = p // the view pressed is the file shown (showIn)
		if b, ok := w.bgByPath[t.path]; ok {
			w.showBg(h, b) // as the request would have shown it, its lines selected
		} else {
			w.showIn(t, p)
		}
		w.focusSide(h, p)
		return true
	}
	w.setCur(p, v)
	if v.kind == kindResults {
		v.res.m.Rebuild() // what landed while it was not shown
	}
	w.focusSide(h, p)
	return true
}

// switchTab shows the file t, as a press on its tab does: only if it is
// still a tab. It reports whether it did.
func (w *Workspace) switchTab(h port.Host, t *tab) bool {
	if w.tabs[t.path] != t || w.fileTab(t) == nil {
		return false
	}
	p := w.sideFor(t)
	return w.switchTo(h, p, w.viewIn(t, p))
}

// stepTab is cmd-shift-] (next) and cmd-shift-[ (previous): the tab beside
// the shown one in the focused side, round from either end.
func (w *Workspace) stepTab(h port.Host, next bool) bool {
	p := w.kside
	if ts := w.paneTabs(); w.lay.onePane && len(ts) > 0 { // one pane: the strip's order (R113)
		i := slices.Index(ts, w.sides[p].cur)
		switch {
		case i < 0:
			i = 0
		case next:
			i = (i + 1) % len(ts)
		default:
			i = (i - 1 + len(ts)) % len(ts)
		}
		w.switchTo(h, w.whereIs(ts[i]), ts[i])
		return true
	}
	s := w.sideOf(p)
	if s == nil || len(s.tabs) == 0 {
		return false
	}
	step := -1
	if next {
		step = 1
	}
	i := (slices.Index(s.tabs, s.cur) + step + len(s.tabs)) % len(s.tabs)
	w.switchTo(h, p, s.tabs[i])
	return true
}

// otherSide is cmd-alt-\: the keys to the other side, at its shown tab.
func (w *Workspace) otherSide(h port.Host) {
	w.keysMoved()
	if !w.twoSides() || w.paneEmpty(other(w.kside)) {
		w.say("No other pane — %s splits a tab", w.keyName(CmdTabSplit))
		return
	}
	w.focusSide(h, other(w.kside))
}

// toReview is the review key (cmd-alt-R; the presets' cmd-shift-G): the
// review's tab shown, with the keys. Closed, it opens again in the side it
// was last in if that side is there, else in the second side, as it was
// (the review went on while closed: its list, marks and folds are kept).
func (w *Workspace) toReview(h port.Host) {
	v := w.reviewTabOpen()
	w.switchTo(h, w.whereIs(v), v)
}

// reviewTabOpen is the review's tab, opened again if closed (toReview).
func (w *Workspace) reviewTabOpen() *vtab {
	v := w.reviewTab()
	if v == nil {
		p := w.reviewAt
		if p != paneLeft && (p != paneRight || !w.twoSides()) {
			p = w.newSide()
		}
		v = &vtab{kind: kindReview, order: w.nextOrder()}
		w.addTab(p, v)
		if w.rv.shown != nil {
			w.refreshCode()
		}
		if w.reviewDirty.Load() && w.rv.off == "" {
			w.wakeUp()
		}
	}
	return v
}

// closeView closes v, a tab of side p (cmd-W, its ×): a file as closeTab
// (one of two views of a document just closes), results as closeResults,
// the review as closeReview.
func (w *Workspace) closeView(h port.Host, p paneID, v *vtab) {
	if w.modal != nil {
		return // the close modal is up: it is answered first (R95)
	}
	switch v.kind {
	case kindFile:
		if w.viewIn(v.file, other(p)) != nil {
			w.closeOneView(h, p, v)
			return
		}
		w.closeTab(h, v.file.path)
	case kindResults:
		w.closeResults(h, v, false)
	case kindReview:
		w.closeReview(h, p, v)
	case kindKeys:
		w.dropTab(p, v)
		w.syncFocus(h)
	}
}

// closeOneView closes v, a view of a document that the other side shows
// too: nothing is lost, so nothing asks (R85b per document); the document's
// active editor is the other view's from now on.
func (w *Workspace) closeOneView(h port.Host, p paneID, v *vtab) {
	t, o := v.file, w.viewIn(v.file, other(p))
	if w.comp != nil && w.comp.tab == t && w.comp.mbItem == 0 && t.ed == v.ed {
		w.parkComposer(h) // its box is in this view: kept as a draft
	}
	if w.capture == p {
		w.endPress()
	}
	t.ed = o.ed
	w.dropTab(p, v)
	v.ed.Close()
	w.syncFocus(h)
	h.Invalidate()
}

// closeReview closes the review's tab: the review goes on (its list, its
// marks, comments still reach the harness); cmd-alt-R opens it again where
// it was (toReview).
func (w *Workspace) closeReview(h port.Host, p paneID, v *vtab) {
	if names := w.onlyIn(v); len(names) > 0 { // unsaved text only the review shows: the modal asks (R95)
		w.askTabClose(h, names, func(h port.Host, drops []Drop) {
			if v := w.reviewTab(); v != nil {
				// Discard all: the review goes on holding them, unshown, so
				// their text goes back to the file's in the background, as
				// any hidden holder's (dropHeld), and the tab closes now. If
				// one it alone shows turned unsaved since, nothing is
				// dropped and the prompt asks again (I3).
				names := w.onlyIn(v)
				if !w.allDropped(names, drops) {
					w.closeReview(h, w.whereIs(v), v)
					return
				}
				for _, n := range names {
					dropHeld(w.tabs[n])
				}
				w.closeReviewNow(h, w.whereIs(v), v)
			}
		})
		return
	}
	w.closeReviewNow(h, p, v)
}

// closeReviewNow closes the review's tab, nothing asked.
func (w *Workspace) closeReviewNow(h port.Host, p paneID, v *vtab) {
	if w.comp != nil && w.comp.mbItem == 0 && w.comp.tab != nil && w.fileSide() == noSide || w.comp != nil && w.comp.base != nil {
		w.parkComposer(h) // a box on the review's rows: kept as a draft
	}
	if l := w.rv.code.list; l != nil {
		if w.capture == p {
			w.endPress()
		}
		w.cancelUndo()
		l.ForgetPainted()
		if l.HasFocus() {
			l.Event(paneHost{h}, port.FocusEvent{Focused: false}) // no caret blinks in a closed tab
		}
	}
	if l := w.rv.git.list; l != nil && w.gitUp() { // git's list (gitlistpane.go), as the code list
		if w.capture == p {
			w.endPress()
		}
		l.ForgetPainted()
		if l.HasFocus() {
			l.Event(paneHost{h}, port.FocusEvent{Focused: false})
		}
	}
	w.reviewAt = p
	w.dropTab(p, v)
	w.syncFocus(h)
	h.Invalidate()
}

// neighbour is the tab side p shows when v closes: its right neighbour,
// else its left; nil for none.
func (w *Workspace) neighbour(p paneID, v *vtab) *vtab {
	s := w.sideOf(p)
	if s == nil {
		return nil
	}
	switch i := slices.Index(s.tabs, v); {
	case i < 0:
	case i+1 < len(s.tabs):
		return s.tabs[i+1]
	case i > 0:
		return s.tabs[i-1]
	}
	return nil
}

// dropTab takes v out of side p; if p showed it, its neighbour is shown.
// A side left with no tab goes (roles): the other has the window.
func (w *Workspace) dropTab(p paneID, v *vtab) {
	w.tabClosing(v) // a lookup it asked is dropped (lookLands)
	s := &w.sides[p]
	if s.cur == v {
		if n := w.neighbour(p, v); n != nil {
			w.setCur(p, n)
		} else {
			s.cur, s.crumbBack = nil, 0
		}
	}
	if i := slices.Index(s.tabs, v); i >= 0 {
		s.tabs = slices.Delete(s.tabs, i, i+1)
	}
	s.reveal = true
	if len(s.tabs) == 0 && w.kside == p && (w.hasFileTabs() || p != paneLeft) {
		w.kside = other(p) // the keys go with the window to the side left
	}
	w.settle()
}

// closeTab closes the tab of name, or says in one sentence why not.
func (w *Workspace) closeTab(h port.Host, name string) {
	w.sayClose(w.closeFile(h, name))
}

// closeRefusal is why the tab t may not be closed now, "" if it may. ask
// reports text the close would leave in no view at all, or a save of it
// under way (R97: unsaved until its outcome is known): the modal asks, or
// says "saving a.go…" and waits, closing once it has landed and naming
// the file with why if it failed (R85b, R95, CloseFile). Text another view
// (a results list, the review) still shows just stays there: that close
// closes (R85b per document).
func (w *Workspace) closeRefusal(t *tab) (why string, ask bool) {
	if closeAsks(t.doc.CloseState()) {
		return "", !w.shownBy(t, false, nil) // shown by no open list tab (a closed review's hold is none)
	}
	return "", false
}

// closeAsks reports whether a close of the only view of a document must
// ask, or wait: text no save will write (Asks), or a save under way or
// asked behind what runs (R97; R82's owed save, a retry of a failed one
// too).
func closeAsks(cs view.CloseState) bool {
	return cs.Asks() || (cs.Flight == view.FlightSave || cs.Writing) && cs.Kept != view.KeptDiscarded
}
