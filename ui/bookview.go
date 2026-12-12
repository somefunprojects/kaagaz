package ui

import (
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/rope"
	"github.com/somefunprojects/kaagaz/view"
	"maps"
	"slices"
)

// The workspace's view of the Book (DECISIONS 2, and the cost rule).
//
// Book.List places each comment by mapping its marker through every edit
// since the marker was stamped: its cost grows with the unsaved history.
// So the workspace calls it only when the Book changes (bookChanged, or a
// change noticed by poll), never because the text changed. Between those,
// each comment's range is carried from the revision it was last placed at
// to the revision being painted, through the edits in between only, and
// kept (stamp): per edit and per frame the work is O(comments × new edits),
// whatever the length of the history.

// stamp is a range placed at a revision.
type stamp struct {
	rev  buffer.Rev
	a, b int
}

// at carries s to snap's revision, through the edits since s.rev only, and
// keeps the result. It reports false if the range cannot be placed there.
func (s *stamp) at(snap *buffer.Snapshot) (a, b int, ok bool) {
	n := snap.Text().Len()
	switch r := snap.Rev(); {
	case r == s.rev:
		a, b = s.a, s.b
	case r > s.rev:
		var e1, e2 error
		a, e1 = snap.Resolve(buffer.Stamped{Rev: s.rev, Off: s.a, Bias: rope.Right})
		b, e2 = snap.Resolve(buffer.Stamped{Rev: s.rev, Off: s.b, Bias: rope.Left})
		if e1 != nil || e2 != nil {
			return 0, 0, false
		}
		s.rev, s.a, s.b = r, a, b
	default:
		// A snapshot older than the stamp (painted while a later one was
		// placed): paint where it is now, for this one frame.
		a, b = s.a, s.b
	}
	// Offsets of another revision (the default case above, or a Book
	// stamp from before a merge) may fall inside a character of this
	// text: snap them to its boundaries, or a slice of the range panics
	// (gutter-marks, 1 run in 200: "range splits a UTF-8 sequence").
	text := snap.Text()
	a = text.ClipOffset(max(0, min(a, n)), rope.Left)
	b = max(a, text.ClipOffset(min(b, n), rope.Right))
	return a, b, true
}

// bookView is the comment list as Book.List gave it at version ver, and the
// ranges carried since.
type bookView struct {
	ver   uint64
	valid bool
	fp    [2]int // what poll compares to notice a change made behind ui's back
	list  []comments.View
	at    map[comments.ID]*stamp
	// base is Book.ListBase as of the same change (baseList), read when
	// first asked for
	base     []comments.View
	baseRead bool
	// all is list followed by base (trayList), made when first asked for
	all   []comments.View
	allOK bool
}

// bookChanged says the Book was changed: the next commentList reads it
// again. Safe from any goroutine.
func (w *Workspace) bookChanged() {
	w.bookVer.Add(1)
	w.wakeUp()
}

// BookChanged tells the workspace that the Book was changed by other code
// than the workspace and its outbox (a script, a test); cmd-R does too.
func (w *Workspace) BookChanged() { w.bookChanged() }

// bookPrint is cheap and changes when a comment is added or removed (a
// marker more or less in an open file) or a batch is sealed, by anyone.
func (w *Workspace) bookPrint() [2]int {
	m := 0
	for _, t := range w.tabs {
		m += t.doc.Buf.Snapshot().Markers().Len()
	}
	return [2]int{len(w.cfg.Book.Batches()), m}
}

// noticeBook runs in poll: a change of the Book made behind the
// workspace's back is read at the next commentList.
func (w *Workspace) noticeBook() {
	if w.bv.valid && w.bookPrint() != w.bv.fp {
		w.bv.valid = false
	}
	w.noticeRestores()
}

// noticeRestores reads the Book again (bookChanged) after an entry that
// put text back (an undo, a redo, a moved line: buffer.Entry.Restores):
// the comments on that text are back on it in the Book (marker.Through),
// which carrying ranges by position (stamp) cannot see. Such entries are
// few; every other edit still costs the list nothing (the cost rule).
func (w *Workspace) noticeRestores() {
	if w.restoreSeen == nil {
		w.restoreSeen = map[*buffer.Buffer]buffer.Rev{}
	}
	changed := false
	for _, t := range w.tabs {
		b := t.doc.Buf
		snap := b.Snapshot()
		from, ok := w.restoreSeen[b]
		w.restoreSeen[b] = snap.Rev()
		if !ok || from >= snap.Rev() {
			continue
		}
		for e := range snap.Entries(from) {
			if len(e.Restores) > 0 {
				changed = true
				break
			}
		}
	}
	if len(w.restoreSeen) > len(w.tabs) { // a tab closed
		for b := range w.restoreSeen {
			if !slices.ContainsFunc(slices.Collect(maps.Values(w.tabs)), func(t *tab) bool { return t.doc.Buf == b }) {
				delete(w.restoreSeen, b)
			}
		}
	}
	if changed {
		w.bookChanged()
	}
}

// commentList is every comment, in creation order, as of the last change
// of the Book. Its ranges are of the revision Book.List placed them at:
// place carries them on.
func (w *Workspace) commentList() []comments.View {
	v := w.bookVer.Load()
	if !w.bv.valid || w.bv.ver != v {
		w.bv = bookView{ver: v, valid: true, fp: w.bookPrint(), list: w.cfg.Book.List(""), at: map[comments.ID]*stamp{}}
		w.bookReads++
	}
	return w.bv.list
}

// baseList is every comment on removed lines (Book.ListBase), as of the
// last change of the Book. Their ranges are of the base text attached for
// their path (attachBases), never of a buffer.
func (w *Workspace) baseList() []comments.View {
	w.commentList()
	if !w.bv.baseRead {
		list := w.cfg.Book.ListBase("")
		attached := false
		if w.rv.shown != nil {
			for i := range list {
				if list[i].Status == comments.Unchecked && w.attachBasePath(list[i].Path) {
					attached = true
				}
			}
		}
		if attached {
			list = w.cfg.Book.ListBase("")
		}
		w.bv.base, w.bv.baseRead, w.bv.allOK = list, true, false
	}
	return w.bv.base
}

// trayList is every comment the tray can list: those on the files' text,
// then those on removed lines. A comment that will be sent has a row here
// whatever the panes show (a comment on removed lines has its mark only
// while the code view shows those lines as removed).
func (w *Workspace) trayList() []comments.View {
	list, base := w.commentList(), w.baseList()
	if len(base) == 0 {
		return list
	}
	if !w.bv.allOK {
		w.bv.all, w.bv.allOK = slices.Concat(list, base), true
	}
	return w.bv.all
}

// placeless reports whether v is a draft whose place is the tray: one
// inside a fold of the review pane (foldOf), or a comment on removed lines
// that the pane does not show as removed rows now (the change no longer
// removes them, or the pane is covered). Its row is never left out (trayPick).
func (w *Workspace) placeless(v *comments.View) bool {
	if v.State != comments.Open {
		return false
	}
	if w.foldOf(v) != nil {
		return true
	}
	if _, folded := w.foldedFileOf(v.Path); folded {
		return true // its file folded to its head row (piece 10): shown nowhere
	}
	if v.Base == nil {
		return false
	}
	if w.reviewCode() == nil || v.Status == comments.Orphaned || v.Status == comments.Unchecked {
		return true
	}
	snap := w.rv.code.src.Current()
	id, ok := snap.BaseHome(v.Path, v.Start)
	return !ok || snap.PathOf(id) == "" // in a hidden section or read-only copy: editable via stray composer (R75)
}

// hiddenBase reports whether base comment v is shown nowhere because its
// section is hidden, or is being shown for it (jumpToBase): it has a
// place, once its section is built, so it is "removed" (not "base line")
// and a press goes there, never to a stray composer.
func (w *Workspace) hiddenBase(v *comments.View) bool {
	if v.Base == nil {
		return false
	}
	if w.rv.jumpAfter == v.ID {
		return true
	}
	if _, folded := w.foldedFileOf(v.Path); folded {
		return true // its file folded: a press opens it (jumpToBase, piece 10)
	}
	_, hidden := w.hiddenSectionOf(v.Path)
	return hidden
}

// foldOf is the folded item that v's mark in the code view is inside, or
// nil: the item is found as the mark's is (BaseHome, Home).
func (w *Workspace) foldOf(v *comments.View) *reviewdoc.Item {
	cv := &w.rv.code
	if len(cv.fold) == 0 || w.reviewCode() == nil {
		return nil
	}
	snap := cv.src.Current()
	var id view.ItemID
	var ok bool
	if v.Base != nil {
		if v.Status == comments.Orphaned || v.Status == comments.Unchecked {
			return nil // it has no mark
		}
		id, ok = snap.BaseHome(v.Path, v.Start)
	} else if t := w.tabs[v.Path]; t != nil {
		bs := t.doc.Buf.Snapshot()
		text := bs.Text()
		a, b, placed := w.place(v, bs)
		if !placed { // its text is gone: the mark is at its last known line
			line := max(v.Now.First, v.Anchor.Lines.First)
			a = text.LineStart(max(0, min(line-1, text.LineCount()-1)))
			b = a
		}
		first, last := rangeLines(text, a, b)
		id, _, _, ok = snap.Home(v.Path, bs, first, last)
	}
	if !ok {
		return nil
	}
	if it := snap.ItemOf(id); it != nil && cv.fold[it.Content] {
		return it
	}
	return nil
}

// trayPick is the rows of list the tray shows, at most n of them, oldest
// first: the newest ones and always the selected one; before either, the
// drafts that have no other place on the screen (placeless), newest first.
func (w *Workspace) trayPick(list []comments.View, n int) []int {
	n = max(0, min(n, len(list)))
	var must []int
	for i := len(list) - 1; i >= 0 && len(must) < n; i-- {
		if w.placeless(&list[i]) {
			must = append(must, i)
		}
	}
	first := max(0, len(list)-n)
	for i, v := range list {
		if v.ID == w.traySel && i < first {
			first = i
		}
	}
	pick := make([]int, 0, n)
	for i := first; i < len(list) && len(pick) < n; i++ {
		pick = append(pick, i)
	}
	// a placeless draft outside that window takes the place of the oldest
	// row that is neither one nor the selected one
	for _, m := range must {
		if slices.Contains(pick, m) {
			continue
		}
		for k, i := range pick {
			if list[i].ID != w.traySel && !slices.Contains(must, i) {
				pick[k] = m
				break
			}
		}
	}
	slices.Sort(pick)
	return pick
}

// paintable reports whether a comment of the list has a range in its file.
// A comment on removed lines has none: its range is in the base.
func paintable(v *comments.View) bool {
	return v.Base == nil && v.Status != comments.Orphaned && v.Status != comments.Unchecked
}

// place returns where comment v (an element of commentList) is in snap, a
// snapshot of its file's buffer.
func (w *Workspace) place(v *comments.View, snap *buffer.Snapshot) (a, b int, ok bool) {
	if !paintable(v) {
		return 0, 0, false
	}
	s := w.bv.at[v.ID]
	if s == nil {
		s = &stamp{rev: buffer.Rev(v.Rev), a: v.Start, b: v.End}
		w.bv.at[v.ID] = s
	}
	if r := snap.Rev(); r > s.rev {
		w.carried += int(r - s.rev) // edits walked: the cost tests count them
	}
	a, b, ok = s.at(snap)
	if ok && a == b && v.End > v.Start {
		ok = false // its text was deleted since
	}
	if ok && v.Anchor.Line {
		// A comment on an empty line: that line's break is its text. Its
		// place is a point; carried by position it would stay where the
		// line was, on the next line, once the line is gone. It is placed
		// only on an empty line, as the Book says (comments: lost).
		text := snap.Text()
		l := text.OffsetToPoint(a).Line
		ok = text.LineStart(l) == a && text.LineEnd(l) == a
	}
	return a, b, ok
}

// nowOf returns the 1-based first line of comment v now and whether its
// text is still the text commented on, for the tray. Files not open keep
// what the Book said.
func (w *Workspace) nowOf(v *comments.View) (line int, status comments.AnchorStatus) {
	line, status = max(v.Now.First, v.Anchor.Lines.First), v.Status
	t := w.tabs[v.Path]
	if t == nil || !paintable(v) {
		return line, status
	}
	snap := t.doc.Buf.Snapshot()
	a, b, ok := w.place(v, snap)
	if !ok {
		return line, comments.Orphaned
	}
	text := snap.Text()
	line = text.OffsetToPoint(a).Line + 1
	if !v.Anchor.Truncated() {
		if b-a == v.Anchor.QuoteLen && text.Slice(a, b).String() == v.Anchor.Quote {
			status = comments.Current
		} else {
			status = comments.Changed
		}
	}
	return line, status
}
