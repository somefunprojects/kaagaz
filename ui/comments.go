package ui

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/textsink"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitguard"
	"github.com/somefunprojects/kaagaz/review/gitlist"
	"github.com/somefunprojects/kaagaz/review/gitsource"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/decor"
)

// composer is the comment box: a text view on a buffer of its own, so that
// typing a comment is typing in the editor (input method, selection, undo).
// It sits in a box under the range it is about (boxes.go), for a new
// comment and for a draft being edited alike.
type composer struct {
	tab *tab
	// mb and mbItem are the multibuffer and its excerpt the box is in (under
	// the range's last line that excerpt shows), nil/0 for the file's tab: a
	// comment begun in an excerpt is typed there, and the file does not become
	// a tab.
	mb     *mbPane
	mbItem view.ItemID
	// local is the box's text area as it was last painted in an excerpt,
	// in that excerpt's editor's coordinates (placeComposer)
	local, localBox port.Rect
	// edit is the draft being edited; "" for a new comment. orig is its
	// text when the box opened on it.
	edit  comments.ID
	orig  string
	sel   comments.Selection // the range the comment is on, at the revision the user saw
	where stamp              // sel carried to the revisions painted since
	first int                // its lines, 1-based, for the header
	last  int
	doc   *view.Document
	ed    *view.Editor
	// over is how far past the limit (Book.MaxBody) the last refused edit
	// would have taken the text, while the text is still as it was then
	// (overRev): the box's head says so.
	over    int
	overRev buffer.Rev
	// headRows is how many rows the head took when last painted: the limit
	// line wraps to show whole in a narrow box.
	headRows int
	// backSide/backList record the side (renumbered in roles) and whether it
	// was a list when the box was opened, so keys return there on close.
	backSide paneID
	backList bool
	// base is set for a comment on removed lines (basecomments.go): the
	// range of the base file at basePath; first and last are base lines.
	// baseItem, baseKey and baseRow name the removed row it was begun on.
	base     *comments.BaseSelection
	basePath string
	pressY   float32 // where the press that opened the box was
	baseItem view.ItemID
	baseKey  uint64
	baseRow  int
	openedAt uint64 // w.order when the box opened: protects against earlier in-flight opens only
}

// beginComment opens the comment box on the main selection of the pane
// that has the keys, or on its caret's line when nothing is selected: the
// file pane's file, or the excerpt with the caret in the review pane (the
// multibuffer's, or the code view's). What is commented on is what is
// selected where the key was pressed, never where another pane's caret was
// left. The box is where commentHere puts it.
func (w *Workspace) beginComment(h port.Host) {
	if w.comp != nil {
		return
	}
	ed, t := w.caretEditor()
	if ed == nil || t == nil {
		if w.onCopy() {
			w.noComment(h, w.onCopyRefusal())
			return
		}
		w.say("Comment: cursor on a code line (%s)", w.keyName(CmdComment))
		return
	}
	tv := ed.TextView()
	r := tv.Selections.Main()
	from, to := r.From(), r.To()
	if from == to { // no selection: the line
		line := tv.Text.OffsetToPoint(from).Line
		from, to = tv.Text.LineStart(line), tv.Text.LineEnd(line)
	}
	if !w.codeMoved(h, ed, from, to) {
		w.commentHere(h, t, tv, from, to, w.hostItem())
	}
}

// commentHere is the one step of every comment gesture (the gutter's
// comment button, cmd-K; in the file's tab, an excerpt of the multibuffer,
// the review's code view): it opens the comment box on [from, to) of tv, a
// view of t's document, in excerpt item of the multibuffer, or (item 0) in
// the file's tab, which is shown for it. A line that holds a draft of the
// person's never gets a second box from the line gesture: the box opens on
// that draft instead, the caret at the end of its text (R56a; draftFor). A
// selection starts a new range comment. A comment being typed is kept as a draft first
// (nothing is modal), so the gesture again on its line goes on with it.
func (w *Workspace) commentHere(h port.Host, t *tab, tv view.TextView, from, to int, item view.ItemID) {
	defer h.Invalidate()
	w.parkComposer(h)
	if why := commentWhy(t, tv, from, to); why != "" {
		w.noComment(h, why)
		return
	}
	if id := w.draftFor(t, tv, from, to); id != "" {
		w.openDraft(h, id, item, -1)
		return
	}
	backSide, backList := w.kside, w.target() == paneRight
	if item == 0 {
		w.show(t)
		w.setFocus(h, paneLeft)
	}
	w.openComposer(h, t, tv, from, to, "", "", item, -1)
	w.comp.backSide, w.comp.backList = backSide, backList
}

// commentWhy is what commentHere says where it refuses [from, to) of tv, t's, "" where it
// comments; the right-click menu's row asks it too (menuRows).
func commentWhy(t *tab, tv view.TextView, from, to int) string {
	if ro := t.doc.ReadOnlyReason(); ro != "" {
		return "Comment: file is " + ro
	}
	if from < 0 {
		return "Line changed — try again"
	}
	if len(tv.Selections.Ranges()) > 1 {
		return "Multiple selections — select one"
	}
	if from == to && to == tv.Text.Len() { // past the last line break, or an empty file
		return "Click a code line to comment"
	}
	return ""
}

// draftFor is the person's draft a comment gesture on [from, to) of tv
// lands in, "" for none: one on that range itself; else, when the gesture
// is the line gesture (no selection: the caret's line, the button's line
// or lines), the first made of those whose range covers the line it
// begins on. A selection, whatever it holds (whole lines too), is the
// explicit "comment on this range" gesture: a new comment beside any
// draft (R56a). A draft whose text is gone holds no line: its mark stays
// until it is removed, but the line takes new comments (DECISIONS.md, "A
// draft's line").
func (w *Workspace) draftFor(t *tab, tv view.TextView, from, to int) comments.ID {
	snap := t.doc.Buf.Snapshot()
	at := stamp{rev: tv.Rev, a: from, b: to}
	a, b, ok := at.at(snap)
	if !ok {
		return ""
	}
	sel := tv.Selections.Main()
	lineGesture := sel.Empty() || sel.From() != from || sel.To() != to
	text := snap.Text()
	line := text.OffsetToPoint(a).Line
	var first comments.ID
	list := w.commentList()
	for i := range list {
		v := &list[i]
		if v.Path != t.path || v.State != comments.Open || v.Author != comments.Human {
			continue
		}
		va, vb, ok := w.place(v, snap)
		if !ok {
			continue // its text is gone
		}
		if va == a && vb == b {
			return v.ID
		}
		if f, l := rangeLines(text, va, vb); first == "" && lineGesture && f <= line && line <= l {
			first = v.ID
		}
	}
	return first
}

// hostItem is where a comment box begun from the pane with the keys goes:
// the multibuffer's excerpt with the caret, or 0, the file's tab (the
// review's code view types its comments there).
func (w *Workspace) hostItem() view.ItemID {
	if p := w.focusedResults(); p != nil && w.target() == paneRight {
		id, _ := p.list.Focused()
		return id
	}
	return 0
}

// openDraft is the one way the comment box opens on a draft (a draft's
// line by the comment gesture, the mark of a parked draft, a press on a
// draft's text in its box, cmd-alt-K): holding what the draft says, the
// caret at byte at of it (-1: the end), in excerpt item of the
// multibuffer, or (item 0) in its file's tab, which is shown for it. A
// visible draft is always editable. enter replaces the draft's text, esc
// leaves it as it was (R56). What was sent is not edited.
func (w *Workspace) openDraft(h port.Host, id comments.ID, item view.ItemID, at int) {
	defer h.Invalidate()
	if c := w.comp; c != nil && c.edit == id {
		if at >= 0 {
			c.ed.SelectRange(nopHost{}, min(at, len(c.ed.Text())), min(at, len(c.ed.Text())))
		}
		w.revealComposer()
		w.syncFocus(h)
		return
	}
	w.parkComposer(h)
	list := w.commentList()
	i := slices.IndexFunc(list, func(v comments.View) bool { return v.ID == id })
	if i < 0 || list[i].State != comments.Open || list[i].Author != comments.Human {
		w.noComment(h, "Only draft comments can be edited")
		return
	}
	v := &list[i]
	t := w.tabs[v.Path]
	if t == nil {
		w.noComment(h, "Open the file to edit this draft")
		return
	}
	snap := t.doc.Buf.Snapshot()
	a, b, ok := w.place(v, snap)
	if !ok {
		w.noComment(h, "Commented text deleted — remove or re-comment")
		return
	}
	backSide, backList := w.kside, w.target() == paneRight
	if item == 0 {
		w.show(t)
		w.setFocus(h, paneLeft)
	}
	w.openComposer(h, t, view.TextView{Rev: snap.Rev(), Text: snap.Text()}, a, b, v.Body, id, item, at)
	w.comp.backSide, w.comp.backList = backSide, backList
}

// openComposer opens the comment box on [from, to) of what tv (a view of
// t's document) shows, holding body: under the range in t's tab, or, item
// set, in that excerpt of the multibuffer; the caret at byte caret of body
// (-1: its end). The caret and the keyboard move into the box's typing area at once, whatever opened it (a key, the comment
// button, a press on a draft or on a removed row): closeComposer gives them
// back to the pane that had them.
func (w *Workspace) openComposer(h port.Host, t *tab, tv view.TextView, from, to int, body string, edit comments.ID, item view.ItemID, caret int) {
	first := tv.Text.OffsetToPoint(from).Line + 1
	lp := tv.Text.OffsetToPoint(to)
	last := lp.Line + 1
	if lp.Col == 0 && last > first {
		last--
	}
	w.closeInput(h, false) // one of the two at a time
	doc := view.NewDocument(body, buffer.Options{})
	ed := w.newBoxEditor(doc) // not in the undo session: a comment is no edit of a file (its redo stays)
	ed.NoStatus, ed.NoGutter, ed.Wrap, ed.PlainEnter = true, true, true, true
	// The limit is the Book's (comments.MaxText by default): what it would
	// refuse is refused as it is typed or pasted, and said in the box
	// (paintComposer) and the strip; nothing typed is cut.
	ed.MaxLen = w.cfg.Book.MaxBody()
	ed.TooLong = func(over int) {
		if c := w.comp; c != nil && c.ed == ed {
			c.over, c.overRev = over, doc.Buf.Snapshot().Rev()
		}
		w.say("Comment too long (%s limit, %d bytes over)", sizeName(ed.MaxLen), over)
	}
	ed.Input = w.keyLayer(keysComment) // the live table's, cut (keys.go)
	if fn := w.wake.Load(); fn != nil {
		ed.SetWake(*fn)
	}
	if caret < 0 || caret > len(body) {
		caret = len(body)
	}
	w.prime(ed) // its first keys before the next frame are not dropped (find.go)
	ed.SelectRange(nopHost{}, caret, caret)
	var mb *mbPane
	if item != 0 {
		mb = w.focusedResults()
		if mb == nil {
			mb = w.listResults()
		}
	}
	w.comp = &composer{
		tab: t, mb: mb, mbItem: item, edit: edit, orig: body, first: first, last: last, doc: doc, ed: ed,
		sel:      comments.Selection{Rev: uint64(tv.Rev), Start: from, End: to, Quote: tv.Text.Slice(from, to).String(), Line: from == to},
		where:    stamp{rev: tv.Rev, a: from, b: to},
		openedAt: w.askedOrder(),
	}
	w.boxDoc.Store(&typedBox{doc: doc, orig: body})
	// The box is under the range, which may be the last line in view: it
	// is brought into view, as the caret of anything being typed is.
	if mb := w.listResults(); item != 0 && mb != nil {
		mb.list.RevealBox(item, composeKey)
	} else {
		t.ed.RevealBox(composeKey)
	}
	w.syncFocus(h)
}

// composerBackSide returns the side the comment box's return-to-origin points
// to right now: backSide if it still shows the kind (list or file) it held
// when the box opened, else the side that currently shows that kind, or noSide
// if none does. Used by both closeComposer and nav.here so a stale backSide
// (e.g. a results/review tab that closed and uncovered an unrelated file) is
// never mistaken for the composer's origin.
func (w *Workspace) composerBackSide() paneID {
	if w.comp == nil {
		return noSide
	}
	wantFile := !w.comp.backList
	if w.shows(w.comp.backSide, wantFile) {
		return w.comp.backSide
	}
	return w.sideShowing(wantFile)
}

// closeComposer closes the comment box; the caret and the keyboard go back
// to the pane that had them when it opened, where its caret was left.
func (w *Workspace) closeComposer(h port.Host) {
	if w.comp == nil {
		return
	}
	w.boxDoc.Store(nil)
	w.comp.ed.Close()
	w.comp.doc.Close()
	backList, back := w.comp.backList, w.composerBackSide()
	t := w.comp.tab
	w.comp = nil
	w.sweep(t) // the box was a holder of its file (buffers.go)
	if backList && back != noSide {
		w.moveFocus(h, back)
	} else {
		w.syncFocus(h) // what the input method still sends for the box's composition lands nowhere (view/imegate.go)
	}
}

// escComment is esc in the comment box: nothing typed (blanks only), the
// comment is cancelled; something typed, it is kept as a draft, as a click
// out of the box keeps it (parkComposer). esc never deletes a draft (R56):
// a draft is deleted by emptying its text.
func (w *Workspace) escComment(h port.Host) {
	if w.comp == nil {
		return
	}
	if body := strings.TrimSpace(w.comp.ed.Text()); body == "" || (w.comp.edit != "" && body == strings.TrimSpace(w.comp.orig)) {
		edit := w.comp.edit != ""
		w.closeComposer(h)
		if edit {
			w.say("Draft unchanged")
			return
		}
		w.say("Comment cancelled")
		return
	}
	w.parkComposer(h)
}

// confirmComment adds the typed comment to the draft batch (a draft being
// edited: its text replaced, or emptied, deleted: writeDraft). It reports
// whether the box is closed with that done.
func (w *Workspace) confirmComment(h port.Host) bool {
	c := w.comp
	if c == nil {
		return false
	}
	body := strings.TrimSpace(c.ed.Text())
	if c.edit != "" {
		kept, err := w.writeDraft(c, body)
		if err != nil {
			w.say("Could not update draft: %v", err) // the box stays open: nothing typed is lost
			return false
		}
		w.closeComposer(h)
		if kept != "" {
			w.traySel = kept
			delete(w.parked, kept) // finished: its mark opens its box again
		}
		return true
	}
	if body == "" {
		if c.over > 0 && c.doc.Buf.Snapshot().Rev() == c.overRev { // what was refused is the box's news, not an empty box
			w.say("Comment too long (%s limit, %d bytes over)", sizeName(c.ed.MaxLen), c.over)
			return false
		}
		w.say("Comment: Enter to save, Esc to cancel")
		return false
	}
	var v comments.View
	var err error
	if c.base != nil {
		w.attachBasePath(c.basePath)
		v, err = w.cfg.Book.AddBase(c.basePath, *c.base, body, comments.Human)
	} else {
		v, err = w.cfg.Book.Add(c.tab.path, c.sel, body, comments.Human)
	}
	w.bookChanged()
	if err != nil {
		w.say("Could not add comment: %v", err) // the box stays open: nothing typed is lost
		return false
	}
	w.closeComposer(h)
	w.traySel = v.ID
	w.say("Comment added (%d in drafts%s)", w.drafts(), w.keySaid(CmdSend, ", %s to send"))
	return true
}

// writeDraft is the one place the comment box writes back the comment it
// was opened on (enter, a click out, a parked box), judged by what that
// comment is now, not what it was when the box opened: a send waits for
// saves and may seal it while it is in the box.
//
// Still a draft: empty (blanks only) means gone, the draft deleted as the
// tray's remove deletes it (R56: deleting a draft is emptying it);
// otherwise its text is body. No longer a draft (sent, resolved, removed):
// it is not the box's to change, so it is left as it is and nothing typed
// is lost: text typed (not empty, not its text as it was) is a new draft
// on the same range. It returns the draft that holds body, "" for none.
// esc never comes here to delete: esc never deletes a draft.
func (w *Workspace) writeDraft(c *composer, body string) (comments.ID, error) {
	id := c.edit
	if v, ok := w.cfg.Book.Get(id); !ok || v.State != comments.Open {
		what := "removed"
		if ok {
			what = string(v.State) // sent, resolved
		}
		if body == "" || body == strings.TrimSpace(c.orig) {
			w.say("Comment already %s — not saved", what)
			return "", nil
		}
		if c.base != nil {
			// never a new comment on the line the box happened to be under (openStray)
			return "", fmt.Errorf("comment was already %s", what)
		}
		v, err := w.cfg.Book.Add(c.tab.path, c.sel, body, comments.Human)
		w.bookChanged()
		if err != nil {
			return "", err
		}
		w.say("Comment was %s — saved as new draft (%d total)", what, w.drafts())
		return v.ID, nil
	}
	if body == "" {
		if err := w.removeComment(id); err != nil {
			return "", err
		}
		w.say("Draft deleted (%d remaining)", w.drafts())
		return "", nil
	}
	err := w.cfg.Book.EditBody(id, body)
	w.bookChanged()
	if err != nil {
		return "", err
	}
	w.say("Draft updated%s", w.keySaid(CmdSend, " (%s to send)"))
	return id, nil
}

// keepComposed adds what is typed in an open comment box as a draft, when
// the window closes with the box open.
func (w *Workspace) keepComposed(h port.Host) { w.parkComposer(h) }

// parkComposer closes the comment box without losing what is typed in it
// (there is no modal comment box: a click elsewhere, another command, a
// view that goes away all come here). Nothing typed (blanks only): the
// box closes as esc would close it; a draft being edited and emptied is
// deleted (writeDraft: empty means gone), one left as it was stays so.
// Something typed: it is a draft (in the draft batch, never sent until the
// person sends), shown by its draft mark and counted in the strip, the
// text of a draft being edited replaced. It returns that draft, "" for
// none. Text the Book refuses is put on the clipboard and logged: nothing
// typed is lost.
func (w *Workspace) parkComposer(h port.Host) comments.ID {
	c := w.comp
	if c == nil {
		return ""
	}
	var kept comments.ID
	var err error
	body := strings.TrimSpace(c.ed.Text())
	switch {
	case c.edit != "" && body == strings.TrimSpace(c.orig):
		// a draft looked at and not changed: as it was, its box as it was
		w.closeComposer(h)
		return ""
	case c.edit != "":
		kept, err = w.writeDraft(c, body)
	case body == "":
	case c.base != nil:
		w.attachBasePath(c.basePath)
		var v comments.View
		v, err = w.cfg.Book.AddBase(c.basePath, *c.base, body, comments.Human)
		kept = v.ID
		w.bookChanged()
	default:
		var v comments.View
		v, err = w.cfg.Book.Add(c.tab.path, c.sel, body, comments.Human)
		kept = v.ID
		w.bookChanged()
	}
	w.closeComposer(h)
	if err != nil {
		// refused (the box keeps it under the limit, so not for its length
		// unless another writer kept it longer): the box is gone, so the
		// text goes where the person can get it back, the clipboard and
		// the log, and the refusal is kept for whoever closes the window
		// (NotKept): closing has no clipboard and no strip.
		kept = ""
		display.Logf("ui: the comment being typed could not be kept: %v\n%s", err, display.Lines(body))
		w.mu.Lock()
		w.notKept = errors.Join(w.notKept, fmt.Errorf("could not save draft on %s (%v) — text written to log", c.tab.path, err))
		w.mu.Unlock()
		if w.closed {
			return ""
		}
		h.WriteClipboard(body)
		w.say("Draft not saved (%v) — copied to clipboard", err)
	}
	if kept != "" {
		if w.parked == nil {
			w.parked = map[comments.ID]bool{}
		}
		w.parked[kept] = true
		w.traySel = kept
		delete(w.box.open, kept) // it collapses to its draft mark
		where := "removed lines of " + shortPath(c.basePath)
		if c.base == nil && c.tab != nil {
			where = fmt.Sprintf("%s line %d", shortPath(c.tab.path), c.first)
		}
		w.say("Draft saved on %s (%d total) — click marker to reopen", where, w.drafts())
	}
	return kept
}

// hostComposer is the one rule that there is never a comment box with the
// keys and no place on screen: a box whose host is no longer in the views
// (its file's tab not the file shown, its excerpt gone from the
// multibuffer, or no longer showing a line of its range, or its range not
// placed in the text now) is parked, what was typed kept as a draft. It
// runs whenever focus is settled (syncFocus) and at every frame, so no
// change of view (show, a multibuffer opened again or closed, an excerpt
// rebuilt) needs a call of its own. A box scrolled out of view still has
// its place: a key into it brings it back (revealComposer).
func (w *Workspace) hostComposer(h port.Host) {
	if c := w.comp; c != nil && !w.composerHosted(c) {
		w.parkComposer(h)
		w.holdOff(true) // someone else's doing: the next words are not the code's
	}
}

// noComment says why nothing is commented on and what to do. The words meant
// for the box are held by the list's flag (R80.1); the file pane's go nowhere.
func (w *Workspace) noComment(h port.Host, why string) {
	w.holdKeys()
	w.syncFocus(h)
	w.say("%s", why)
}

// holdKeys keeps the next words off the code, in the pane that has the keys.
func (w *Workspace) holdKeys() {
	if l := w.focusedList(); l != nil && w.keysRole() == paneRight {
		l.OffText, l.Refused, w.hold = true, true, true
	} else if w.keysRole() != paneRight { // a review with no list takes no words
		w.holdOff(false)
	}
}

// held: the keys are held after a refusal (holdKeys) until the person's
// press or pane key; a host's or agent's move keeps them so (R84).
func (w *Workspace) held() bool {
	l := w.focusedList()
	return w.isHeldOff() || w.hold && w.keysRole() == paneRight && l != nil && l.OffText && l.Refused
}

// codeMoved is the one check of every comment gesture (cmd-K, cmd-shift-K,
// cmd-alt-K, the gutter's "+" in a tab or an excerpt; R93): a selection is
// commented on only if the latest frame showed all of it exactly as it is
// now, whoever made it; with no selection, the caret's line (or the lines
// a gutter drag covered) only if that frame painted them as they are now
// (view.Editor.SeenAsIs). Whether [from, to) is a selection is read here
// from ed's selection, never told by the caller: the same range and frame
// get the same answer and words from every gesture.
func (w *Workspace) codeMoved(h port.Host, ed *view.Editor, from, to int) bool {
	m := ed.Selections().Main()
	selected := !m.Empty() && from == m.From() && to == m.To()
	if from >= 0 && !ed.SeenAsIs(from, to, selected) { // from < 0: what was pressed went (commentHere says so)
		ed.UncoverCaret(h) // under the sticky header: out at the next frame (view/sticky.go)
		if selected {      // what to do, never "press again": it may never be all on screen (R60a)
			w.noComment(h, noCommentSel)
		} else {
			w.noComment(h, "Lines changed — try again")
		}
		w.again = true // the comment key may act again (run), judged by SeenAsIs alone; the hold keeps only words off the code
		return true
	}
	return false
}

// noCommentSel is the refusal of a selection the latest frame did not show
// all of (R93).
const noCommentSel = "Selection off screen — select visible lines"

const copyNoComment = "Comment: read-only copy — open the file"
const deletedNoComment = "Comment: deleted file"

func (w *Workspace) copyNoCommentFor(id view.ItemID) string {
	if p := w.focusedResults(); p != nil && p.old != nil {
		return "Comment: old version"
	}
	if w.rv.code.src != nil {
		if it := w.rv.code.src.Current().ItemOf(id); it != nil && it.NewPath == "" {
			return deletedNoComment
		}
	}
	return copyNoComment
}

// onCopy: the caret is in a read-only copy, whose lines are no file's.
func (w *Workspace) onCopy() bool {
	if l := w.focusedList(); l != nil && w.keysRole() == paneRight && !l.OffText {
		_, fe := l.Focused()
		return fe != nil && (fe.Locked != "" || fe.Doc.ReadOnlyReason() != "")
	}
	return false
}

func (w *Workspace) onCopyRefusal() string {
	if l := w.focusedList(); l != nil && w.keysRole() == paneRight && !l.OffText {
		if id, _ := l.Focused(); id != 0 {
			return w.copyNoCommentFor(id)
		}
	}
	return copyNoComment
}

func (w *Workspace) composerHosted(c *composer) bool {
	snap := c.tab.doc.Buf.Snapshot()
	a, b, ok := c.where.at(snap)
	if !ok {
		return false
	}
	if c.mbItem == 0 {
		return c.tab == w.cur
	}
	mb := c.mb
	if mb == nil {
		mb = w.listResults()
	}
	mp := w.whereIs(w.resultsTab(mb))
	if mb == nil || mp == noSide || w.sides[mp].cur == nil || w.sides[mp].cur.res != mb {
		return false
	}
	ms := mb.m.Snapshot()
	for i := 0; i < ms.Len(); i++ {
		if it := ms.Item(i); it.ID == c.mbItem {
			if it.Text == nil || it.Text.Path != c.tab.path || it.Text.Doc != c.tab.doc {
				return false
			}
			_, _, ok := w.mbMarkIn(mb, c.mbItem)(snap, a, b)
			return ok
		}
	}
	return false
}

// revealComposer brings the comment box into view, as a caret being typed
// at is: a key into a box scrolled out of view never lands unseen.
func (w *Workspace) revealComposer() {
	c := w.comp
	if c == nil {
		return
	}
	if c.mbItem != 0 {
		mb := c.mb
		if mb == nil {
			mb = w.listResults()
		}
		if mb != nil {
			mb.list.RevealBox(c.mbItem, composeKey)
		}
		return
	}
	c.tab.ed.RevealBox(composeKey)
}

// isDraft reports whether id is a draft of the person's: not sent, so its
// text is edited in the comment box (openDraft).
func (w *Workspace) isDraft(id comments.ID) bool {
	for _, v := range w.commentList() {
		if v.ID == id {
			return v.State == comments.Open && v.Author == comments.Human
		}
	}
	return false
}

// drafts counts the draft comments the next send would seal.
func (w *Workspace) drafts() int {
	n := 0
	for _, v := range slices.Concat(w.commentList(), w.baseList()) {
		if v.State == comments.Open && !v.Excluded && v.Status != comments.Orphaned {
			n++
		}
	}
	return n
}

func (w *Workspace) deleteComment(id comments.ID) {
	if id == "" {
		return
	}
	if err := w.removeComment(id); err != nil {
		w.say("not removed: %v", err)
		return
	}
	w.say("comment removed")
}

// removeComment deletes a comment from the Book and from what the window
// keeps about it (the tray's selection, its open box, its parked mark).
func (w *Workspace) removeComment(id comments.ID) error {
	err := w.cfg.Book.Delete(id)
	w.bookChanged()
	if err != nil {
		return err
	}
	if w.traySel == id {
		w.traySel = ""
	}
	delete(w.box.open, id)
	delete(w.parked, id)
	return nil
}

// ---------------------------------------------------------------- where comments are

// fileDecor marks the commented ranges of a file. It is asked every frame
// for the snapshot being painted: the ranges are carried to it from where
// they were last placed (bookview.go).
func (w *Workspace) fileDecor(t *tab) func(snap *buffer.Snapshot, from, to int) []decor.Span {
	return func(snap *buffer.Snapshot, from, to int) []decor.Span {
		var out []decor.Span
		if sp, ok := w.hereSpan(t, snap, from, to); ok { // the agent order's place (agentorder.go)
			out = append(out, sp)
		}
		list := w.commentList()
		for i := range list {
			v := &list[i]
			if v.Path != t.path || v.State == comments.Resolved {
				continue
			}
			a, b, ok := w.place(v, snap)
			if !ok || b < from || a > to {
				continue
			}
			// R33: a commented range always shows, quietly; the one looked
			// at shows in full. Both are roles of the theme.
			ti, active := &w.th.Tints, w.activeComment(v.ID)
			bg, bar := ti.DraftQuiet, w.th.NeedsYou
			if active {
				bg = ti.Draft
			}
			switch {
			case v.State == comments.Sent && v.Outcome != comments.OutcomeNone:
				bg, bar = ti.DoneQuiet, w.th.Tertiary
				if active {
					bg = ti.Done
				}
			case v.State == comments.Sent:
				bg, bar = ti.SentQuiet, w.th.You
				if active {
					bg = ti.Sent
				}
			}
			out = append(out, decor.Span{From: a, To: b, Bg: bg, Bar: bar})
		}
		if c := w.comp; c != nil && c.tab == t {
			if a, b, ok := c.where.at(snap); ok {
				out = append(out, decor.Span{From: a, To: b, Bg: w.th.Tints.Composing, Bar: w.th.NeedsYou})
			}
		}
		return out
	}
}

// CommentRanges returns the commented ranges painted in the file pane's
// file now, as byte ranges of its current text (for tests and scripts).
func (w *Workspace) CommentRanges() [][2]int {
	snap := w.cur.doc.Buf.Snapshot()
	var out [][2]int
	for _, d := range w.fileDecor(w.cur)(snap, 0, snap.Text().Len()) {
		out = append(out, [2]int{d.From, d.To})
	}
	return out
}

// jumpToComment shows a comment's file and selects its range.
func (w *Workspace) jumpToComment(h port.Host, id comments.ID) {
	if bv, ok := w.baseView(id); ok {
		w.jumpToBase(h, bv)
		return
	}
	v, ok := w.cfg.Book.Get(id)
	if !ok {
		return
	}
	w.openThen(h, v.Path, func(h port.Host, t *tab, err error) {
		if err != nil {
			w.say("Failed to open %s: %v", v.Path, err)
			return
		}
		w.selectComment(h, t, id)
	})
}

// selectComment shows t, a comment's file, and selects the comment's range.
func (w *Workspace) selectComment(h port.Host, t *tab, id comments.ID) {
	w.leave()
	w.nav.quiet++ // recorded: the show and the jump are one
	defer func() { w.nav.quiet-- }()
	w.show(t)
	w.setFocus(h, paneLeft)
	v, ok := w.cfg.Book.Get(id) // placed now, if the file was not open before
	if !ok {
		return // deleted while its file was read
	}
	if v.Status == comments.Orphaned || v.Status == comments.Unchecked {
		w.say("Commented text was deleted (%s): %s", v.Reason, clip(v.Anchor.Quote, 60))
		return
	}
	st := stamp{rev: buffer.Rev(v.Rev), a: v.Start, b: v.End}
	a, b, ok := st.at(t.doc.Buf.Snapshot())
	if !ok {
		return
	}
	t.ed.Jump(paneHost{h}, a, b)
}

// cycleComment selects the next (or previous) comment of the tray and jumps
// to it.
func (w *Workspace) cycleComment(h port.Host, back bool) {
	list := w.trayList()
	if len(list) == 0 {
		w.say("No comments yet — select text%s", w.keySaid(CmdComment, " and press %s"))
		return
	}
	i := -1
	for j, v := range list {
		if v.ID == w.traySel {
			i = j
		}
	}
	switch {
	case i < 0 && back:
		i = len(list) - 1
	case i < 0:
		i = 0
	case back:
		i = (i + len(list) - 1) % len(list)
	default:
		i = (i + 1) % len(list)
	}
	w.traySel = list[i].ID
	w.dropAim() // a step to something else
	w.jumpToComment(h, w.traySel)
}

func clip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > n {
		s = s[:cutAt(s, n)] + "…"
	}
	return s
}

// ---------------------------------------------------------------- sending

// send is the one action behind "send to the agent": the open files are
// saved (the agent reads the disk), then the draft comments are sealed into
// one batch and handed to the outbox.
func (w *Workspace) send() {
	defer w.sendNotes()()
	if w.sealing {
		return // that send is on its way, and the strip says so
	}
	if w.cfg.BookPending != "" {
		w.say("not sent yet: %s", w.cfg.BookPending)
		return
	}
	if !slices.ContainsFunc(w.cfg.Book.Draft(), func(d comments.DraftItem) bool { return !d.Excluded }) {
		w.say("No drafts to send — select text%s", w.keySaid(CmdComment, ", press %s"))
		return
	}
	// A file the person is asked about (askedWhy) is not saved: the send
	// answers no question (as Save all and the close prompt). The seal names
	// it in the strip and sends no comment in it.
	for _, t := range w.tabs {
		if t.doc.Modified() {
			t.doc.SaveNoConflict()
		}
	}
	if w.sendBufs != nil {
		w.sendBufs.retry() // every send reads its files afresh: no earlier send's failed read stands
	}
	w.sendPending = true
}

// finishSend runs once no save is in flight: it reads the drafts' files off
// the UI goroutine, then seals what that read vouches for (R84).
func (w *Workspace) finishSend() {
	defer w.sendNotes()()
	if !w.sendFiles() {
		return // a draft's file is being read: its landing comes back here (poll)
	}
	w.sendPending = false
	s, err := agentport.Active(context.Background(), w.cfg.Port)
	if err != nil {
		w.releaseSendFiles()
		w.say("%s: %v%s", notSentHead, err, w.notSaved().after())
		return
	}
	read := map[string]fileRead{}
	basePaths := map[string]bool{}
	for _, d := range w.cfg.Book.Draft() {
		if d.Excluded {
			continue
		}
		if d.Base == nil {
			read[d.Path] = fileRead{doc: w.documentOf(d.Path)}
		} else {
			basePaths[d.Path] = true
		}
	}
	// When the review pane has not loaded yet and is not currently loading,
	// attach any base drafts' files off the UI thread so inherited removed-line
	// drafts can be verified against the current base (R84 / R25a). While the
	// review IS loading (rv.loading), leave sendBaseScope empty so Unchecked
	// base drafts wait until the loaded scope arrives.
	checkBaseOffUI := len(basePaths) > 0 && w.rv.shown == nil && !w.rv.loading && w.rv.off == "" && w.cfg.ReviewLoad == nil && !w.cfg.Remote
	baseRev, sessionHead, autoBase := w.activeBase(), w.rv.sessionHead, w.cfg.AutoBase && w.rv.baseOverride == ""
	var sendBaseScope string
	var sendBaseFiles map[string]string
	w.sealing = true
	w.say("Sending comments…")
	w.loader("send check", func() {
		defer w.post(func(h port.Host) {
			w.sealing = false
			if w.rv.shown == nil && sendBaseScope != "" {
				for p := range basePaths {
					if text, ok := sendBaseFiles[p]; ok {
						_, _ = w.cfg.Book.AttachBase(p, sendBaseScope, text)
					} else {
						_ = w.cfg.Book.DetachBase(p)
					}
				}
				w.bv.baseRead, w.bv.allOK = false, false
			}
			w.seal(s, read, sendBaseScope) // the files stay held till the outbox has handed the batch over (poll): its AtSend reads them
			w.sendBufs.retry()             // a failed read never outlives the send it failed for
			h.Invalidate()
		})
		ctx, cancel := context.WithTimeout(w.life, readWait)
		defer cancel()
		for path, r := range read {
			read[path] = w.check(ctx, path, r)
		}
		if checkBaseOffUI {
			var cs *changeset.ChangeSet
			var cerr error
			switch {
			case autoBase:
				if db, derr := gitlist.ResolveBase(ctx, w.cfg.Root, gitlist.ResolveBaseRequest{SessionHead: sessionHead}, gitlist.Options{}); derr == nil {
					cs, cerr = changeset.Load(ctx, w.cfg.Root, db.ID, "", changeset.Options{Memo: w.objMemo, BaseBlobs: gitguard.Blobs, Git: gitsource.Git})
				}
			case baseRev != "":
				cs, cerr = changeset.Load(ctx, w.cfg.Root, baseRev, "", changeset.Options{Memo: w.objMemo, BaseBlobs: gitguard.Blobs, Git: gitsource.Git})
			}
			if cerr == nil && cs != nil {
				sendBaseScope = cs.Base.Manifest
				names := w.nameChange(cs)
				sendBaseFiles = make(map[string]string, len(basePaths))
				for _, fc := range cs.Files {
					if fc == nil || fc.Old.Mode == changeset.ModeAbsent || changeset.IsBinary(fc.Old.Data) || !utf8.Valid(fc.Old.Data) {
						continue
					}
					p := fc.OldPath
					if p == "" {
						p = fc.Path()
					}
					if r, ok := names[p]; ok && r.err == nil {
						p = r.name
					}
					if basePaths[p] {
						sendBaseFiles[p] = string(fc.Old.Data)
					}
				}
			}
		}
	})
}

// sendFiles holds the document of every draft's file for the send, and
// reports whether all are there (or failed: the check says why). A draft
// is never refused for the editor's own loading state (front, 2026-11-26):
// a file with no tab, that no view holds open (the review not shown reads
// nothing), is read for the send itself, off the UI goroutine, and is no
// tab of the person's. Each landing calls it again, which holds the
// document before the read's sweep could close it.
func (w *Workspace) sendFiles() bool {
	if w.sendBufs == nil {
		w.sendWait = map[string]bool{}
		w.sendBufs = w.newBuffers(func() {
			if w.sendPending {
				w.sendFiles()
			}
			w.wakeUp()
		})
	}
	b, ready := w.sendBufs, true
	for _, d := range w.cfg.Book.Draft() {
		if d.Base != nil || d.Excluded {
			continue
		}
		name, err := w.rel(d.Path)
		if err != nil || b.held[name] || w.documentOf(d.Path) != nil && !w.sendWait[name] {
			continue // held already, or open as the person left it: not taken over
		}
		_, err = b.Acquire(d.Path)
		switch {
		case errors.Is(err, errLoading):
			w.sendWait[name] = true
			ready = false
		case err == nil:
			w.sendHeld = append(w.sendHeld, d.Path)
			delete(w.sendWait, name)
		default:
			delete(w.sendWait, name) // failed: the check says why
		}
	}
	return ready
}

// releaseSendFiles lets go of what sendFiles held: a file read for the send
// only is closed again (sweep), unless something else holds it. Not before
// the outbox has handled the batch (poll): AtSend checks each comment
// against the document it was sealed from.
func (w *Workspace) releaseSendFiles() {
	if w.sendBufs == nil {
		return
	}
	held := w.sendHeld
	w.sendHeld = nil
	clear(w.sendWait)
	for _, p := range held {
		w.sendBufs.Release(p)
	}
	w.sendBufs.retry() // the next send reads a failed file again
}

// notSentHead begins every sentence about a comment that was not sent.
const notSentHead = "not sent"

// seal makes the batch of the drafts read vouches for and says what it left.
func (w *Workspace) seal(s agentport.SessionInfo, read map[string]fileRead, fallbackScope string) {
	defer w.sendNotes()()
	curScope := fallbackScope
	if w.rv.shown != nil {
		curScope = w.rv.shown.Scope
		w.attachBases(w.rv.shown)
	}
	except, first := map[comments.ID]bool{}, ""
	for _, d := range w.cfg.Book.Draft() {
		r, why := read[d.Path], ""
		switch {
		case d.Excluded:
			continue
		case d.Blocked == "too long":
			why = fmt.Sprintf("%d bytes over %s limit", len(d.Body)-w.cfg.Book.MaxBody(), sizeName(w.cfg.Book.MaxBody()))
		case d.Base != nil && d.Status == comments.Orphaned:
			why = "line not in base — delete or re-comment"
		case d.Base != nil && curScope == "":
			why = "review still loading — try again"
		case d.Base != nil && (d.Status == comments.Unchecked || d.NowBase != curScope):
			why = "base moved — review or re-comment"
		case d.Base != nil:
		case r.why != "":
			why = r.why
		case askedWhy(r.doc) != "":
			why = askedWhy(r.doc) + " — resolve, resend" // the file is not the text the comment is on (a question stands)
		case d.Status == comments.Orphaned:
			why = "commented text deleted — delete or re-comment"
		case r.doc == nil || d.Status == comments.Unchecked || r.doc.Buf.Snapshot().Rev() != r.rev:
			why = "file changed while sending — try again"
		}
		if why != "" {
			except[d.ID] = true
			if first == "" { // what the key line shows at any width stands before the " · "
				first = fmt.Sprintf("%s, %s · kept as draft, %s:%d", notSentHead, why, display.SafeLine(shortPath(d.Path)), d.Anchor.Lines.First)
			}
		}
	}
	if len(except) > 1 {
		first += fmt.Sprintf(" and %d more", len(except)-1)
	}
	notSaved := w.notSaved()
	b, err := w.cfg.Book.Seal(comments.SealOptions{Except: except})
	w.bookChanged()
	if err != nil {
		if first != "" && errors.Is(err, comments.ErrEmptyBatch) {
			w.say("%s%s", first, notSaved.after())
		} else {
			w.say("%s: %v%s", notSentHead, err, notSaved.after())
		}
		return
	}
	if err := w.outbox.Send(b, s.ID); err != nil {
		w.say("Batch %d could not be sent: %v%s", b.Seq, err, notSaved.after())
		return
	}
	if first != "" {
		w.say("%s · sent batch %d (%d comment(s)) to %s%s", first, b.Seq, len(b.Items), s.Title, notSaved.after())
		return
	}
	if len(notSaved.asked) > 0 { // what the key line shows at any width stands before the " · "
		w.say("%s · sent batch %d (%d comment(s)) to %s", strings.TrimPrefix(notSaved.after(), " · "), b.Seq, len(b.Items), s.Title)
		return
	}
	if notSaved.unsaved != "" {
		w.say("Batch %d sent — %s unsaved, agent reads disk", b.Seq, notSaved.unsaved)
		return
	}
	w.say("Sent batch %d (%d comment(s)) to %s", b.Seq, len(b.Items), s.Title)
}

// askedWhy is why the person is asked about d's file, in the strip's words
// ("deleted on disk", ...), "" when not asked or d is nil. It is the one
// answer for the send: such a file is not saved (SaveNoConflict), the strip
// names it, and no comment in it is sent (seal).
func askedWhy(d *view.Document) string {
	if d == nil || !d.DiskConflict() {
		return ""
	}
	_, why := d.Status()
	switch why = strings.TrimSuffix(why, "; not saved"); {
	case why == "deleted":
		return "deleted on disk"
	case why == "replaced with non-text content":
		return why
	case strings.HasPrefix(why, "not saved: "), strings.HasPrefix(why, "saved into the folder"):
		return "path leads elsewhere" // R109: the path no longer names the file the tab opened
	}
	return "changed on disk"
}

// sendLeft is what a send left unsaved: each open file it did not save for
// a question (askedWhy), and one other unsaved file, if any.
type sendLeft struct {
	asked   []string // "NAME not saved: WHY"
	unsaved string   // a workspace name
}

// notSaved reads the open tabs at the seal: a question answered since the
// press (cmd-S, a reload), or a tab closed, is the person's and not named.
func (w *Workspace) notSaved() sendLeft {
	var l sendLeft
	for _, name := range slices.Sorted(maps.Keys(w.tabs)) {
		t := w.tabs[name]
		mod := t.doc.Modified()
		if why := askedWhy(t.doc); mod && why != "" {
			l.asked = append(l.asked, display.SafeLine(shortPath(t.path))+" not saved: "+display.SafeLine(why))
		} else if st, _ := t.doc.Status(); l.unsaved == "" && (mod || st == view.SaveFailed || st == view.SaveDiskChanged) {
			l.unsaved = t.path
		}
	}
	return l
}

// after is " · " and the files a question kept unsaved (and another
// unsaved file beside them), "" with none.
func (l sendLeft) after() string {
	if len(l.asked) == 0 {
		return ""
	}
	parts := l.asked
	if l.unsaved != "" {
		parts = append(slices.Clip(parts), display.SafeLine(shortPath(l.unsaved))+" unsaved")
	}
	return " · " + strings.Join(parts, " · ")
}

// retryUncertain sends the oldest uncertain batch again: the user's choice,
// knowing the agent may get it twice.
func (w *Workspace) retryUncertain() {
	defer w.sendNotes()()
	for _, b := range w.cfg.Book.Batches() {
		if b.Delivery != comments.Uncertain {
			continue
		}
		err := w.outbox.Retry(b.ID)
		if errors.Is(err, agentport.ErrTooLate) || errors.Is(err, comments.ErrNotFound) || err != nil {
			// a batch of an earlier run: this outbox never had it
			e2 := w.cfg.Book.RetryDelivery(b.ID)
			w.bookChanged()
			if e2 == nil {
				if nb, ok := w.cfg.Book.Batch(b.ID); ok {
					err = w.outbox.Send(nb, agentport.SessionID(nb.Target))
				}
			}
		}
		if err != nil {
			w.say("Could not resend batch %d: %v", b.Seq, err)
			return
		}
		w.say("Resending batch %d (may arrive twice)", b.Seq)
		return
	}
	w.say("No uncertain batch")
}

// abandonUncertain gives up on the oldest uncertain batch: its comments
// come back as drafts, and nothing is sent.
func (w *Workspace) abandonUncertain() {
	for _, b := range w.cfg.Book.Batches() {
		if b.Delivery != comments.Uncertain {
			continue
		}
		if err := w.outbox.Abandon(b.ID); err != nil {
			w.say("Could not abandon batch %d: %v", b.Seq, err)
			return
		}
		w.bookChanged()
		w.say("Batch %d abandoned — comments back to drafts", b.Seq)
		return
	}
	w.say("No uncertain batch")
}

// keyNote is " · KEY what" for command id's key in the keymap, or "" when
// the keymap gives id no key.
func (w *Workspace) keyNote(id, what string) string {
	if k := w.keyHint(id); k != "" {
		return " · " + k + " " + what
	}
	return ""
}

// trayNote is the one quiet line the comments strip gives the way to the
// agent: the oldest uncertain batch, why, and the keys that settle it; or
// else an internal error of the outbox (Outbox.Fault). "" when all is well.
func (w *Workspace) trayNote() (string, port.Color) {
	if q := w.agentQuestionLine(); q != "" {
		// the agent waits on it: before anything else
		return q + w.keyNote(CmdAllow, "allows once") + w.keyNote(CmdDeny, "denies"), w.th.NeedsYou
	}
	for _, b := range w.cfg.Book.Batches() {
		if b.Delivery != comments.Uncertain {
			continue
		}
		why := "delivery unconfirmed"
		if d := b.Detail; agentport.SessionLost(d) {
			why = "session disconnected"
			if c := agentport.LostCause(d); c != "" {
				why += ": " + display.SafeLine(c)
			}
		} else if d != "" {
			why = display.SafeLine(d)
		}
		return fmt.Sprintf("batch %d uncertain (%s)", b.Seq, why) + w.keyNote(CmdRetry, "resend") + w.keyNote(CmdAbandon, "abandon"), w.th.NeedsYou
	}
	// The newest batch, if the route refused it for good: its comments are
	// drafts again, and the person reads why they did not go.
	var newest comments.Batch
	for _, b := range w.cfg.Book.Batches() {
		if b.Seq > newest.Seq {
			newest = b
		}
	}
	if newest.Delivery == comments.Rejected {
		why := newest.Detail
		if _, d, ok := w.BatchDelivery(newest.ID); ok && d != "" {
			why = d
		}
		if why != "" {
			return fmt.Sprintf("batch %d not sent, refused: %s", newest.Seq, display.SafeLine(why)), w.th.NeedsYou
		}
	}
	// A batch held because the host's route said no (not for waiting its
	// turn): the reason is there to read, not only the word "queued".
	if w.outbox != nil {
		for _, b := range w.cfg.Book.Batches() {
			if b.Delivery != comments.Held {
				continue
			}
			if d, ok := w.outbox.Delivery(b.ID); ok && d.State == comments.Held && d.Cause != nil && d.Detail != "" {
				return fmt.Sprintf("batch %d held: %s", b.Seq, display.SafeLine(d.Detail)), w.th.NeedsYou
			}
		}
	}
	if err := w.outbox.Fault(); err != nil {
		return "outbox: " + display.SafeLine(err.Error()) + " (see the terminal)", w.th.NeedsYou
	}
	return "", 0
}

func (w *Workspace) poke() {
	if w.cfg.Poke == nil {
		w.say("no stand-in agent here")
		return
	}
	var paths []string
	for p := range w.tabs {
		paths = append(paths, p)
	}
	if err := w.cfg.Poke(paths); err != nil {
		w.say("%v", err)
		return
	}
	for _, t := range w.tabs {
		w.spawn("disk check", func() { t.doc.CheckDisk() })
	}
	w.reviewDirty.Store(true)
	w.say("Demo agent edited lines — review marks reset")
}

// deliveryLabel is the word shown for a comment's way to the agent, with
// the agent's last note if it answered (the tray's one line).
func (w *Workspace) deliveryLabel(v comments.View) (string, port.Color) {
	s, col := w.stateLabel(v)
	if v.State == comments.Sent && v.Outcome != comments.OutcomeNone {
		for i := len(v.Notes) - 1; i >= 0; i-- {
			if v.Notes[i].Author == comments.Agent {
				s += " · " + v.Notes[i].Text
				break
			}
		}
	}
	return s, col
}

// handedLabel is the state of a comment whose batch went by a route that
// cannot report arrival (R26: text typed into a terminal, the clipboard).
// Short, and no more than the route knows. What it knows is whether the
// hand-over still waits for the person (comments.Batch.Taken): text left
// in the terminal's line is there, pasted, until he presses enter; text on
// the clipboard is copied until he pastes it. Once the host submitted it,
// or he said he took it, it was entered or pasted, and that is the end:
// never "delivered", and no answer comes back this way.
func handedLabel(th *view.Theme, b comments.Batch) (string, port.Color) {
	_, session, _ := strings.Cut(b.Target, ":")
	clip := agentport.SessionID(session) == textsink.ClipboardSession
	switch {
	case clip && !b.Taken:
		return "copied, not yet pasted", th.NeedsYou
	case clip:
		return "pasted", th.Secondary
	case !b.Taken:
		return "pasted, not yet sent", th.NeedsYou
	}
	return "entered in the terminal", th.Secondary
}

// stateLabel is the state of a comment in the workspace's own words.
func (w *Workspace) stateLabel(v comments.View) (string, port.Color) {
	if v.State == comments.Sent && v.Outcome == comments.OutcomeNone && v.Delivery == comments.HandedOver {
		if b, ok := w.cfg.Book.Batch(v.Batch); ok {
			return handedLabel(&w.th, b)
		}
	}
	s, c := stateLabel(&w.th, v)
	if v.State == comments.Sent && v.Outcome == comments.OutcomeNone && v.Delivery == comments.Held {
		// Why it waits is the outbox's alone (the Book keeps "waiting to
		// send"): behind a hand-over not yet said taken, an uncertain
		// batch, a file that cannot be written.
		if st, why, ok := w.BatchDelivery(v.Batch); ok && st == comments.Held && why != "" {
			s += ": " + display.SafeLine(why) // one line: the label is a row
		}
	}
	return s, c
}

// BatchDelivery is the outbox's word on a batch: its state and why. It may
// say more than the Book: the reason a held batch waits is the outbox's
// alone, and a state the Book could not write (a full disk) is the
// outbox's until the Book can write it. ok is false for a batch the outbox
// does not have.
func (w *Workspace) BatchDelivery(id comments.BatchID) (st comments.DeliveryState, why string, ok bool) {
	if w.outbox == nil {
		return "", "", false
	}
	d, ok := w.outbox.Delivery(id)
	return d.State, d.Detail, ok
}

// Deliveries is the outbox's word on every batch it has, oldest first (nil
// without an outbox): state, why and the port's error (agentport.Delivery).
func (w *Workspace) Deliveries() []agentport.Delivery {
	if w.outbox == nil {
		return nil
	}
	return w.outbox.Deliveries()
}

// BatchCause is the error that left a batch held, rejected or uncertain,
// as the port returned it (agentport.Delivery.Cause): errors.Is finds the
// sentinel and errors.Unwrap / errors.As reach what the port wrapped. nil
// when there is none (it is not kept across a restart: BatchDelivery's
// text is).
func (w *Workspace) BatchCause(id comments.BatchID) error {
	if w.outbox == nil {
		return nil
	}
	d, _ := w.outbox.Delivery(id)
	return d.Cause
}

// stateLabel is the state a comment's own fields say (Workspace.stateLabel
// adds what only its batch knows).
func stateLabel(th *view.Theme, v comments.View) (string, port.Color) {
	switch v.State {
	case comments.Open:
		if v.Excluded {
			return "draft, kept back", th.Secondary
		}
		return "draft", th.NeedsYou
	case comments.Resolved:
		return "resolved", th.Secondary
	}
	if v.Outcome != comments.OutcomeNone {
		return "done: " + string(v.Outcome), th.Secondary // done is grey (note 14 §3)
	}
	switch v.Delivery {
	case comments.Sealed, comments.Held:
		return "queued", th.You
	case comments.Sending:
		return "sending", th.You
	case comments.Queued:
		return "queued (agent)", th.You
	case comments.Delivered:
		return "sent · agent working", th.You
	case comments.Uncertain:
		return "UNCERTAIN: delivery unconfirmed", th.Removed
	case comments.Done:
		return "done: no answer", th.Secondary
	case comments.HandedOver:
		return "handed over", th.Secondary
	case comments.Failed, comments.Rejected, comments.Withdrawn:
		return string(v.Delivery), th.Removed
	}
	return string(v.Delivery), th.Secondary
}

// DeliveryOf returns the label the tray shows for a comment.
func (w *Workspace) DeliveryOf(id comments.ID) string {
	v, ok := w.cfg.Book.Get(id)
	if !ok {
		return ""
	}
	s, _ := w.deliveryLabel(v)
	return s + w.routeOf(v)
}

// routeOf names the route a sent comment's batch went by (R26), as a
// suffix for its label, or "" if it is not sent or went by no named route.
func (w *Workspace) routeOf(v comments.View) string {
	if v.State != comments.Sent {
		return ""
	}
	b, ok := w.cfg.Book.Batch(v.Batch)
	if !ok {
		return ""
	}
	if r := agentport.RouteOf(agentport.SessionID(b.Target)); r != "" {
		return " · via " + string(r)
	}
	return ""
}

// AgentLine says what the agent side is doing, from the batches' delivery
// states.
func (w *Workspace) AgentLine() (string, port.Color) {
	working, held, uncertain := 0, 0, 0
	for _, b := range w.cfg.Book.Batches() {
		switch b.Delivery {
		case comments.Sending, comments.Queued, comments.Delivered:
			working++
		case comments.Sealed, comments.Held:
			held++
		case comments.Uncertain:
			uncertain++
		}
	}
	if q := w.agentQuestionLine(); q != "" {
		return q, w.th.NeedsYou
	}
	proc, ended, phase := w.agentProcLine()
	// derived, never assumed (R26): "ready" only when the process says
	// so and no answer of the person's is still on its way to it
	answering := w.answersOnTheWay() > 0
	head := proc
	switch {
	case proc == "" || ended || phase == "starting" || phase == "working":
	case answering:
		proc += ": answer on its way…"
	case phase == "asking":
		proc += ": waiting on a request"
	case phase == "ready":
		proc += ": ready"
	}
	switch {
	case proc != "" && uncertain > 0:
		return fmt.Sprintf("%s · %d batch(es) UNCERTAIN", proc, uncertain), w.th.Removed
	case ended:
		return proc, w.th.Removed
	case uncertain > 0:
		return fmt.Sprintf("agent: %d batch(es) UNCERTAIN", uncertain), w.th.Removed
	case phase == "starting":
		if held > 0 {
			return proc + " · batch waiting", w.th.Secondary
		}
		return proc, w.th.Secondary
	case working > 0 || phase == "working":
		s := "agent: working…"
		if head != "" {
			s = head + ": working…"
		}
		if q := w.quietFor(); q >= time.Minute {
			s += fmt.Sprintf(" (nothing heard for %dm)", int(q/time.Minute))
		}
		return s, w.th.You
	case held > 0:
		return "agent: batch waiting", w.th.You
	case answering && proc == "":
		return "agent: answer on its way…", w.th.Secondary
	}
	if end := w.lastTurnEnd(); end != "" {
		return "agent: last turn ended " + end, w.th.Secondary
	}
	if proc != "" {
		return proc, w.th.Secondary
	}
	return "agent: idle", w.th.Secondary
}

// ---------------------------------------------------------------- the tray

func (w *Workspace) paintTray(c port.Canvas) {
	r := w.lay.tray
	w.lay.rows = w.lay.rows[:0]
	if r.Dy() <= 0 || r.Dx() <= 0 {
		return
	}
	list := w.trayList()
	c.PushClip(r)
	defer c.Pop()
	c.Fill(r, w.th.Panel)
	c.Fill(port.R(r.Min.X, r.Min.Y, r.Max.X, r.Min.Y+1), w.th.Hairline)
	drafts, sent, done := 0, 0, 0
	for _, v := range list {
		switch {
		case v.State == comments.Open:
			drafts++
		case v.Outcome != comments.OutcomeNone:
			done++
		case v.State == comments.Sent:
			sent++
		}
	}
	pad := w.th.Space.Pad
	head := fmt.Sprintf("Comments   %d draft · %d sent · %d answered", drafts, sent, done)
	hw := w.label(c, head, r.Min.X+pad, r.Min.Y+1, w.th.Space.TrayHeader-1, r.Dx()-2*pad, w.th.Text)
	if note, col := w.trayNote(); note != "" {
		x := r.Min.X + pad + hw + 3*w.th.Space.Gap
		w.label(c, note, x, r.Min.Y+1, w.th.Space.TrayHeader-1, max(0, r.Max.X-pad-x), col)
		if !w.dropdown.open() { // which is painted over the tray
			w.sawQuestion(note, max(0, r.Max.X-pad-x), min(r.Dy(), w.th.Space.TrayHeader)-1)
		}
	}
	// the rows: the newest ones, always the selected one, and before
	// either the drafts that have no other place on the screen (trayPick)
	// (asked for the rows there is room for: a small window leaves out a
	// newer row, not the draft that is nowhere else)
	y := r.Min.Y + w.th.Space.TrayHeader
	room := int((r.Max.Y + 1 - y) / max(1, w.th.Space.TrayRow))
	for _, i := range w.trayPick(list, min(trayMax, room)) {
		v := &list[i]
		row := port.R(r.Min.X, y, r.Max.X, y+w.th.Space.TrayRow)
		kill := port.R(r.Max.X-3*pad, y, r.Max.X, y+w.th.Space.TrayRow)
		if v.ID == w.traySel {
			c.Fill(row, w.th.Floating)
			c.Fill(port.R(row.Min.X, row.Min.Y, row.Min.X+w.th.Space.Bar, row.Max.Y), w.th.You)
		}
		state, col := w.deliveryLabel(*v)
		state += w.routeOf(*v)
		line, status := w.nowOf(v)
		where := fmt.Sprintf("%s:%d", shortPath(v.Path), line)
		switch {
		case v.Base != nil && w.placeless(v) && w.foldOf(v) == nil && !w.hiddenBase(v):
			// on a line of the base that the change does not (or no
			// longer) show as removed: this row is all there is of it
			where += " base line"
		case v.Base != nil:
			where += " removed"
		case status == comments.Orphaned:
			where += " gone"
		case status == comments.Changed:
			where += " changed"
		}
		x := row.Min.X + pad
		limit, gap := kill.Min.X-(pad-w.th.Space.Unit), w.th.Space.Gap+w.th.Space.Unit
		x += w.label(c, where, x, y, w.th.Space.TrayRow, min(23*pad, limit-x), w.th.Secondary) + gap
		sw := min(w.width(state), max(0, (limit-x)*0.7))
		if v.Via != "" { // gives way before the place and the state
			if vw := w.label(c, viaLabel(v.Via), x, y, w.th.Space.TrayRow, max(0, limit-x-sw-gap), w.th.Text); vw > 0 {
				x += vw + gap
			}
		}
		body, room := clip(display.Safe(v.Body), 200), limit-x-sw-gap
		w.label(c, body, x, y, w.th.Space.TrayRow, room, w.th.Text)
		cut := v.Base != nil && (strings.HasSuffix(body, "…") || w.width(body) > room)
		w.label(c, state, limit-sw, y, w.th.Space.TrayRow, sw, col)
		w.label(c, "×", kill.Min.X+pad, y, w.th.Space.TrayRow, 2*w.th.Space.Gap, w.th.Secondary)
		w.lay.rows = append(w.lay.rows, trayRow{id: v.ID, r: row, kill: kill, cut: cut})
		y += w.th.Space.TrayRow
	}
}

func shortPath(p string) string {
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		return p[i+1:]
	}
	return p
}

// TrayRows returns the comments the tray lists and, for each, a point to
// click to select it and one to remove it (window coordinates).
func (w *Workspace) TrayRows() (ids []comments.ID, at, remove []port.Point) {
	for _, r := range w.lay.rows {
		ids = append(ids, r.id)
		at = append(at, port.Point{X: r.r.Min.X + 40, Y: (r.r.Min.Y + r.r.Max.Y) / 2})
		remove = append(remove, port.Point{X: (r.kill.Min.X + r.kill.Max.X) / 2, Y: (r.kill.Min.Y + r.kill.Max.Y) / 2})
	}
	return ids, at, remove
}

// ---------------------------------------------------------------- the comment box

// composerHeight is the height of the comment box's box: its heading and
// its typing area, which is as tall as what is typed (one row when empty,
// growing a row a line or a wrap, up to compMaxRows; past that it scrolls).
// Nothing else is in it: no reserved rows under the text.
func (w *Workspace) composerHeight() float32 {
	return w.wholeRows(w.composeHeadH() + w.composerTextH() + 2*w.th.Space.ComposePad + w.th.Space.Unit)
}

// compMaxRows is the most rows the typing area grows to.
const compMaxRows = 12

// composerTextH is the height of the comment box's typing area: the rows of
// its text as the box's editor last laid it out.
func (w *Workspace) composerTextH() float32 {
	lh := w.comp.ed.LineHeight()
	if lh == 0 {
		lh = w.th.RowHeight(w.th.Code)
	}
	h := max(lh, w.comp.ed.ContentHeight())
	return min(h, compMaxRows*lh)
}

// paintComposer draws the comment box into r, its box under the range in
// the file pane (view.Box.Paint: r and vis are the file editor's).
func (w *Workspace) paintComposer(c port.Canvas, s port.Shaper, r, vis port.Rect) {
	cm := w.comp
	if cm == nil {
		return
	}
	x := r.Min.X + w.th.Space.BoxInset
	textH := w.composerTextH()
	top, least := r.Min.Y+w.th.Space.Unit/2, 2*w.th.Space.Side
	headH := w.composeHeadH()
	box := port.R(x, top, min(r.Max.X-w.th.Space.BoxInset, x+compMaxSides*w.th.Space.Side), top+headH+textH+2*w.th.Space.ComposePad)
	if box.Dx() < least || box.Dy() <= headH {
		return
	}
	if cm.mbItem != 0 {
		// in an excerpt: where its editor is in the window is known once
		// the multibuffer is painted (placeComposer)
		cm.localBox = intersect(box, vis)
	} else {
		fr := w.bodyOf(w.fileSide())
		o := fr.Min
		w.lay.compBox = intersect(offset(intersect(box, vis), o), fr)
	}
	c.Fill(port.R(box.Min.X-1, box.Min.Y-1, box.Max.X+1, box.Max.Y+1), w.th.NeedsYou)
	c.Fill(box, w.th.Floating)
	lines := fmt.Sprintf("line %d", cm.first)
	if cm.last > cm.first {
		lines = fmt.Sprintf("lines %d–%d", cm.first, cm.last)
	}
	head := "Comment on "
	if cm.edit != "" {
		head = "Draft on "
	}
	what := head + lines + " of " + shortPath(cm.tab.path)
	if cm.base != nil {
		what = head + "removed " + lines + " of " + shortPath(cm.basePath) + " in " + display.SafeLine(cm.base.Label)
	}
	rows, maxW := []string{what}, box.Dx()-2*w.th.Space.ComposePad
	if lim := limitLine(cm); lim != "" {
		rows = w.wrapLabel(lim, maxW) // the limit shows whole, in as many rows as it takes
	}
	for i, row := range rows {
		w.label(c, row, box.Min.X+w.th.Space.ComposePad, box.Min.Y+float32(i)*w.th.Space.ComposeHead, w.th.Space.ComposeHead, maxW, w.th.NeedsYou)
	}
	if len(rows) != max(1, cm.headRows) && w.host != nil {
		w.host.Invalidate() // the box takes the head's rows at the next frame
	}
	cm.headRows = len(rows)
	inner := port.R(box.Min.X+w.th.Space.ComposePad, box.Min.Y+headH, box.Max.X-w.th.Space.ComposePad, box.Max.Y-w.th.Space.ComposePad)
	if cm.mbItem != 0 {
		cm.local = inner
	} else {
		w.lay.comp = offset(inner, w.bodyOf(w.fileSide()).Min)
	}
	if iv := intersect(inner, vis); inner.Dx() < least || inner.Dy() <= 0 || iv.Dx() <= 0 || iv.Dy() <= 0 {
		return
	}
	c.PushTransform(port.Translate(inner.Min.X, inner.Min.Y))
	c.PushClip(port.R(0, 0, inner.Dx(), inner.Dy()))
	cm.ed.Frame(paneHost{w.host}, port.FrameInfo{Now: w.now, Size: port.Point{X: inner.Dx(), Y: inner.Dy()}, Scale: w.scale}, c, s)
	c.Pop()
	c.Pop()
	if w.composerTextH() != textH && w.host != nil {
		w.host.Invalidate() // laid out at its width, the text wraps to more (or fewer) rows: the box follows
	}
}

// limitLine is what the comment box's head says of the limit: the text is
// over it (a draft another writer kept longer), or the last edit was
// refused for it; "" otherwise.
func limitLine(cm *composer) string {
	snap := cm.doc.Buf.Snapshot()
	switch n, max := snap.Text().Len(), cm.ed.MaxLen; {
	case max > 0 && n > max:
		return fmt.Sprintf("%d B over %s limit: shorten", n-max, sizeName(max))
	case cm.over > 0 && snap.Rev() == cm.overRev:
		return fmt.Sprintf("%s limit: %d B over", sizeName(max), cm.over)
	}
	return ""
}

// sizeName is comments.SizeName: the limit is named one way everywhere.
func sizeName(n int) string { return comments.SizeName(n) }

// composeHeadH is the comment box's head: one row, or the limit line's.
func (w *Workspace) composeHeadH() float32 {
	return w.th.Space.ComposeHead * float32(max(1, w.comp.headRows))
}

// wrapLabel breaks text into rows of whole words that fit maxW in the
// interface face (a word wider than maxW is a row of its own, cut by label).
func (w *Workspace) wrapLabel(text string, maxW float32) []string {
	if w.shaper == nil {
		return []string{text}
	}
	width := func(t string) float32 { return w.cache.Get(w.shaper, t, w.uiFont).Width }
	var rows []string
	row := ""
	for _, word := range strings.Fields(text) {
		if row != "" && width(row+" "+word) > maxW {
			rows, row = append(rows, row), word
			continue
		}
		row = strings.TrimSpace(row + " " + word)
	}
	return append(rows, row)
}
