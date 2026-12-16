package ui

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"maps"
	"reflect"
	"slices"
	"unsafe"

	"github.com/somefunprojects/kaagaz/comments"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/ledger"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

// A folded file (piece 10; the owner: "the subheadings don't seem to fold
// up when the file heading folds"): the file is its head row alone, in
// every run, with "N items"; its items make no rows of the code view
// (reviewcomp.Options.FoldFiles, foldedRow). The one thing stored is the
// set of folded files (codeView.foldFiles), for the session; each item's
// own fold is untouched, so opening the file brings its items back as
// they were. A fold or an open makes only that file's rows again
// (reviewcomp.Source.FoldFile); when it cannot, the code view is built
// whole and what waited for it lands at its end (landPending, jumpPending).
//
// What targets something inside a folded file opens it first, then lands:
// a step (itemStep, callStep, an agent's order: landItem, landPlace) and
// a comment on removed lines (jumpToBase). On a folded file's head, the
// chevron unfolds it, clicking the path opens the file, the rest of the row
// does nothing, and the keys aimed at it act on the file (markFocused,
// foldFocused). Nothing starts folded. An edit of a folded
// file's text, the person's or an agent's, leaves it folded: its head's
// box and +N −M follow the review's loads.

// fileFoldedNow reports whether the file titled title is folded.
func (w *Workspace) fileFoldedNow(title string) bool { return w.rv.code.foldFiles[title] }

// foldFile folds the file titled title to its head row (fold) or opens it.
// It reports whether the code view shows it so now: false while a whole
// build it began is under way.
func (w *Workspace) foldFile(fold bool, title string) bool {
	cv := &w.rv.code
	if cv.src == nil || w.rv.shown == nil || len(w.rv.shown.FileContents(title)) == 0 {
		return !fold
	}
	if cv.foldFiles[title] != fold {
		cv.setFileFolded(title, fold)
		w.remakeFile(title)
	}
	return w.foldsShown()
}

// remakeFile makes the rows of file title again (a fold, an open, its
// head's words), in this frame's slice of the build work when they fit
// (R102: an open of a big file is a build in slices, never a frame over
// its slice); else the code view is built whole.
func (w *Workspace) remakeFile(title string) {
	cv := &w.rv.code
	patched := false
	if cur := cv.src.Current(); cur.Doc != nil && w.reviewTab() != nil && cv.paintedAs(w.codeOptions()) {
		if left := codeStep - cv.spent; left > 0 {
			was := cv.src.PatchBudget
			cv.src.PatchBudget = left
			cv.namedBy(cur.Doc, func() { patched = cv.src.FoldFile(w.codeOptions(), title) })
			cv.src.PatchBudget = was
			cv.spent += cv.src.Ticks() // refused or not: the frame's slice spent
		}
	}
	if !patched {
		if !cv.src.Building() {
			cv.doc = nil // what beginCode compares may be the same (a head's words)
		}
		w.refreshCode() // built whole, in slices (R102); after a build under way
	}
	w.wakeUp()
}

// setFileFolded folds file title or opens it in foldFiles, the one place
// that changes them (foldGen: foldsShown).
func (cv *codeView) setFileFolded(title string, fold bool) {
	cv.foldGen++ // first: a load begun before this open began below its stamp
	if fold {
		if cv.foldFiles == nil {
			cv.foldFiles = map[string]bool{}
		}
		cv.foldFiles[title] = true
	} else {
		if cv.foldFiles[title] { // whatever is painted or built: every composite of a load begun before is unseen
			if cv.opened == nil {
				cv.opened = map[string]uint64{}
			}
			cv.opened[title], cv.openedMax = cv.foldGen, cv.foldGen
		}
		delete(cv.foldFiles, title)
	}
}

// openedIn reports whether file title was opened from a fold after the
// load of l began: a composite of l (painted, built, patched) has not
// compared its text since. A load not known began at 0.
func (cv *codeView) openedIn(title string, l *ledger.Ledger) bool {
	return cv.openedAny(l) && cv.opened[title] > cv.startGen[l]
}

// openedAny reports whether any file was opened from a fold after the
// load of l began (openedIn): one compare.
func (cv *codeView) openedAny(l *ledger.Ledger) bool {
	return cv.openedMax > cv.startGen[l]
}

// foldsShown reports whether the composite shown folds the files
// foldFiles names, no more: a pass over them once a change of either (a
// fold, an open, a new composite), not each frame (R102: a thousand files
// folded, asked at every poll by beginCode).
func (w *Workspace) foldsShown() bool {
	cv := &w.rv.code
	cur := cv.src.Current()
	k := foldsKey{snap: cur, gen: cv.foldGen, m: reflect.ValueOf(cv.foldFiles).UnsafePointer(), n: len(cv.foldFiles)}
	if cv.foldsSeen == k {
		return true
	}
	if !cur.FoldsFiles(cv.foldFiles) {
		return false
	}
	cv.foldsSeen = k
	return true
}

// foldsKey names what foldsShown last found the same.
type foldsKey struct {
	snap *reviewcomp.Snapshot
	gen  uint64
	m    unsafe.Pointer
	n    int
}

// openFileOf opens the folded file of item c, if its file is folded, so
// that the code view shows c's rows. It reports whether the list shows
// them now: false when it opened the file now (the list takes the new
// composite at its next paint), while the build that opens it is under
// way, or till the list painted the composite that opened it.
func (w *Workspace) openFileOf(c reviewdoc.ContentID) bool {
	cv := &w.rv.code
	if w.rv.shown == nil {
		return true
	}
	if it, ok := w.rv.shown.Item(c); ok && w.fileFoldedNow(it.Header.Title) {
		w.foldFile(false, it.Header.Title)
		return false
	}
	cur := cv.src.Current()
	if _, folded := cur.FoldedHead(c); folded {
		return false // opening: built whole
	}
	if l := w.reviewCode(); l != nil && w.rv.painted {
		if p, ok := l.Painted().(*reviewcomp.Snapshot); ok && p != cur {
			if _, folded := p.FoldedHead(c); folded {
				return false // opened, not painted yet
			}
		}
	}
	return true
}

// landLater has fn land once the list shows what it lands on (openFileOf):
// after the frame that paints the composite that opened its file
// (landPending). A later landing puts it away (landItem, landPlace).
func (w *Workspace) landLater(fn func(port.Host)) {
	w.rv.code.landAfter = fn
	w.wakeUp()
}

// landPending lands what waited for a folded file to open (landLater),
// once it is built and the list painted it: called after the frame's
// paint of the panes; held while the close prompt is up (endModal).
func (w *Workspace) landPending() {
	cv := &w.rv.code
	fn := cv.landAfter
	if fn == nil || w.modal != nil || w.codeBuilding() || w.rv.painted && !w.reviewPainted() {
		return
	}
	cv.landAfter = nil
	fn(w.host)
}

// aimedFile is the title of the folded file whose head the caret is on,
// if the last frame painted it: what the keys act on there.
func (w *Workspace) aimedFile() (string, bool) {
	hd, ok := w.aimHead()
	if !ok {
		return "", false
	}
	return w.foldedFileAt(hd)
}

// foldedFileAt is the title of the folded file whose head is row id.
func (w *Workspace) foldedFileAt(id view.ItemID) (string, bool) {
	snap := w.rv.code.src.Current()
	cs := snap.FoldedItems(id)
	if len(cs) == 0 || w.rv.shown == nil {
		return "", false
	}
	it, ok := w.rv.shown.Item(cs[0])
	if !ok {
		return "", false
	}
	return it.Header.Title, true
}

// setFileFold is the file keys and a file head's chevron: the file folds
// to its head row, the caret inside it going to that head (the screen
// keeping what is read: List.HoldFold), or it opens.
func (w *Workspace) setFileFold(h port.Host, fold bool, title string) {
	if w.rv.shown == nil || w.reviewCode() == nil {
		return
	}
	in := w.caretItem()
	if in == nil {
		if a := w.aimed(); a != nil {
			in = a
		}
	}
	if in != nil && in.Header.Title != title {
		in = nil
	}
	if !fold {
		w.foldFile(false, title)
		return
	}
	folded := w.foldFile(true, title)
	if in == nil {
		if folded {
			w.holdFold()
		}
		return
	}
	// the caret was in it: its head stays where it was in view, or comes
	// to the top from above it (List.HoldFold's rule for an item's fold;
	// its rows are gone, not folded, so the hold is the head's)
	if hd, ok := w.rv.code.src.Current().FoldedHead(in.Content); ok {
		w.holdFoldedHead(hd)
	} else if folded {
		w.holdFold()
	} else if w.rv.code.src.Building() {
		w.rv.code.foldLand = in.Content // folded by a build: held at its end (stepCode)
	}
	w.landHead(h, in.Content) // its file's head (headWithCaret: FoldedHead)
}

// holdFoldedHead keeps hd, the head of a file folded from inside, where
// it is in view, or brings it to the top from above.
func (w *Workspace) holdFoldedHead(hd view.ItemID) {
	l := w.reviewCode()
	if l == nil {
		return
	}
	if slices.Contains(l.Visible(), hd) {
		l.HoldItem(hd)
	} else {
		l.ScrollToItem(hd)
	}
}

// foldedFileOf is the title of the folded file of the review's file path
// (a workspace name), if it is folded.
func (w *Workspace) foldedFileOf(path string) (string, bool) {
	d := w.rv.shown
	if d == nil || len(w.rv.code.foldFiles) == 0 {
		return "", false
	}
	for _, c := range w.rv.byName[d.Ledger][path] {
		if it, ok := d.Item(c); ok && w.fileFoldedNow(it.Header.Title) {
			return it.Header.Title, true
		}
	}
	return "", false
}

// changedFolded is the items of the files folded in the shown composite,
// or opened from a fold since the shown review loaded (codeView.opened),
// whose open tab's text is not what the painted composite's load read of
// the file (tabLoaded: unsaved edits, a save or an agent's write the reload
// has not brought in yet). An opened file's excerpts were made from the
// text of then, not the review's, so they cannot show its drift either. A
// tick does not tick one, as it does not tick an item whose lines drifted
// (Snapshot.Drifted: markItem refuses, a bulk tick skips and counts it
// unsaved); a section's row and the file's own head count a ticked one
// changed (Source.FoldedChanged: sectionNow, fileNow): a folded file shows
// no excerpt to drift, so its file's change stands for its items' (a tick
// never ticks what the reader cannot see). It asks the composite shown,
// not foldFiles: a fold or an open waiting for a build has not changed
// what is shown. Few: the open tabs' items.
type changedTabEnt struct {
	name   string
	t      *tab
	doc    *view.Document
	rev    buffer.Rev
	onDisk bool
	mod    bool
	format buffer.Format // the file's format (StampSure): a save writes the text in it
	seen   changeset.Sum // the bytes the tab last read, wrote or brought in (SeenAs), if hashed
	seenAs buffer.Format // and their format, under the same lock
	hashed bool
	gone   bool             // the file is known deleted and the tab at rev holds no unsaved edits (Document.Gone)
	text   *buffer.Snapshot // the text decided on (rev is its Rev); not kept past the computation
}

type changedFoldedCache struct {
	snap    *reviewcomp.Snapshot
	foldGen uint64
	named   bool
	byNameN int
	openedN int
	tabs    []changedTabEnt
	formats map[string]sumFormat // per file: the format of the load's bytes, by their sum (tabMoved)
	out     map[reviewdoc.ContentID]bool
	list    []reviewdoc.ContentID
}

func (w *Workspace) changedFolded() map[reviewdoc.ContentID]bool {
	out, _ := w.changedFoldedCached()
	return out
}

func (w *Workspace) changedFoldedList() []reviewdoc.ContentID {
	_, list := w.changedFoldedCached()
	return list
}

func (w *Workspace) changedFoldedCached() (map[reviewdoc.ContentID]bool, []reviewdoc.ContentID) {
	cv := &w.rv.code
	if cv.src == nil {
		return nil, nil
	}
	snap := cv.src.Current()
	d := snap.Doc // the load painted, not the one shown next (a build may hold it)
	if d == nil {
		return nil, nil
	}
	byName, named := w.rv.byName[d.Ledger]
	c := &cv.changed
	if c.snap == snap && c.foldGen == cv.foldGen && c.named == named && c.byNameN == len(byName) && c.openedN == len(cv.opened) && len(c.tabs) == len(w.tabs) {
		hit := true
		for i := range c.tabs {
			e := &c.tabs[i]
			t := w.tabs[e.name]
			if t != e.t || t == nil || t.doc != e.doc {
				hit = false
				break
			}
			if t.doc == nil {
				continue
			}
			if text, onDisk, mod, format, sure := t.doc.StampSure(); !sure || text.Rev() != e.rev || onDisk != e.onDisk || mod != e.mod || format != e.format {
				hit = false
				break
			}
			if h, f, hashed := t.doc.SeenAs(); hashed != e.hashed || changeset.Sum(h) != e.seen || f != e.seenAs {
				hit = false
				break
			}
		}
		if hit {
			return c.out, c.list
		}
	}
	return w.computeChangedFolded(snap, byName, named)
}

func (w *Workspace) computeChangedFolded(snap *reviewcomp.Snapshot, byName map[string][]reviewdoc.ContentID, named bool) (map[reviewdoc.ContentID]bool, []reviewdoc.ContentID) {
	cv := &w.rv.code
	d := snap.Doc
	c := &cv.changed
	foldedAny := snap.FilesFolded() > 0 || cv.openedAny(d.Ledger)
	shut := func(id reviewdoc.ContentID) bool { // no rows of its own (hidden, folded), or opened from a fold of this load
		changedFoldedLook()
		if _, shown := snap.Head(id); !shown {
			return true // its lines are in no row, so they cannot drift: its tab stands for them
		}
		if !foldedAny {
			return false
		}
		if _, folded := snap.FoldedHead(id); folded {
			return true
		}
		it, ok := d.Item(id)
		return ok && w.foldedUnseen(snap, it)
	}
	var out map[reviewdoc.ContentID]bool
	var list []reviewdoc.ContentID
	add := func(id reviewdoc.ContentID) {
		if out == nil {
			out = map[reviewdoc.ContentID]bool{}
		}
		if !out[id] {
			out[id] = true
			list = append(list, id)
		}
	}
	// Each tab is stamped once, before anything is decided, and decided on
	// that stamp alone (its text, OnDisk, Modified): the cache records what
	// was hashed, never a later text (a disk change merged into a clean tab
	// meanwhile), so a hit answers only for text it saw.
	tabs := c.tabs[:0]
	c.snap = nil                // stored again by save
	unsure := map[string]bool{} // this computation's alone
	for name, t := range w.tabs {
		e := changedTabEnt{name: name, t: t}
		if t != nil && t.doc != nil {
			e.doc = t.doc
			var sure bool
			e.text, e.onDisk, e.mod, e.format, sure = t.doc.StampSure()
			e.rev = e.text.Rev()
			if !sure {
				unsure[name] = true // a file being brought in, or a change on disk waiting: changed (display), never cached
				e.gone = t.doc.Gone(e.rev)
			}
			var h [32]byte
			h, e.seenAs, e.hashed = t.doc.SeenAs()
			e.seen = changeset.Sum(h)
		}
		tabs = append(tabs, e)
	}
	save := func() (map[reviewdoc.ContentID]bool, []reviewdoc.ContentID) {
		for i := range tabs {
			tabs[i].text = nil
		}
		if len(unsure) > 0 {
			return out, list // never cached: a hit refuses an unsure tab anyway, and it may turn sure at this rev
		}
		c.snap, c.foldGen, c.named, c.byNameN, c.openedN = snap, cv.foldGen, named, len(byName), len(cv.opened)
		c.tabs = tabs
		c.out, c.list = out, list
		return out, list
	}
	if !named {
		// which tab holds which file is not known: every folded or hidden item is
		// changed (unknown is changed: a box unticked, never ticked over
		// text that may have changed)
		for _, it := range d.Items {
			if shut(it.Content) {
				add(it.Content)
			}
		}
		return save()
	}
	names := w.rv.names[d.Ledger]
	itemAt := func(id reviewdoc.ContentID, name string) bool {
		n, known := fileOf(d, names, id)
		return known && n == name
	}
	for i := range tabs {
		e := &tabs[i]
		name, t := e.name, e.t
		all := byName[name]
		if len(all) == 0 {
			continue
		}
		if moved, behind, sameFormat := c.tabMoved(d, e, names, all, cv.startSeen[d.Ledger]); moved {
			for _, id := range all {
				// a live item's lines are the tab's: their format must be the
				// load's bytes', known; a copy or zero-text item vouches for the
				// load's bytes: the tab may only be behind them, as at the load
				if itemAt(id, name) && (!sameFormat || snap.NeedsTabGuard(id) && !behind) {
					add(id)
				}
			}
		}
		var shutCS, copyCS []reviewdoc.ContentID
		for _, id := range all {
			changedFoldedLook() // its guard (NeedsTabGuard) or, shut, its fold's
			if shut(id) {
				if n, known := fileOf(d, names, id); known && n != name {
					continue // another file's tab (a rename's old name); unknown stays changed
				}
				shutCS = append(shutCS, id)
			} else if snap.NeedsTabGuard(id) && (e.mod || unsure[name] || snap.IsPastCap(id)) && itemAt(id, name) {
				// Within MaxFiles, a clean open tab lagging a disk write
				// temporarily binds copy parts until the tab reloads; only
				// unsaved edits (t.doc.Modified), an unsure stamp (a disk
				// change waiting, a load in flight) or past-cap/deleted files
				// (IsPastCap) need the tab guard. Unticked, unfolded zero-text
				// items are checked at tick time (zeroTextTabChanged) so typing
				// in an added file does not hash the buffer on every keystroke.
				if !snap.HasCopy(id) && !cv.fold[id] {
					if it, ok := cmp.Or(w.rv.shown, d).Item(id); !ok || it.State != reviewdoc.Reviewed { // the shown document's tick: one made mid-build too
						continue
					}
				}
				copyCS = append(copyCS, id)
			}
		}
		if (len(shutCS) == 0 && len(copyCS) == 0) || !unsure[name] && tabLoaded(d, t, e.text, e.onDisk, e.format, name, names, all) || e.gone && loadAbsent(d, name, names, all) {
			continue // no box of it shut/copy, or its text the load's (no file, as the load found): not hashed for nothing
		}
		for _, id := range shutCS {
			add(id)
		}
		for _, id := range copyCS {
			add(id)
		}
	}
	if changedFoldedDecided != nil {
		changedFoldedDecided() // tests: a tab's text moves after it was decided on
	}
	return save()
}

// fileOf is the tab name of the file item id of d is of (known: the path
// has a name, not in error); a tab of another name is another file's (a
// rename's old name, a copy's source).
func fileOf(d *reviewdoc.Doc, names map[string]reviewName, id reviewdoc.ContentID) (string, bool) {
	it, ok := d.Item(id)
	if !ok {
		return "", false
	}
	p := it.NewPath
	if p == "" {
		p = it.OldPath
	}
	if p == "" {
		return "", false
	}
	if n, has := names[p]; has {
		return n.name, n.err == nil
	}
	return p, true
}

// foldedUnseen reports whether it is of a file folded in the load of snap,
// or opened from such a fold: the composite has not compared its text
// since it folded, so its own lines cannot drift (Snapshot.Drifted) and
// changedFolded stands for them. A folded file of a hidden section has no
// head (FoldedHead) but is folded all the same (FoldsFile). It refuses no
// tick (R121): only unsaved edits do.
func (w *Workspace) foldedUnseen(snap *reviewcomp.Snapshot, it *reviewdoc.Item) bool {
	if _, folded := snap.FoldedHead(it.Content); folded || snap.FoldsFile(it.Header.Title) {
		return true
	}
	return snap.Doc != nil && w.rv.code.openedIn(it.Header.Title, snap.Doc.Ledger)
}

// changedFoldedLook, set by tests only, counts computeChangedFolded's snapshot lookups of items.
var changedFoldedLook = func() {}

// changedFoldedDecided, when set (tests only), runs in computeChangedFolded
// after every tab was decided on and before the cache is stored.
var changedFoldedDecided func()

// zeroTextTabChanged reports whether an unticked, unfolded zero-text item
// (skipped by per-frame computeChangedFolded so typing in an added file does
// not hash the whole buffer on every keystroke) has an open tab whose text
// differs from the painted load (R115, checked at tick time).
func (w *Workspace) zeroTextTabChanged(it *reviewdoc.Item) bool {
	if it == nil || w.rv.code.src == nil {
		return false
	}
	snap := w.rv.code.src.Current()
	d := snap.Doc
	if d == nil || !snap.NeedsTabGuard(it.Content) {
		return false
	}
	copied := snap.HasCopy(it.Content) // per frame (computeChangedFolded) but for an unsure stamp, refused here too
	p := it.NewPath
	if p == "" {
		p = it.OldPath
	}
	if p == "" {
		return false
	}
	names := w.rv.names[d.Ledger]
	name := p
	if n, has := names[p]; has {
		if n.err != nil {
			return true
		}
		name = n.name
	}
	t := w.tabs[name]
	if t == nil || t.doc == nil {
		return false
	}
	text, onDisk, mod, format, sure := t.doc.StampSure()
	if !sure {
		// being brought in, or a change on disk waiting: unknown is
		// changed; but for a file known deleted, with no unsaved edits,
		// where the load read no file: no file, as the load found
		return !(t.doc.Gone(text.Rev()) && loadAbsent(d, name, names, []reviewdoc.ContentID{it.Content}))
	}
	if copied || !mod && !snap.IsPastCap(it.Content) {
		return false
	}
	return !tabLoaded(d, t, text, onDisk, format, name, names, []reviewdoc.ContentID{it.Content})
}

// tabMoved reports whether the file tab e holds (SeenAs: the bytes it last
// read, wrote or brought in, or none) is not what the load of d read of it
// (the items cs are of it); behind: the tab holds what it held when the load
// began (at: the load's record), so the load read newer bytes it has not
// brought in yet, and nothing since; sameFormat: its format (BOM, encoding,
// line endings) is known to be the format of the load's bytes. That format
// is kept per file with the sum it is of: learned from a tab seen holding
// those bytes, else once from the load's own bytes when they are the ones
// summed (not git's cleaned side). Unknown is not the same: no hash, no
// file, a format not learned. Snapshot.Drifted compares text and sees none
// of these. Nothing is hashed. A load with no change set (remote) or two
// sums for the file is not asked (tabLoaded refuses what needs it).
func (c *changedFoldedCache) tabMoved(d *reviewdoc.Doc, e *changedTabEnt, names map[string]reviewName, cs []reviewdoc.ContentID, at map[string]tabSeen) (moved, behind, sameFormat bool) {
	want, there, ok := loadRead(d, e.name, names, cs)
	if !ok || e.doc == nil {
		return false, false, false
	}
	if there && e.hashed && e.onDisk && e.seen == want {
		if c.formats == nil {
			c.formats = map[string]sumFormat{}
		}
		c.formats[e.name] = sumFormat{want, e.seenAs, true}
		return false, false, false
	}
	if !there && (!e.onDisk || e.gone) {
		return false, false, false // no file, as the load found
	}
	rec, had := at[e.name]
	behind = had && rec == tabSeen{e.seen, e.hashed, e.onDisk}
	if there && e.hashed && e.onDisk {
		f := c.formats[e.name]
		if f.sum != want {
			f = sumFormat{sum: want}
			f.format, f.known = loadFormat(d, cs, want)
			if c.formats == nil {
				c.formats = map[string]sumFormat{}
			}
			c.formats[e.name] = f
		}
		sameFormat = f.known && f.format == e.seenAs
	}
	return true, behind, sameFormat
}

// tabSeen is a tab's file as SeenAs and OnDisk say: when a load began
// (codeView.startSeen) or now.
type tabSeen struct {
	h              changeset.Sum
	hashed, onDisk bool
}

// tabsSeen is every open tab's tabSeen now: a load's record as it begins.
func (w *Workspace) tabsSeen() map[string]tabSeen {
	m := make(map[string]tabSeen, len(w.tabs))
	for name, t := range w.tabs {
		if t != nil && t.doc != nil {
			h, _, hashed := t.doc.SeenAs()
			m[name] = tabSeen{changeset.Sum(h), hashed, t.doc.OnDisk()}
		}
	}
	return m
}

// loadFormat is the format a tab would read in the bytes of SHA-256 want
// that an item of cs carries (the load's), if it carries them.
func loadFormat(d *reviewdoc.Doc, cs []reviewdoc.ContentID, want changeset.Sum) (buffer.Format, bool) {
	for _, c := range cs {
		it, found := d.Item(c)
		if !found {
			continue
		}
		if fc := it.FileChange(); fc != nil && fc.New.Data != nil && changeset.SumOf(fc.New.Data) == want {
			b, err := buffer.Open(bytes.NewReader(fc.New.Data), buffer.Options{})
			if err != nil {
				return buffer.Format{}, false
			}
			return b.Snapshot().Format(), true
		}
	}
	return buffer.Format{}, false
}

// sumFormat is the format of the bytes of a SHA-256, if known.
type sumFormat struct {
	sum    changeset.Sum
	format buffer.Format
	known  bool
}

// tabLoaded reports whether tab t holds the text the load of d read of
// its file (the items cs of d are of it): its text, as a save would write
// it, of the SHA-256 the change set holds for the file (TargetSum); for a
// file the load found absent, an empty tab of no file. Not Modified, not
// what the tab saw on disk: the text the reader sees against the load's.
// Anything unknown (no change set: a remote load; the text not
// encodable) is not the load's: a box shows unticked rather than ticked
// over text that may have changed. Hashed once per revision (tab.sum).
// snap, onDisk and format are the tab's text, OnDisk and file format as the
// caller stamped them: the answer is of that text written in that format
// (a BOM or encoding change merged into the tab is not the load's bytes),
// whatever the tab holds by now.
func tabLoaded(d *reviewdoc.Doc, t *tab, snap *buffer.Snapshot, onDisk bool, format buffer.Format, name string, names map[string]reviewName, cs []reviewdoc.ContentID) bool {
	want, there, ok := loadRead(d, name, names, cs)
	if !ok || snap == nil {
		return false
	}
	if !there {
		return snap.Text().Len() == 0 && !onDisk
	}
	if !onDisk {
		return false
	}
	if !t.sum.ok || t.sum.rev != snap.Rev() || t.sum.format != format {
		h := sha256.New()
		if view.EncodeAs(h, snap, format) != nil {
			return false
		}
		t.sum.rev, t.sum.format, t.sum.h, t.sum.ok = snap.Rev(), format, changeset.Sum(h.Sum(nil)), true
	}
	return t.sum.h == want
}

// loadRead is the SHA-256 of what the load of d read of the file named
// name (there: it read one), from the items cs of that name whose new
// path is the file (an item filed under it by its old path, a copy's or a
// rename's, is another file's text). ok is false when that is not known:
// no change set (a remote load), or two sums for the one file.
func loadRead(d *reviewdoc.Doc, name string, names map[string]reviewName, cs []reviewdoc.ContentID) (sum changeset.Sum, there, ok bool) {
	if d.Ledger == nil || d.Ledger.ChangeSet == nil {
		return changeset.Sum{}, false, false
	}
	for _, c := range cs {
		it, found := d.Item(c)
		if !found || it.NewPath == "" {
			continue
		}
		if n, has := names[it.NewPath]; has && (n.err != nil || n.name != name) || !has && it.NewPath != name {
			continue // another file's item (its old path is this one)
		}
		s, in := d.Ledger.ChangeSet.TargetSum(it.NewPath)
		if !in {
			if fc := it.FileChange(); fc != nil {
				if !fc.New.Sum.IsZero() {
					s, in = fc.New.Sum, true
				} else if fc.New.Data != nil {
					s, in = changeset.SumOf(fc.New.Data), true
				}
			}
		}
		if !in || there && s != sum {
			return changeset.Sum{}, false, false
		}
		sum, there = s, true
	}
	return sum, there, true
}

// loadAbsent reports whether the load of d read no file named name (the
// items cs are of it): a deleted file's items, and none whose new path is
// it; known only with a change set (loadRead).
func loadAbsent(d *reviewdoc.Doc, name string, names map[string]reviewName, cs []reviewdoc.ContentID) bool {
	_, there, ok := loadRead(d, name, names, cs)
	return ok && !there
}

// tabSum is a tab's text hashed as saved (tabLoaded), at a revision.
type tabSum struct {
	rev    buffer.Rev
	format buffer.Format
	h      changeset.Sum
	ok     bool
}

// fileNotesNow gives each folded file's head the words for what its fold
// hides, as foldNotes an item's: "unsaved" when the file has unsaved
// edits, and its drafts. Between builds (a build began with the words it
// shows); a file whose words changed is made again (remakeFile).
func (w *Workspace) fileNotesNow() {
	cv := &w.rv.code
	d := w.rv.shown
	if len(cv.foldFiles) == 0 && len(cv.fileNotes) == 0 || d == nil || w.codeBuilding() {
		return
	}
	notes := map[string]string{}
	if len(cv.foldFiles) > 0 {
		drafts := map[string]int{}
		list := w.trayList()
		for i := range list {
			if list[i].State == comments.Open {
				if t, ok := w.foldedFileOf(list[i].Path); ok {
					drafts[t]++
				}
			}
		}
		unsaved := map[string]bool{}
		byName, names := w.rv.byName[d.Ledger], w.rv.names[d.Ledger]
		for name, tb := range w.tabs {
			if !tb.doc.Modified() {
				continue
			}
			for _, c := range byName[name] {
				if n, known := fileOf(d, names, c); known && n != name {
					continue // another file's tab (a rename's old name)
				}
				if it, ok := d.Item(c); ok && cv.foldFiles[it.Header.Title] {
					unsaved[it.Header.Title] = true
				}
			}
		}
		for t := range unsaved {
			notes[t] = hiddenWords(true, drafts[t])
		}
		for t, n := range drafts {
			if !unsaved[t] {
				notes[t] = hiddenWords(false, n)
			}
		}
	}
	if maps.Equal(notes, cv.fileNotes) {
		return
	}
	var ts []string // the files whose words changed
	for t, n := range notes {
		if cv.fileNotes[t] != n {
			ts = append(ts, t)
		}
	}
	for t := range cv.fileNotes {
		if _, ok := notes[t]; !ok {
			ts = append(ts, t)
		}
	}
	cv.fileNotes = notes
	slices.Sort(ts)
	for _, t := range ts {
		if cv.foldFiles[t] {
			w.remakeFile(t)
		}
	}
}
