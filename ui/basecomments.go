package ui

import (
	"github.com/somefunprojects/kaagaz/internal/display"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/decor"
)

// Comments on removed lines (the base side; comments.AddBase). The review
// pane's code view shows a change's removed lines as rows above the line
// where they were (view.RowBlock). A press on such a row opens the comment
// box on that removed line (shift-press on another row of the same run
// while it is open: on the rows between); the comment names the review's
// base (reviewdoc.Doc.Scope, its label from Doc.BaseLabel) and its range
// is in the base file's bytes (reviewdoc.Item.BaseFile). Like any comment
// (R33) it shows as a gutter mark on its first removed row and its words
// in a box, closed until the mark is pressed: under the removed rows, above
// the line they were removed before. Where it is comes from the Book
// (ListBase), against the base the review shows now (AttachBase, at every
// build of the code view).
//
// The comment box is the file tab's, as for every comment: it opens under
// the line above the removed rows' place in the file.

// attachBases gives the Book the base files of doc that actually have base
// comments, so that comments on removed lines are placed in what the review
// shows without hashing and building ropes for thousands of files that have
// no base comments. Once per document.
func (w *Workspace) attachBases(doc *reviewdoc.Doc) {
	if doc == nil || doc == w.baseDoc || w.cfg.Book == nil {
		return
	}
	w.baseDoc = doc
	w.baseAttached = nil
	baseComments := w.cfg.Book.ListBase("")
	if len(baseComments) == 0 {
		return
	}
	need := make(map[string]bool, len(baseComments))
	stale := make(map[string]bool)
	for _, v := range baseComments {
		need[v.Path] = true
		if v.NowBase != doc.Scope {
			stale[v.Path] = true
		}
	}
	w.baseAttached = make(map[string]bool, len(need))
	for _, it := range doc.Items {
		path, text, ok := it.BaseFile()
		path = w.baseName(path)
		if !ok || path == "" || !need[path] || w.baseAttached[path] || !utf8.Valid(text) {
			continue
		}
		w.baseAttached[path] = true
		if _, err := w.cfg.Book.AttachBase(path, doc.Scope, string(text)); err != nil {
			continue // a path the Book refuses has no comments to place
		}
	}
	for path := range need {
		if !w.baseAttached[path] {
			if stale[path] {
				_ = w.cfg.Book.DetachBase(path)
			}
			w.baseAttached[path] = true // checked for doc; absent from doc.Items
		}
	}
	// only the base side is read again: the file comments' places, carried
	// through the buffers' edits, stay (bookChanged would walk them all)
	w.bv.baseRead, w.bv.allOK = false, false
	w.wakeUp()
}

// attachMade is attachBases after a reload's patch of the code view from
// old to doc: the base files of the items it made (the others' are
// attached already).
func (w *Workspace) attachMade(old, doc *reviewdoc.Doc, made []*reviewdoc.Item) {
	if w.cfg.Book == nil || w.baseDoc == nil || w.baseDoc != old && w.baseDoc != doc {
		return // never attached for the document before: attachBases does it whole at the next build
	}
	w.baseDoc = doc
	baseComments := w.cfg.Book.ListBase("")
	if len(baseComments) == 0 {
		return
	}
	need := make(map[string]bool, len(baseComments))
	for _, v := range baseComments {
		need[v.Path] = true
	}
	if w.baseAttached == nil {
		w.baseAttached = map[string]bool{}
	}
	attached := false
	for _, it := range made {
		path, text, ok := it.BaseFile()
		path = w.baseName(path)
		if !ok || path == "" || !need[path] || w.baseAttached[path] || !utf8.Valid(text) {
			continue
		}
		w.baseAttached[path] = true
		if _, err := w.cfg.Book.AttachBase(path, doc.Scope, string(text)); err == nil {
			attached = true
		}
	}
	if attached {
		w.bv.baseRead, w.bv.allOK = false, false
		w.wakeUp()
	}
}

// attachBasePath attaches the base file of a single path on demand (when
// creating or placing a comment on a removed line of a file whose base was
// skipped because it had no base comments at load time).
func (w *Workspace) attachBasePath(path string) bool {
	doc := w.rv.shown
	if doc == nil || w.cfg.Book == nil || path == "" {
		return false
	}
	attached := false
	if w.baseDoc != doc {
		w.attachBases(doc)
		attached = w.baseAttached[path]
	}
	if w.baseAttached[path] {
		return attached
	}
	if w.baseAttached == nil {
		w.baseAttached = map[string]bool{}
	}
	w.baseAttached[path] = true
	for _, it := range doc.Items {
		bp, text, ok := it.BaseFile()
		if !ok || w.baseName(bp) != path || !utf8.Valid(text) {
			continue
		}
		if _, err := w.cfg.Book.AttachBase(path, doc.Scope, string(text)); err == nil {
			w.bv.baseRead, w.bv.allOK = false, false
			return true
		}
		return false
	}
	return false
}

// baseBlocks is the runs of removed lines text item id of the code view
// shows, in snap.
func (w *Workspace) baseBlocks(id view.ItemID, snap *buffer.Snapshot) []reviewcomp.BaseBlock {
	return w.rv.code.src.Current().BaseBlocks(id, snap)
}

// baseIn is the comments on removed lines placed in block b, those not
// resolved, in creation order.
func (w *Workspace) baseIn(b *reviewcomp.BaseBlock) []*comments.View {
	var out []*comments.View
	list := w.baseList()
	for i := range list {
		v := &list[i]
		if v.Path != b.Path || v.State == comments.Resolved || v.Status == comments.Orphaned || v.Status == comments.Unchecked {
			continue
		}
		if _, ok := b.RowOf(v.Start); ok {
			out = append(out, v)
		}
	}
	return out
}

// baseCommented reports whether a comment on removed lines with a mark
// (baseIn's) starts in bytes [start, end) of base file path.
func (w *Workspace) baseCommented(path string, start, end int) bool {
	list := w.baseList()
	for i := range list {
		v := &list[i]
		if v.Path == path && v.Start >= start && v.Start < end && v.State != comments.Resolved && v.Status != comments.Orphaned && v.Status != comments.Unchecked {
			return true
		}
	}
	return false
}

// baseMarks is the gutter marks of the comments on removed lines that text
// item id shows: beside the removed row each starts on.
func (w *Workspace) baseMarks(id view.ItemID, snap *buffer.Snapshot) []decor.Mark {
	var out []decor.Mark
	for _, b := range w.baseBlocks(id, snap) {
		for _, v := range w.baseIn(&b) {
			row, _ := b.RowOf(v.Start)
			shape, col := markLook(&w.th, v, v.Status)
			out = append(out, decor.Mark{Block: b.Key, Row: row, Shape: shape, Color: col,
				Active: w.activeComment(v.ID) || w.box.open[v.ID], ID: string(v.ID)})
		}
	}
	return out
}

// baseGroup is the comments on one range of removed lines.
type baseGroup struct {
	start, end int
	members    []*comments.View
}

func baseGroups(ms []*comments.View) []baseGroup {
	var out []baseGroup
	for _, v := range ms {
		j := slices.IndexFunc(out, func(g baseGroup) bool { return g.start == v.Start && g.end == v.End })
		if j < 0 {
			out = append(out, baseGroup{start: v.Start, end: v.End})
			j = len(out) - 1
		}
		out[j].members = append(out[j].members, v)
	}
	return out
}

// baseBoxes is the open boxes of comments on removed lines that text item
// id shows: under the removed rows, above the line they were removed
// before.
func (w *Workspace) baseBoxes(id view.ItemID, snap *buffer.Snapshot, width float32) []view.Box {
	if w.shaper == nil || len(w.box.open) == 0 {
		return nil
	}
	var out []view.Box
	for _, b := range w.baseBlocks(id, snap) {
		for _, g := range baseGroups(w.baseIn(&b)) {
			if !slices.ContainsFunc(g.members, func(v *comments.View) bool { return w.box.open[v.ID] }) {
				continue
			}
			side := w.boxSide(paneRight)
			parts, h := w.boxParts(side, g.members, width)
			for i := range parts {
				parts[i].draft = false // not edited in place (DECISIONS.md, removed lines)
			}
			out = append(out, view.Box{Key: "b:" + string(g.members[0].ID), At: b.At, Above: true, Height: h,
				Dump:  func() []string { return dumpParts(parts) },
				Paint: func(c port.Canvas, s port.Shaper, r, vis port.Rect) { w.paintBox(side, id, parts, c, s, r, vis) }})
		}
	}
	return out
}

// baseView is the comment on removed lines id, if it is one.
func (w *Workspace) baseView(id comments.ID) (*comments.View, bool) {
	list := w.baseList()
	for i := range list {
		if list[i].ID == id {
			return &list[i], true
		}
	}
	return nil, false
}

// toggleBaseBox opens or closes the box of the range of removed lines that
// comment id is on. It reports whether id is a comment on removed lines.
func (w *Workspace) toggleBaseBox(id comments.ID) bool {
	v, ok := w.baseView(id)
	if !ok {
		return false
	}
	var ms []*comments.View
	list := w.baseList()
	for i := range list {
		if o := &list[i]; o.Path == v.Path && o.Start == v.Start && o.End == v.End && o.State != comments.Resolved {
			ms = append(ms, o)
		}
	}
	if w.box.open == nil {
		w.box.open = map[comments.ID]bool{}
	}
	open := !slices.ContainsFunc(ms, func(o *comments.View) bool { return w.box.open[o.ID] })
	for _, o := range ms {
		if open {
			w.box.open[o.ID] = true
		} else {
			delete(w.box.open, o.ID)
		}
	}
	return true
}

// jumpToBase shows where a comment on removed lines is: its removed rows
// in the code view, out of their fold, with its box open; or, when no pane
// shows them, what it is on, in words.
func (w *Workspace) jumpToBase(h port.Host, v *comments.View) {
	line := max(v.Now.First, v.Anchor.Lines.First)
	if l := w.reviewCode(); l != nil {
		if t, folded := w.foldedFileOf(v.Path); folded && !w.foldFile(false, t) {
			w.rv.jumpAfter = v.ID // its file opened first (piece 10); the jump once built (jumpPending)
			return
		}
		snap := w.rv.code.src.Current()
		id, ok := snap.BaseHome(v.Path, v.Start)
		if sec, hidden := w.hiddenSectionOf(v.Path); !ok && hidden {
			// its section shown first; the jump once it is built (jumpPending)
			w.rv.jumpAfter = v.ID
			w.hideSection(sec, false)
			w.jumpPending() // built at once (a small review): now
			return
		}
		if !ok && w.codeBuilding() {
			// the code view being built (a section shown for an earlier
			// jump, a reload): the jump once it is (jumpPending); the
			// latest press wins
			w.rv.jumpAfter = v.ID
			return
		}
		if ok {
			if w.box.open == nil {
				w.box.open = map[comments.ID]bool{}
			}
			w.box.open[v.ID] = true
			if it := w.foldOf(v); it != nil {
				w.setFolds(false, it.Content) // only lets the rows be painted (RISK row 9)
			}
			l.ScrollToItem(id)
			// and down to its box if the item is taller than the pane
			// (baseBoxes: a box is named by the first comment of its range)
			list := w.baseList()
			if i := slices.IndexFunc(list, func(o comments.View) bool {
				return o.Path == v.Path && o.Start == v.Start && o.End == v.End && o.State != comments.Resolved &&
					o.Status != comments.Orphaned && o.Status != comments.Unchecked
			}); i >= 0 {
				l.RevealBox(id, "b:"+string(list[i].ID))
			}
			return
		}
		if it := w.removedCopyItem(snap, v); it != nil {
			if w.rv.code.fold[it.Content] {
				w.setFolds(false, it.Content)
			}
			if hd, hasHead := snap.Head(it.Content); hasHead {
				l.ScrollToItem(hd)
			}
			w.say("Comment on removed line %d of %s (read-only copy): %s", line, shortPath(v.Path), clip(display.Safe(v.Anchor.Quote), 60))
			return
		}
		w.say("Comment on base line %d of %s (no longer removed): %s", line, shortPath(v.Path), clip(display.Safe(v.Anchor.Quote), 60))
		return
	}
	w.say("Comment on removed line %d of %s — open code view: %s", line, shortPath(v.Path), clip(display.Safe(v.Anchor.Quote), 60))
}

// removedCopyItem returns the review item in w.rv.shown that still removes
// base comment v's bytes through a read-only copy without a RowBlock
// (fallbackCopy), so jumpToBase does not falsely claim "(no longer removed)".
func (w *Workspace) removedCopyItem(snap *reviewcomp.Snapshot, v *comments.View) *reviewdoc.Item {
	doc := w.rv.shown
	if doc == nil || snap == nil || v == nil || v.Status == comments.Orphaned {
		return nil
	}
	if v.Base != nil && v.Base.Base != "" && v.Base.Base != doc.Scope {
		return nil
	}
	for _, it := range doc.Items {
		if it == nil || !snap.HasCopy(it.Content) || w.baseName(it.OldPath) != v.Path {
			continue
		}
		for e := range it.Excerpts {
			for p := range it.Excerpts[e].Parts {
				pt := &it.Excerpts[e].Parts[p]
				if pt.Lines && len(pt.Old) > 0 && v.Start >= pt.BaseOff && v.Start < pt.BaseOff+len(pt.Old) {
					return it
				}
			}
		}
	}
	return nil
}

// openStray is a press on the tray's row, too short for its words, of a
// draft on removed lines that no pane shows (a multibuffer over the
// review, a copy past the live files): the comment box holds the whole of
// it, under the caret's line of the file shown (R75, e and f).
func (w *Workspace) openStray(h port.Host, id comments.ID) {
	v, ok := w.baseView(id)
	if !ok || v.Author != comments.Human || !w.placeless(v) || w.hiddenBase(v) {
		return
	}
	t, backSide, backList := w.cur, w.kside, w.target() == paneRight
	snap := t.doc.Buf.Snapshot()
	text := snap.Text()
	at := text.LineStart(text.OffsetToPoint(t.ed.Selections().Main().Head).Line)
	w.setFocus(h, paneLeft)
	w.openComposer(h, t, view.TextView{Rev: snap.Rev(), Text: text}, at, at, v.Body, id, 0, -1)
	c := w.comp
	c.base, c.basePath, c.backSide, c.backList = &comments.BaseSelection{Base: v.Base.Base, Label: v.Base.Label}, v.Path, backSide, backList
	c.first, c.last = v.Anchor.Lines.First, max(v.Anchor.Lines.First, v.Anchor.Lines.Last)
}

// onBlock is a press on a removed row of the code view: on a comment's mark
// it opens or closes that comment's box; anywhere else on the row it
// begins a comment on that removed line (with shift, while the comment box
// is open on a row of the same run: on the rows between).
func (w *Workspace) onBlock(h port.Host, id view.ItemID, key uint64, row int, mark string, mods port.Mods) bool {
	if mark != "" {
		w.traySel = comments.ID(mark)
		return w.toggleBaseBox(comments.ID(mark))
	}
	// The press was aimed at the removed row the last frame painted. After
	// a reload that no frame has shown, the row of that number may be
	// another line of the base (shown.go): nothing is commented on.
	if w.unpaintedAt(id) {
		w.noComment(h, w.msg)
		return true
	}
	w.beginBaseComment(h, id, key, row, mods&port.ModShift != 0)
	return true
}

// beginBaseComment opens the comment box on removed row row of block key
// of text item id.
func (w *Workspace) beginBaseComment(h port.Host, id view.ItemID, key uint64, row int, extend bool) {
	c := w.comp
	if c != nil && !(extend && c.base != nil && c.baseItem == id && c.baseKey == key) {
		return
	}
	if extend && c == nil {
		w.noComment(h, "Shift-click extends comment — click a line first")
		return
	}
	snap := w.rv.code.src.Current()
	path := snap.PathOf(id)
	if path == "" {
		w.noComment(h, w.copyNoCommentFor(id))
		if l := w.reviewCode(); l != nil {
			l.FocusItem(paneHost{h}, id)
		}
		return
	}
	t := w.tabs[path]
	doc := w.rv.shown
	if t == nil || doc == nil {
		w.noComment(h, "File not open — open it and retry")
		return
	}
	bs := t.doc.Buf.Snapshot()
	var blk *reviewcomp.BaseBlock
	for _, b := range snap.BaseBlocks(id, bs) {
		if b.Key == key {
			blk = &b
			break
		}
	}
	label := doc.BaseLabel()
	switch {
	case blk == nil:
		w.noComment(h, "Comment: no base lines")
		return
	case label == "" || doc.Scope == "":
		w.noComment(h, "Comment: review has no base")
		return
	case !utf8.Valid(blk.Text):
		w.noComment(h, "Comment: base file not text")
		return
	}
	r0, r1 := row, row
	if c != nil {
		r0, r1 = min(c.baseRow, row), max(c.baseRow, row)
	}
	start, end, first, last, ok := blk.RowRange(r0, r1)
	if !ok {
		w.noComment(h, "Base file changed — reload the review")
		return
	}
	sel := &comments.BaseSelection{Base: doc.Scope, Label: label, Text: string(blk.Text), Start: start, End: end, Quote: string(blk.Text[start:end])}
	w.attachBasePath(blk.Path)
	if c != nil { // shift: the same box, on the rows between
		c.base, c.first, c.last = sel, first+1, last+1
		return
	}
	backSide, backList := w.kside, w.target() == paneRight
	text := bs.Text()
	line := max(0, text.OffsetToPoint(blk.At).Line-1)
	at := text.LineStart(line)
	w.show(t)
	w.setFocus(h, paneLeft)
	tv := t.ed.TextView()
	w.openComposer(h, t, tv, at, at, "", "", 0, -1)
	c = w.comp
	c.where = stamp{rev: bs.Rev(), a: at, b: at}
	c.base, c.basePath, c.baseItem, c.baseKey, c.baseRow = sel, blk.Path, id, key, row
	c.first, c.last = first+1, last+1
	c.backSide, c.backList = backSide, backList
}

// CodeRemovedPoint is a point on the gutter of the first removed row of the
// code view, as the last frame painted it, whose text holds needle (window
// coordinates).
func (w *Workspace) CodeRemovedPoint(needle string) (port.Point, bool) {
	l := w.reviewCode()
	if l == nil {
		return port.Point{}, false
	}
	p, ok := l.BlockRowPoint(func(_ view.ItemID, _ uint64, _ int, text string) bool { return strings.Contains(text, needle) })
	rev := w.bodyOf(w.listSide())
	return port.Point{X: p.X + rev.Min.X, Y: p.Y + rev.Min.Y}, ok
}
