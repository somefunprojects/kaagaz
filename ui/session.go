package ui

import (
	"maps"
	"slices"
	"strings"

	"github.com/somefunprojects/kaagaz/text/rope"
	"github.com/somefunprojects/kaagaz/view"
)

// ---------------------------------------------------------------- tabs kept across a restart
//
// A host that keeps state (embed's Options.StateDir) saves the person's
// tabs with TabsState and puts them back with Config.Reserve (their places
// in the strip), Load (each file), then PutBack (each caret and scroll).
// This file and embed/session.go are the whole of it: a change to the
// tabs (two sides) adds its fields here.

// TabState is one tab as a session keeps it.
type TabState struct {
	Path string `json:"path"` // under Root, slash-separated
	Line int    `json:"line"` // the caret's line, from 0
	Col  int    `json:"col"`  // the caret's byte in its line
	Top  int    `json:"top"`  // the first line shown
	// Text is the caret's line (its first maxKeptLine bytes): where the
	// file changed since, the caret goes to the nearest line that reads
	// the same.
	Text string `json:"text,omitempty"`
}

// SideState is a row of tabs and the one shown: the file side's (tabs-a;
// results tabs are not kept, the review tab is always there).
type SideState struct {
	Tabs   []TabState `json:"tabs"`
	Active int        `json:"active"` // index into Tabs; -1: none
}

const (
	maxKeptLine = 200 // bytes of the caret's line kept to find it again
	findWithin  = 40  // lines above and below the saved line searched for it
)

// reserve gives the names their places, 1.., before any other is taken
// (New).
func (w *Workspace) reserve(names []string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, n := range names {
		if _, ok := w.kept[n]; ok {
			continue
		}
		if w.kept == nil {
			w.kept = map[string]uint64{}
		}
		w.order++
		w.kept[n] = w.order
	}
}

// TabsState is the person's file tabs as a session keeps them, a side
// each: the first, then the second if there is one (job D). Each view's
// caret and scroll are its own. UI goroutine (or the workspace's only
// goroutine once its view is gone: embed's close).
func (w *Workspace) TabsState() []SideState {
	var out []SideState
	for p := range w.sides {
		if p == int(paneRight) && !w.twoSides() {
			break
		}
		side := SideState{Active: -1}
		for _, v := range w.sideFiles(paneID(p)) {
			if w.isLib(v.file.path) {
				continue // an outside file is not kept: a lookup opens it again
			}
			snap := v.file.doc.Buf.Snapshot().Text()
			head := min(v.ed.Selections().Main().Head, snap.Len())
			at := snap.OffsetToPoint(head)
			if v == w.sides[p].cur {
				side.Active = len(side.Tabs)
			}
			side.Tabs = append(side.Tabs, TabState{Path: v.file.path, Line: at.Line, Col: at.Col, Top: v.ed.TopLine(), Text: keptLine(snap, at.Line)})
		}
		out = append(out, side)
	}
	return out
}

// SidesLayout is how the sides stand, as a session keeps it (job D): the second
// side below, the first side's share, the side the review's tab is in (or
// was last in, closed).
type SidesLayout struct {
	Bottom     bool
	Share      float32
	ReviewSide int
	// ReviewClosed: the person closed the review's tab (it stays closed);
	// ReviewIndex: open, its place in its side's strip, as the number of
	// kept (file) tabs before it.
	ReviewClosed bool
	ReviewIndex  int
}

// LayoutState is the sides' layout now. UI goroutine.
func (w *Workspace) LayoutState() SidesLayout {
	l := SidesLayout{Bottom: w.bottom, Share: w.split, ReviewSide: 1, ReviewClosed: true}
	if w.reviewAt == paneLeft {
		l.ReviewSide = 0
	}
	if v := w.reviewTab(); v != nil {
		p := w.whereIs(v)
		l.ReviewSide, l.ReviewClosed, l.ReviewIndex = int(p), false, w.filesBefore(p, v)
	}
	return l
}

// filesBefore is how many file tabs are before v in side p's strip.
func (w *Workspace) filesBefore(p paneID, v *vtab) int {
	n := 0
	for _, t := range w.sides[p].tabs {
		if t == v {
			break
		}
		if t.kind == kindFile && t != w.emptyTab {
			n++
		}
	}
	return n
}

// putReview puts the review's tab back as l keeps it (PutSides): closed,
// or in its side at its place among the file tabs there. Which tab a side
// shows does not change.
func (w *Workspace) putReview(l SidesLayout) {
	v := w.reviewTab()
	if v == nil {
		return
	}
	p := paneID(min(max(l.ReviewSide, 0), 1))
	if l.ReviewClosed {
		w.closeReviewNow(nopHost{}, w.whereIs(v), v)
		if p == paneLeft || w.twoSides() {
			w.reviewAt = p
		}
		return
	}
	if p == paneRight && !w.twoSides() {
		return // its side is not there: it stays where it is
	}
	from := w.whereIs(v)
	if from == p && w.filesBefore(p, v) == l.ReviewIndex {
		return
	}
	s := &w.sides[from]
	s.tabs = deleteTab(s.tabs, v)
	if s.cur == v {
		s.cur = w.neighbourIn(s.tabs, v)
		s.crumbBack = 0
	}
	v.order = w.nextOrder()
	if files := w.sideFiles(p); l.ReviewIndex < len(files) {
		v.order = files[max(l.ReviewIndex, 0)].order // before that tab: addTab puts it first of its order
	}
	w.addTab(p, v)
	if w.sides[p].cur == nil {
		w.sides[p].cur, w.sides[p].crumbBack = v, 0
	}
	w.reviewAt = p
	w.settle()
}

// PutSides puts the second side back after a restart, once its files are
// tabs (embed's reopen): each of second's files is moved there, or shown
// there too if first (the first side's kept files) has it; its caret and
// scroll put back as PutBack does; the review to its side; then the
// layout. A file not open, or the first side's last tab, stays where it
// is. The review's tab: closed if it was, else to its side and place
// (putReview). UI goroutine.
func (w *Workspace) PutSides(first []string, second SideState, l SidesLayout) {
	keys := w.kside // the carries below move no keys: PutKeysSide, last, puts the saved side
	defer func() {
		if s := w.sideOf(keys); s != nil && len(s.tabs) > 0 && w.kside != keys {
			w.kside = keys
			w.settle()
			w.syncFocus(nopHost{})
		}
	}()
	if v := w.reviewTab(); v != nil && w.touches == 0 && !l.ReviewClosed && l.ReviewSide == 0 && w.whereIs(v) != paneLeft {
		w.carry(v, paneLeft) // first, so the first side keeps a tab while its files go to the second: one pass, as saved
	}
	var shown *vtab
	for i, ts := range second.Tabs {
		t := w.tabs[ts.Path]
		if t == nil || w.fileTab(t) == nil || w.viewIn(t, paneRight) != nil {
			continue
		}
		var v *vtab
		fresh := slices.Contains(first, ts.Path) // a view made now from the first's place, else the file's view carried as it is
		if o := w.viewIn(t, paneLeft); fresh {
			v = w.secondView(t, o, paneRight)
		} else if o != nil && len(w.sides[paneLeft].tabs) > 1 {
			v = w.carry(o, paneRight)
		}
		if v == nil {
			continue
		}
		putBack(v.ed, t.doc, ts, fresh) // a carried view yields to a host's lines or the person, as PutBack
		if i == second.Active || shown == nil {
			shown = v
		}
	}
	if shown != nil {
		w.setCur(paneRight, shown)
	}
	if w.touches == 0 { // the person acted first: his layout of the review wins
		w.putReview(l)
	}
	if w.twoSides() {
		w.bottom = l.Bottom
		if l.Share >= 0.15 && l.Share <= 0.85 {
			w.split = l.Share
		}
	}
	w.settle()
	w.changed()
}

// KeysSide is the side with the keys as a session keeps it: 0 the first,
// 1 the second (job A's: the files, the review). UI goroutine.
func (w *Workspace) KeysSide() int { return int(w.kside) }

// PutKeysSide gives side i the keys back after a restart, unless anything
// placed them since New (a host's Open, dt open, quick open, a command) or
// the person acted (any key, typing, press or scroll): theirs wins. It
// moves the workspace's keys between its sides, never the host's keyboard.
// UI goroutine.
func (w *Workspace) PutKeysSide(i int) {
	p := paneLeft
	if i == 1 && w.twoSides() {
		p = paneRight
	}
	if w.touches != 0 || w.placed || p == w.kside {
		return
	}
	w.focusSide(nopHost{}, p)
	w.changed()
}

// PutBack puts a kept tab's caret and scroll back, if its file is a tab
// that no one has moved in yet (caret at the start, top line shown): a host's
// Open with lines, or the person, came first and wins. Where the file
// changed since, the caret goes to the nearest line within findWithin
// that reads as its line did, else to its line number clamped; the scroll
// moves with it. UI goroutine. It reports whether it put anything back.
func (w *Workspace) PutBack(s TabState) bool {
	t, ok := w.tabs[s.Path]
	if !ok || w.fileTab(t) == nil || t.placed {
		return false
	}
	if !putBack(t.ed, t.doc, s, false) {
		return false
	}
	w.changed()
	return true
}

// putBack is PutBack on one view's editor; fresh: a view just made (its
// caret is the first view's), put back whatever it shows.
func putBack(ed *view.Editor, doc *view.Document, s TabState, fresh bool) bool {
	sel := ed.Selections()
	if !fresh && (len(sel.Ranges()) != 1 || sel.Main().Head != 0 || sel.Main().Anchor != 0 || ed.TopLine() != 0) {
		return false
	}
	text := doc.Buf.Snapshot().Text()
	n := text.LineCount()
	line := max(0, min(s.Line, n-1))
	for d := 0; d <= findWithin && s.Text != ""; d++ { // the nearest line that reads the same (an empty one says too little)
		if i := s.Line - d; i >= 0 && i < n && keptLine(text, i) == s.Text {
			line = i
			break
		}
		if i := s.Line + d; i >= 0 && i < n && keptLine(text, i) == s.Text {
			line = i
			break
		}
	}
	col := max(0, min(s.Col, text.LineLen(line)))
	ed.PutBack(text.LineStart(line)+col, s.Top+line-s.Line)
	return true
}

// keptLine is what a session keeps of line i of text: its first
// maxKeptLine bytes, cut at a character.
func keptLine(text rope.Rope, i int) string {
	from := text.LineStart(i)
	l := text.Slice(from, text.ClipOffset(from+min(text.LineLen(i), maxKeptLine+1), rope.Right)).String()
	if len(l) > maxKeptLine {
		l = strings.ToValidUTF8(l[:maxKeptLine], "")
	}
	return l
}

// Say puts line in the hint strip, as the workspace's own notes are (a
// host's one-line message: what a session could not put back). UI
// goroutine.
func (w *Workspace) Say(line string) {
	w.say("%s", line)
	w.changed()
}

// LastingNote is Message, unless that is a request's progress line
// ("opening …"), which the request takes away when it ends. UI goroutine.
func (w *Workspace) LastingNote() string {
	if w.noteOwner != nil && w.msg == w.note {
		return ""
	}
	return w.msg
}

// typedBox is the open comment box's document and the draft text it began
// with.
type typedBox struct {
	doc  *view.Document
	orig string
}

// UnsavedNow lists the open files whose text is not saved, read from the
// documents themselves (not from the last frame), and reports whether the
// comment box holds typing that is not a draft yet. Any goroutine.
func (w *Workspace) UnsavedNow() (files []string, typing bool) {
	w.mu.Lock()
	docs := maps.Clone(w.names)
	w.mu.Unlock()
	for name, d := range docs {
		if d.CloseState().Pending() {
			files = append(files, name)
		}
	}
	slices.Sort(files)
	if b := w.boxDoc.Load(); b != nil {
		text := strings.TrimSpace(b.doc.Buf.Snapshot().Text().String())
		typing = text != "" && text != strings.TrimSpace(b.orig)
	}
	return files, typing
}

// EndReserve drops the places Config.Reserve kept that no tab took (a
// file gone): from now every tab goes where its open puts it.
func (w *Workspace) EndReserve() {
	w.mu.Lock()
	w.kept = nil
	w.mu.Unlock()
}

// NotKept is the comment being typed that could not be kept as a draft,
// and why (its text is in the log); nil if none. Close keeps the comment
// box's text as a draft: read it after Close, where no strip is left to
// say it.
// Any goroutine: a close that gives up waiting reads it while the
// workspace's close goes on.
func (w *Workspace) NotKept() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.notKept
}

// ComposerText is the comment box's text as its document holds it, and
// whether the box is open. UI goroutine (scripts, tests).
func (w *Workspace) ComposerText() (string, bool) {
	if w.comp == nil {
		return "", false
	}
	return w.comp.doc.Buf.Snapshot().Text().String(), true
}

// FileState is one open document's close state (view.CloseState), for a
// host's close: what to ask the person, what SaveAll saves, what blocks
// Close.
type FileState struct {
	Path  string
	Doc   *view.Document
	State view.CloseState
}

// Clean reports whether nothing of the file stands between it and a close:
// its text is the file's (or discarded), nothing runs on it, and it has no
// unmerged disk conflict.
// Unsaved reports whether closing the file now would lose text or need
// the person's decision: unsaved text, a save whose outcome is not known
// (under way, asked behind what runs, in doubt), a failed save, or a disk
// conflict. A clean document whose only flight brings the disk's text in
// (a merge of a change on disk, a reload, a discard's reload) is not: the
// disk already holds that text, so an agent's edit never makes a file
// "unsaved" (State, Unsaved, the dot). It is still not Clean: a close's
// check waits for it (R98: nothing changes a buffer after the check).
func (f FileState) Unsaved() bool {
	if f.Clean() {
		return false
	}
	s := f.State
	bringing := (s.Kept == view.KeptClean || s.Kept == view.KeptDiscarded) && !s.DiskConflict && s.Flight != view.FlightSave && !s.Writing
	return !bringing
}

// DiscardedOverSave reports whether the person discarded the text while a
// save of it was under way (R97): the close that discarded it may go on
// over that save.
func (f FileState) DiscardedOverSave() bool {
	// the save it was discarded over gave up the flight when it was
	// retired (R106); what runs now is its discard's reload, or nothing
	return f.State.Kept == view.KeptDiscarded && f.State.Flight != view.FlightNone
}

func (f FileState) Clean() bool {
	return (f.State.Kept == view.KeptClean || f.State.Kept == view.KeptDiscarded) && f.State.Flight == view.FlightNone && !f.State.DiskConflict
}

// CloseStates lists every open document's close state, sorted by path: the
// one source (h13, R95) a close reads, the standalone window's modal close
// included. Any goroutine.
func (w *Workspace) CloseStates() []FileState {
	w.mu.Lock()
	docs := maps.Clone(w.names)
	w.mu.Unlock()
	out := make([]FileState, 0, len(docs))
	for name, d := range docs {
		out = append(out, FileState{Path: name, Doc: d, State: d.CloseState()})
	}
	slices.SortFunc(out, func(a, b FileState) int { return strings.Compare(a.Path, b.Path) })
	return out
}
