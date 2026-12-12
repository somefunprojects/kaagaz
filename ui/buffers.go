package ui

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/internal/posixpath"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

// ---------------------------------------------------------------- holding documents
//
// A file's document is held (note 06 plan §2): the person's tab is one
// holder (tab.open), every multibuffer that shows the file one more
// (tab.holds; the review's code view is one of them). Closing the tab lets
// go of the tab's hold only: an excerpt goes on editing the same document,
// and opening the file again shows that document, unsaved edits and all.
// A document nothing holds is closed (sweep), except one with unsaved
// edits: it stays, as a tab. The comment box holds its file too (what is
// typed there becomes a comment on it). That is the one rule for every
// holder.

// wsBuffers hands one multibuffer the workspace's own documents (mbuf.Disk):
// an excerpt and the file's tab are one buffer. Each multibuffer has its
// own: its holds, its failed reads, and the build it asks for when a read
// lands. UI goroutine.
type wsBuffers struct {
	w       *Workspace
	rebuild func()
	// namesOf is the review document the code view's builder works on now
	// (a build's slice: its own; a patch: the one patched in), whose load's
	// names Name gives (reviewed); nil: the document shown. The review's
	// buffers only.
	namesOf *reviewdoc.Doc
	held    map[string]bool // names this multibuffer holds
	waiting map[string]bool // names whose read it waits for
	// failed: a read that failed stays failed (no build reads it again)
	// until retry: the view that shows it opened again, or the review
	// loaded again (R59a)
	failed map[string]error
	copies map[string]*copyRead // copy reads under way, or landed and not yet taken
	// deferRebuild: rebuild is coalesced to once per frame; sweepAfter holds
	// landed file names to sweep once the coalesced rebuild finishes.
	deferRebuild bool
	sweepAfter   []string
	// unnamed: a rebuild was asked for by something other than a file's
	// read landing (landed)
	unnamed bool
	// naming: paths being named off the UI goroutine (Name); named: their
	// names, once each, as the file system gave them
	naming map[string]bool
	named  map[string]reviewName
}

type copyRead struct {
	done bool
	text string
	err  error
}

func (w *Workspace) newBuffers(rebuild func()) *wsBuffers {
	return &wsBuffers{w: w, rebuild: rebuild, held: map[string]bool{}, waiting: map[string]bool{}, failed: map[string]error{}, copies: map[string]*copyRead{}}
}

// Acquire holds the document of path. A file not open yet is read off the
// UI goroutine (workspace.go, "loading files"): its excerpts show
// "loading…" until the read lands, and the multibuffer is built again
// then. A failed read is the excerpts' error until retry, the view opened
// again: a build never reads it again (two failing files would re-read
// each other for ever, rev5-fl2-box). A file read for a multibuffer only is not the
// person's tab.
func (b *wsBuffers) Acquire(path string) (*view.Document, error) {
	w := b.w
	name, err := w.rel(path)
	if err != nil {
		return nil, err
	}
	if t, ok := w.tabs[name]; ok {
		if !b.held[name] {
			b.held[name] = true
			t.holds++
			t.doc.Undiscard() // a new view will show it: the person may type there
		}
		return t.doc, nil
	}
	if err, ok := b.failed[name]; ok {
		return nil, err
	}
	f, err := w.fetch(name, true)
	if err != nil {
		return nil, err
	}
	if f == nil { // cannot happen on the UI goroutine: names and tabs move together
		return nil, errLoading
	}
	if !b.waiting[name] {
		b.waiting[name] = true
		f.then = append(f.then, func(port.Host, *tab, error) {
			delete(b.waiting, name)
			if f.err != nil && !errors.Is(f.err, errClosed) {
				b.fail(name, f.err)
			}
			if b.deferRebuild {
				b.sweepAfter = append(b.sweepAfter, name)
				b.rebuild()
			} else {
				b.rebuild()
				if t := w.tabs[name]; t != nil {
					w.sweep(t) // read for a build that no longer shows it
				}
			}
		})
	}
	return nil, errLoading
}

// landed is the names of the files whose reads landed since the last
// sweep (sweepPending), nil if none or if a landing gave no name (a
// failure, a copy's read): the build they ask for is then whole.
func (b *wsBuffers) landed() []string {
	if len(b.sweepAfter) == 0 || b.unnamed {
		return nil
	}
	return slices.Clone(b.sweepAfter)
}

// sweepPending sweeps files whose async reads landed while deferRebuild was
// active, after the coalesced rebuild has acquired any it needs.
func (b *wsBuffers) sweepPending() {
	if len(b.sweepAfter) == 0 {
		return
	}
	names := b.sweepAfter
	b.sweepAfter, b.unnamed = nil, false
	for _, name := range names {
		if t := b.w.tabs[name]; t != nil {
			b.w.sweep(t)
		}
	}
}

// fail records that name's read failed, saying how to retry: a read for a
// live excerpt or for a copy past the cap alike, so that the cap moving
// reads it neither way again (R59a).
func (b *wsBuffers) fail(name string, err error) {
	again := "open again"
	if b == b.w.rv.code.bufs { // the review pane is not opened again: it is reloaded (R59a)
		again = b.w.keyName(CmdReviewReload)
	}
	b.failed[name] = fmt.Errorf("%w · %s to retry", err, again)
}

// retry ends every failure: the view is opened again (R59a).
func (b *wsBuffers) retry() { clear(b.failed) }

// Release lets go of this multibuffer's hold on path.
func (b *wsBuffers) Release(path string) {
	w := b.w
	name, err := w.rel(path)
	if err != nil || !b.held[name] {
		return
	}
	delete(b.held, name)
	if t := w.tabs[name]; t != nil {
		t.holds--
		w.sweep(t)
	}
}

// Name is the workspace's name of path (rel): the one identity of a file.
// Every document of a multibuffer is keyed by it, so it is never decided
// from a path's text on the UI goroutine (R102 round 2: "C.go:2" and
// "c.go:3" made two documents for one file): a name known as itself, or
// the text of an open tab, at once; any other path is named off the UI
// goroutine first, its excerpts "loading…" meanwhile (ErrLoading), and
// the multibuffer is built again when its name comes.
func (b *wsBuffers) Name(path string) (string, error) {
	w := b.w
	if b == w.rv.code.bufs {
		return w.reviewed(path)
	}
	if w.ids == nil || !w.onUI() {
		return w.rel(path)
	}
	if n, ok := w.ids.Lookup(path); ok {
		return n, nil
	}
	if n, ok := w.ids.Text(path); ok && w.tabs[n] != nil {
		return n, nil // open by this very text (named when it was read): its document
	}
	if w.isLib(path) { // an outside file no name knows: its own real path, as rel names it
		return path, nil
	}
	if r, ok := b.named[path]; ok {
		delete(b.named, path)
		return r.name, r.err
	}
	if !b.naming[path] {
		if b.naming == nil {
			b.naming, b.named = map[string]bool{}, map[string]reviewName{}
		}
		b.naming[path] = true
		w.mu.Lock()
		w.checks++
		w.mu.Unlock()
		w.spawn("naming a multibuffer's file", func() {
			n, err := w.relDisk(path)
			w.postDone(w.checkDone, func(port.Host) {
				delete(b.naming, path)
				b.named[path] = reviewName{name: n, err: err}
				b.unnamed = true // the items of that path: not a file's landing
				b.rebuild()
			})
		})
	}
	return path, errLoading
}

// baseName is the name of a path of the review's base: by its spelling
// alone, for today's disk may hold a link or another case there.
func (w *Workspace) baseName(path string) string {
	if d := w.rv.shown; d != nil && d.Ledger != nil && d.Ledger.ChangeSet != nil && path != "" {
		r, err := filepath.Rel(w.cfg.Root, filepath.Join(d.Ledger.ChangeSet.Dir, filepath.FromSlash(path)))
		if err != nil || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
			return "" // outside the workspace
		}
		return filepath.ToSlash(r)
	}
	return path
}

// reviewed is the name of a path the review gives, from its tree's top:
// the one its load decided (nameChange), without the file system (R102).
func (w *Workspace) reviewed(path string) (string, error) {
	d := w.rv.shown
	if b := w.rv.code.bufs; b != nil && b.namesOf != nil {
		d = b.namesOf // a build of an older document goes on after a newer one landed (keepNames)
	}
	if d != nil && d.Ledger != nil && d.Ledger.ChangeSet != nil && path != "" {
		if r, ok := w.rv.names[d.Ledger][path]; ok {
			return r.name, r.err
		}
		if w.ids == nil {
			path = posixpath.Join(d.Ledger.ChangeSet.Dir, filepath.ToSlash(path))
		} else {
			path = filepath.Join(d.Ledger.ChangeSet.Dir, filepath.FromSlash(path))
		}
	}
	return w.rel(path)
}

// Open is the document of name if the person has it open (mbuf.Buffers):
// in a tab, or with unsaved edits (kept as a tab), without holding it. A
// document only multibuffers hold is not: the cap counts it.
func (b *wsBuffers) Open(name string) *view.Document {
	if t := b.w.tabs[name]; t != nil && (b.w.fileTab(t) != nil || t.doc.Modified()) {
		return t.doc
	}
	return nil
}

// shownLive reports whether a live excerpt of a multibuffer (the review's
// code view among them) is on doc.
func (w *Workspace) shownLive(doc *view.Document) bool {
	for _, p := range w.results() {
		if p.m.Shows(doc) {
			return true
		}
	}
	return w.rv.code.src != nil && w.rv.code.src.Shows(doc)
}

// Copy reads path's bytes on disk for a read-only copy (an item past the
// multibuffer's cap), off the UI goroutine: "loading…" until it lands,
// then the multibuffer is built again and gets the text once.
func (b *wsBuffers) Copy(path string) (string, error) {
	w := b.w
	name, err := w.rel(path)
	if err != nil {
		return "", err
	}
	if err, ok := b.failed[name]; ok { // a failed read, either way, stays failed until retry
		return "", err
	}
	if r := b.copies[name]; r != nil {
		if !r.done {
			return "", errLoading
		}
		delete(b.copies, name)
		if r.err != nil {
			b.fail(name, r.err)
			return "", b.failed[name]
		}
		return r.text, nil
	}
	r := &copyRead{}
	b.copies[name] = r
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return "", errClosed
	}
	w.copying++
	w.mu.Unlock()
	abs := w.storePath(name)
	w.loader("copy read", func() {
		var data []byte
		var err error
		if w.isLib(name) {
			err = libStill(name) // an outside file: still where the lookup found it
		}
		if err == nil {
			data, _, err = w.cfg.Store.Read(w.life, abs)
		}
		end := func() {
			w.mu.Lock()
			w.copying--
			w.mu.Unlock()
		}
		w.mu.Lock()
		if w.closed {
			w.mu.Unlock()
			end()
			return
		}
		w.jobs = append(w.jobs, job{run: func(port.Host) {
			end()
			r.done, r.text, r.err = true, string(data), err
			b.unnamed = true // a copy's text, by path: not a file's landing
			b.rebuild()
		}, abort: end})
		w.mu.Unlock()
		w.wakeUp()
	})
	return "", errLoading
}

// sweep closes t's document if nothing holds it: not the person's tab, no
// multibuffer. One with unsaved edits stays, as a tab. A close's Discard
// all dropped what its prompt named before anything moved (dropText), so a
// dropped document owes nothing here and goes; one it did not name is kept
// shown (R85b).
func (w *Workspace) sweep(t *tab) {
	if w.closed || w.fileTab(t) != nil || w.tabs[t.path] != t || (w.comp != nil && w.comp.tab == t) {
		return
	}
	if t.holds > 0 { // still held, but maybe by no open tab (the closed review's buffers)
		if w.shownBy(t, true, nil) {
			return
		}
		w.keepShown(t)
		return
	}
	// An asked save counts as unsaved changes though the text be the one
	// loaded (cmd-S writes a deleted file again): released, the close would
	// neither wait for it nor have the tab to say it of (R73.1).
	if t == w.cur || t.doc.CloseState().Owed() {
		w.keepShown(t)
		return
	}
	if w.shownLive(t.doc) {
		// holds are counted per file name; a live excerpt with no hold is
		// a bug, and closing would lose what is typed there next
		w.notePanic("sweep", fmt.Sprintf("%s: no hold, but a live excerpt shows it; kept open", t.path), nil)
		return
	}
	w.pollTab(t) // a save that ended since the last poll reaches the review and the comments
	w.navReleased(t.doc.Buf)
	w.clearBg(t.path)
	t.dropChanges()
	delete(w.tabs, t.path)
	w.mu.Lock()
	delete(w.names, t.path)
	w.mu.Unlock()
	w.cfg.Book.Detach(t.path)
	t.ed.Close()
	// nothing holds the document now: its colours and any scan of it go
	// (perf deep dive #9). A file opened again is a new document.
	w.syntax.Forget(t.doc.Buf)
	// closing a document may tidy what saves left (R35): not on the UI
	// goroutine
	w.loader("close of a released file", t.doc.Close)
	w.bookChanged()
}

// dropText is a close's Discard all for t, one of the documents its prompt
// named, still at the revision the person saw: in the answer's delivery,
// before any tab or focus moves, so the close then lets go of what is no
// longer owed (sweep) and nothing it did not name. kept: a hidden holder
// keeps the document after the close (the closed review's): dropHeld.
// Otherwise it is dropped (view.Document.Drop): no save writes it, no
// reload starts, and its close does not wait for what runs on it.
func dropText(t *tab, kept bool) {
	if kept {
		dropHeld(t)
		return
	}
	t.doc.Drop()
}

// dropHeld is a tab's Discard all for a document a hidden holder keeps (the
// closed review's): its text goes back to the file's in the background and
// nobody waits (view.Document.Discard: never written). Anything not clean
// is dropped (a clean file deleted on disk included); a clean one is left
// alone (no read for nothing).
func dropHeld(t *tab) {
	if !docClean(t.doc) {
		t.doc.Discard()
	}
}

// keepShown is the one safety net of R85b per document: a document whose
// unsaved text (or a save still owed) would be shown in no open tab
// becomes a file tab, and says so; never hidden. release calls it for
// every hold let go without a prompt: a results tab refreshed or closed
// (an identical search, dt show replacing excerpts, a fresh lookup
// replacing its list), the review's items dropped by cmd-R, a comment
// box or a file tab gone; and for a document the closed review alone
// still holds.
func (w *Workspace) keepShown(t *tab) {
	if t != w.cur && !t.doc.CloseState().Owed() || w.shownBy(t, true, nil) {
		return
	}
	w.openTab(t)
	if t != w.cur {
		why := "it has unsaved changes"
		if !t.doc.Modified() {
			why = "its save is not done" // in flight or failed (SaveOwed): the text has no changes
		}
		w.say("%s stays open: %s", shortPath(t.path), why)
	}
}

// What a document's text owes the file, and so what Close, Sleep, Dirty,
// every prompt, the tab's dot and the header say of it, is the document's
// one close state (view.CloseState, h13): no path here computes its own.

// undiscardShown ends the discard of every document shown again: the
// person sees it, so its text is theirs (view.Document.Undiscard).
// (The close modal's Discard all discards nothing before its close is
// decided: closemodal.go, dropAll.)
func (w *Workspace) undiscardShown() {
	for _, t := range w.tabs {
		if t.doc.CloseState().Kept == view.KeptDiscarded && w.shownBy(t, true, nil) {
			t.doc.Undiscard()
		}
	}
}

// CloseFile closes the person's tab of path (R82). One with a save still
// owed, or unsaved text a multibuffer or the comment box shows, is not
// closed: its error says why and what to do. One with unsaved text nothing
// else shows is not closed yet: the close modal asks (closing.go;
// errAsking), and so does any close while it is up. A
// multibuffer that shows the file keeps its document (and the excerpts go
// on editing it); opening the file again shows that document.
func (w *Workspace) CloseFile(h port.Host, path string) error {
	w.hostCall("CloseFile")
	return w.closeFile(h, path)
}

// closeFile is CloseFile for the workspace's own calls (no hostCall).
func (w *Workspace) closeFile(h port.Host, path string) error {
	name, err := w.rel(path)
	if err != nil {
		return err
	}
	t := w.tabs[name]
	if known, ok := w.knownTab(path); (t == nil || w.fileTab(t) == nil) && ok && known != name && w.onUI() {
		// not open by this spelling, but a name known says it is another
		// spelling of an open file: which file it names now is the file
		// system's to say, off the UI goroutine (R102); then it is closed
		// as asked, or said not open
		w.mu.Lock()
		w.checks++
		w.mu.Unlock()
		w.spawn("naming a close", func() {
			real, rerr := w.relDisk(path)
			w.postDone(w.checkDone, func(h port.Host) {
				if rerr == nil && real != name && w.tabs[real] != nil && w.fileTab(w.tabs[real]) != nil {
					w.sayClose(w.closeFile(h, real))
					return
				}
				w.say("%s is not open in a tab", display.SafeLine(name))
			})
		})
		return nil
	}
	if t == nil || w.fileTab(t) == nil {
		return fmt.Errorf("%s is not open in a tab", name)
	}
	if w.modal != nil {
		return errAsking // the modal is up: it is answered first
	}
	why, unsaved := w.closeRefusal(t)
	if why != "" {
		return errors.New(why)
	}
	if err := w.closeTabNow(h, t, false); err != nil || !unsaved {
		return err
	}
	return errAsking
}

// closeTabNow closes every view of t (both sides'), or with unsaved text
// has the close modal ask, and closes once it is clean. discard (the
// prompt's Discard all, for t at the revision the person saw) drops t's
// text first, before anything moves (dropText). Closing the last file tab
// restores the empty state (or shows the review if it is open). A side
// shown a closed view shows its right neighbour in the strip, else its
// left; a side left with no tab goes (dropTab).
func (w *Workspace) closeTabNow(h port.Host, t *tab, discard bool) error {
	if discard && !w.shownBy(t, false, nil) { // an open list showing it keeps it, text and all
		dropText(t, t.holds > 0) // no tab of t's is a hold: one left is a hidden holder's
	}
	if _, unsaved := w.closeRefusal(t); unsaved {
		w.askTabClose(h, []string{t.path}, func(h port.Host, drops []Drop) {
			if w.tabs[t.path] == t && w.fileTab(t) != nil {
				w.sayClose(w.closeTabNow(h, t, Dropped(drops, t.doc)))
			}
		})
		return nil
	}
	others := false
	for p := range w.sides {
		for _, v := range w.sides[p].tabs {
			others = others || v.kind == kindFile && v.file != t
		}
	}
	if v := w.fileTab(t); v != nil {
		w.noteClosed(w.whereIs(v), t, v.ed) // for reopen: the view closing first (the one with the keys if two)
	}
	for p := range w.sides {
		for _, v := range slices.Clone(w.sides[p].tabs) {
			if v.kind == kindFile && v.file == t {
				w.tabClosing(v) // before a neighbour is shown: said as closed, not as superseded
			}
		}
	}
	for v := w.fileTab(t); v != nil; v = w.fileTab(t) {
		p := w.whereIs(v)
		if !others && w.viewIn(t, other(p)) == nil {
			wasOnPane := w.kside == p && w.sides[p].cur == v
			wasLastOnSide := len(w.sides[p].tabs) == 1
			t.ed = v.ed // release closes it
			w.dropTab(p, v)
			if wasOnPane && wasLastOnSide && w.twoSides() {
				w.focusSide(h, other(p))
			} else {
				w.syncFocus(h)
			}
			break
		}
		if next := w.neighbour(p, v); v == w.sides[p].cur && next != nil && next.kind == kindFile && p == w.kside {
			if b, ok := w.bgByPath[next.file.path]; ok {
				w.quietly(func() { w.showBg(h, b) })
			} else {
				w.quietly(func() { w.showIn(next.file, p) }) // as any file shown; a close is not a jump (reopen: nav.go); in the side without the keys the neighbour is just shown (dropTab): a close never moves the keys
			}
		}
		if w.viewIn(t, other(p)) != nil {
			w.closeOneView(h, p, v) // the other view's editor is t.ed now
			continue
		}
		t.ed = v.ed // release closes it
		w.dropTab(p, v)
	}
	w.clearBg(t.path) // cmd-alt-O does not open it again
	w.sweep(t)
	h.Invalidate()
	return nil
}

// otherFile is the file tab side p shows when v closes: the nearest to
// it, right first; nil for none.
func (w *Workspace) otherFile(p paneID, v *vtab) *vtab {
	ts := w.sides[p].tabs
	i := slices.Index(ts, v)
	for d := 1; d < len(ts); d++ {
		for _, j := range []int{i + d, i - d} {
			if j >= 0 && j < len(ts) && ts[j].kind == kindFile {
				return ts[j]
			}
		}
	}
	return nil
}

// FileState says how path is held: "tab" (the person's tab), "held" (by
// multibuffers only) or "closed"; with the number of multibuffers.
func (w *Workspace) FileState(path string) (string, int) {
	name, err := w.rel(path)
	if err != nil {
		return "closed", 0
	}
	t := w.tabs[name]
	switch {
	case t == nil:
		return "closed", 0
	case w.fileTab(t) != nil:
		return "tab", t.holds
	}
	return "held", t.holds
}

// knownTab is the name of the open file a spelling is known to name
// (Names.Known: unchecked), if a tab of it is open.
func (w *Workspace) knownTab(path string) (string, bool) {
	if w.ids == nil {
		return "", false
	}
	n, ok := w.ids.Known(path)
	if !ok || w.tabs[n] == nil {
		return "", false
	}
	return n, true
}

// DocumentOf is the open document of path, or nil.
func (w *Workspace) DocumentOf(path string) *view.Document {
	w.hostCall("DocumentOf")
	return w.documentOf(path)
}

// documentOf is DocumentOf for the workspace's own calls (no hostCall).
func (w *Workspace) documentOf(path string) *view.Document {
	name, err := w.rel(path)
	if err != nil {
		return nil
	}
	if t := w.tabs[name]; t != nil {
		return t.doc
	}
	// another spelling of an open file (a link beside it, another case):
	// the names known, a question about what is open (R102: no disk here)
	if n, ok := w.knownTab(path); ok {
		return w.tabs[n].doc
	}
	return nil
}

// discarding reports whether d's text is discarded (its close state).
func (w *Workspace) discarding(d *view.Document) bool {
	return d.CloseState().Kept == view.KeptDiscarded
}
