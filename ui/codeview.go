package ui

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/review/gitlist"
	"github.com/somefunprojects/kaagaz/review/ledger"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/rope"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/decor"
	"github.com/somefunprojects/kaagaz/view/syntax"
	"github.com/somefunprojects/kaagaz/view/syntax/goscan"

	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/internal/work"
)

// The review pane as code (note 12 and its Revision): the review document
// shown as a composite of header rows and live excerpts of the files' own
// buffers (ui/reviewcomp), painted by a view.List, the only painted view
// of the review (R69). The document's plain text (review.go) is data for
// ReviewText, `dt review text` and the probes; no frame paints it.
//
// Every action has a pointer target (the mark control of an item, the
// buttons of the first rows, a gutter mark); keys are shortcuts for them,
// and letters are not: in this view letters type into the code.

// codeView is the review pane's composite side.
type codeView struct {
	src  *reviewcomp.Source
	bufs *wsBuffers
	list *view.List
	// doc, long, words and hide are what the composite was last built
	// from.
	doc   *reviewdoc.Doc
	long  bool
	words string
	hide  reviewcomp.Hidden
	// unsaved: the items of hidden sections with unsaved edits it showed
	// (reviewcomp.Options.Unsaved)
	unsaved []reviewdoc.ContentID
	focused bool
	// dirty: one or more async file reads landed for the code view and a
	// coalesced rebuild is pending at the end of runJobs in frame().
	dirty bool
	// tinted: files whose added lines became unknown (a region too big to
	// diff in a frame) or known again since their items were made
	// (reviewcomp.Source.SettleTints), not yet made again (patchTinted)
	tinted []string
	// shown: the options the composite shown was built with that a patch
	// of it must keep (shownOf), set when a build ends; building: those
	// of the build under way, which may be others
	shown, building reviewcomp.Options
	// The composite is built in steps, a bounded slice of each frame
	// (stepCode, R102): while src.Building, the pane shows the last
	// composite, whole. holdAim is the head the caret is on, held when the
	// new one is taken in (refreshCode decides it at the build's start,
	// stepCode applies it at its end); otherwise the list holds the caret's
	// line, or the reader's row, by itself (view.List, a source change).
	holdAim view.ItemID
	// spent is what this Frame or Event gave the build so far, in ticks
	// (stepCode): a call's slice is shared by the builds it begins
	spent int
	// fold: the items folded now (reviewcomp.Options.Fold). It changes
	// only by events (R69a): autoFold, the fold keys, a press on a head, an
	// item gone from the review (keepFolds) or changed under its fold
	// (dropDriftedFolds). Any item folds (job B), reviewed or not.
	fold map[reviewdoc.ContentID]bool
	// foldSig: per folded item, its lines' text when it folded
	// (Snapshot.LiveSig): a fold ends when they change (dropDriftedFolds).
	foldSig map[reviewdoc.ContentID][32]byte
	// notes: per folded item, what its head says the fold hides (unsaved
	// edits, drafts: foldNotes), as the composite was last built with.
	notes map[reviewdoc.ContentID]string
	// lastFold: the head the caret is on, where it landed when its item
	// folded or a step stopped (landHead). It is that until the person presses,
	// focuses or steps to anything else, or its item goes away (dropAim);
	// the keys act on it only while it is on screen (targetItem).
	lastFold reviewdoc.ContentID
	// landNext: the item whose head gets the caret (lastFold) the first
	// time the review has the keys with no item holding the caret: the
	// file picked in git's list before the swap (gitSwap), whose keys
	// were then on the file opened from it.
	landNext reviewdoc.ContentID
	// landWait: the request opening the picked file; landNext waits till
	// it is over (landPicked)
	landWait *place
	// foldLand: the item whose file a fold from inside it folded by a
	// build (setFileFold, FoldFile refused): at the build's end its file's
	// head is held in view, while the caret is still on it (lastFold)
	foldLand reviewdoc.ContentID
	// byMark: lastFold's item was folded by the person's mark (autoFold,
	// R69a), not by a fold key or a step: a comment key there says so
	byMark bool
	// pressFold: the items a mark made by a press folded while the caret
	// was in none of them (autoFold), until the next press or the caret's
	// next place: a comment key then says they folded
	pressFold []reviewdoc.ContentID
	// foldJob: a fold-all under way, a slice a call (stepFold)
	foldJob *foldJob
	// autoQ: items a bulk tick ticked, still to fold, and refoldQ: items
	// a bulk untick opened, still to apply; foldSlice a call (stepBulkFolds)
	autoQ   []*reviewdoc.Item
	refoldQ []reviewdoc.ContentID
	// ticks: sections' boxes pressed, the first under way, tickSlice items
	// a call (stepTicks)
	ticks []*tickJob
	// foldFiles: the files folded to their head row, by title (piece 10,
	// foldfile.go; reviewcomp.Options.FoldFiles): for the session, by the
	// file keys, a file head's chevron or a press on a folded one, and
	// opened by what targets inside one (openFileOf); dropped with a file
	// gone from the review (keepFolds). Changed by setFileFolded alone
	// (foldGen counts the changes: foldsShown; foldsSeen, what it last
	// found the same).
	foldFiles map[string]bool
	// opened: the files opened from a fold, each with the foldGen it was
	// opened at (openedIn, changedFolded); openedMax, the newest. startGen:
	// by load, the foldGen it began at (a save's refresh: that of the load
	// whose files it reuses, reviewPane.lastGen), kept for the loads
	// keepNames keeps: a composite of a load begun before a file's open
	// has not compared it, whatever composite it is.
	opened    map[string]uint64
	openedMax uint64
	startGen  map[*ledger.Ledger]uint64
	startSeen map[*ledger.Ledger]map[string]tabSeen // per load, its open tabs' bytes when it began (tabMoved)
	foldGen   uint64
	foldsSeen foldsKey
	changed   changedFoldedCache
	// fileNotes: per folded file, what its head says the fold hides
	// (foldNotes; reviewcomp.Options.FileNotes)
	fileNotes map[string]string
	// landAfter: a landing in a folded file that waits for the list to
	// show it opened (landLater, landPending)
	landAfter func(port.Host)
}

// foldJob is a fold-all under way (R102 follow-up: one call's work is
// bounded however many files there are): the shown document's items from
// next on are folded (fold) or opened, foldSlice a call, those on the
// screen at the press first. The same key again goes on with it: nothing
// done is done again; the other way starts over that way.
type foldJob struct {
	doc  *reviewdoc.Doc
	fold bool
	next int
}

// foldSlice is how many items one call folds or opens of a fold-all: a
// review of 2000 files folds whole in some 32 frames, the screen's at once.
// (64 since R103 Stage 0 part 3: a fold copies its segment and the list
// measures it again, about twice the work an item's fold was.)
const foldSlice = 64

func (w *Workspace) initCodeView() {
	cv := &w.rv.code
	cv.bufs = w.newBuffers(func() {
		w.rv.code.dirty = true
		w.wakeUp()
	})
	cv.bufs.deferRebuild = true
	cv.src = reviewcomp.New(cv.bufs)
	cv.src.Modified = func() []string { // the tabs with unsaved edits: few (a patch's question, R103 Stage 0 part 3)
		var out []string
		for name, t := range w.tabs {
			if t.doc.Modified() {
				out = append(out, name)
			}
		}
		return out
	}
	cv.src.FoldedChanged = w.changedFoldedList
	cv.src.Wake = w.wakeUp               // a big copy made off the UI goroutine is ready
	cv.src.KeepRemoved = w.baseCommented // a tall removed run with a comment on it is painted whole (R117 A)
	cv.src.BlockHighlight = w.hereBlockHighlight
	cv.src.OnPanic = func(what string, r any, stack []byte) { w.layerPanicked("review", what, r, stack) }
	l := view.NewList(cv.src, w.th.Code)
	l.SetTheme(w.th)
	l.ShareUndo(&w.undo)
	l.Wrap = true
	l.TabMarks = &w.cfg.TabMarks // as every code view (R123)
	l.Syntax = w.syntax
	// a Markdown table the review marks in no part shows its box (view/mdtable.go)
	l.Tables = true
	l.Keys = w.fileKeys
	l.ViewUndo = true                                   // the multibuffer's undo (R60a): one undo path
	l.Unfold = func(_ port.Host, id view.ItemID) bool { // an undo's change in an item a mark folded
		if it := cv.src.Current().ItemOf(id); it != nil && w.rv.code.fold[it.Content] {
			w.setFolds(false, it.Content)
			return true
		}
		return false
	}
	l.Say = func(note string) { w.say("%s", note); w.wakeUp() }
	l.Decor = func(it *view.TextItem) func(*buffer.Snapshot, int, int) []decor.Span {
		find := func(out []decor.Span, snap *buffer.Snapshot, from, to int) []decor.Span {
			return w.withFind(out, w.findSpans(paneRight, nil, w.findItem(l, it), snap, from, to))
		}
		if t := w.tabs[it.Path]; t != nil && it.Path != "" {
			fd := w.fileDecor(t)
			return func(snap *buffer.Snapshot, from, to int) []decor.Span {
				out := fd(snap, from, to)
				if it.Doc == t.doc {
					if sp, ok := w.blameDecorReview(t, it, snap, from, to); ok {
						out = append(out, sp)
					}
				}
				out = find(out, snap, from, to)
				if sp, ok := w.defHoverSpan(nil, l, it, snap, from, to); ok {
					out = append(out, sp)
				}
				return out
			}
		}
		return func(snap *buffer.Snapshot, from, to int) []decor.Span { return find(nil, snap, from, to) }
	}
	l.Marks = func(id view.ItemID, it *view.TextItem) func(*buffer.Snapshot, int, int) []decor.Mark {
		var marks func(*buffer.Snapshot, int, int) []decor.Mark
		if t := w.tabs[it.Path]; t != nil && it.Path != "" && it.Doc == t.doc {
			marks = w.marksOf(t, w.reviewExcerpt(t, id))
		} else if it.Window == nil {
			return nil
		}
		return func(snap *buffer.Snapshot, from, to int) []decor.Mark {
			// the marks of comments on its removed rows too (basecomments.go)
			var out []decor.Mark
			if marks != nil {
				out = marks(snap, from, to)
			}
			return append(out, w.baseMarks(id, snap)...)
		}
	}
	l.LaneKey = w.listLaneKey
	l.OnAction = w.codeAction
	l.OnPathClick = w.openFileHead
	l.OnPlaceDouble = w.openItemHead
	l.OnHeadPress = w.openFoldedHead
	l.OnLineNumDouble = w.openReviewLine
	l.OnFocus = w.dropAim
	l.Boxes = func(id view.ItemID, it *view.TextItem) func(*buffer.Snapshot, float32) []view.Box {
		var boxes func(*buffer.Snapshot, float32) []view.Box
		if t := w.tabs[it.Path]; t != nil && it.Path != "" && it.Doc == t.doc {
			boxes = w.boxesOf(t, paneRight, w.reviewExcerpt(t, id), id)
		} else if it.Window == nil {
			return nil
		}
		return func(snap *buffer.Snapshot, width float32) []view.Box {
			var out []view.Box
			if boxes != nil {
				out = boxes(snap, width)
			}
			return append(out, w.baseBoxes(id, snap, width)...)
		}
	}
	l.OnBlock = func(h port.Host, id view.ItemID, _ *view.Editor, key uint64, row int, mark string, mods port.Mods) bool {
		return w.onBlock(h, id, key, row, mark, mods)
	}
	l.OnGutter = func(h port.Host, _ view.ItemID, ed *view.Editor, _ int, mark string) bool {
		if mark == "" {
			return false
		}
		// as in the file pane; a draft opens in its file's tab, where the
		// code view's comments are typed
		w.pressMark(h, ed, comments.ID(mark), 0)
		return true
	}
	l.OnBox = func(h port.Host, id view.ItemID, p port.Point) bool {
		key, _, _ := l.EditorOf(id).BoxAt(p)
		l.OffText = l.OffText || strings.HasPrefix(key, "b:") // of removed lines: never the caret's line
		return w.boxPress(h, w.whereIs(w.reviewTab()), id, 0, p)
	}
	l.OnHover = func(mark string) { w.hoverComment = comments.ID(mark) }
	l.OnComment = w.reviewCommentButton(l)
	l.OnExpand = func(h port.Host, id view.ItemID, above bool) { w.excerptStep(nil, l, id, expandCmd(above)) }
	l.OnNote = func(h port.Host, id view.ItemID, key uint64) bool { // "⋯ N more removed lines": the rest shown (R117 A)
		if !cv.src.OpenRemoved(id, key) {
			return false
		}
		l.Rewindow()
		return true
	}
	l.CommentReady = func() bool { return w.comp == nil }
	if fn := w.wake.Load(); fn != nil {
		l.SetWake(*fn)
	}
	cv.list = l
}

// reviewCommentButton is the review list's OnComment: the gutter's comment
// button (R47.7) on the lines of an excerpt of a file, as in the file's
// tab and the multibuffer. Its click is the comment key's step there
// (beginComment: commentHere, item 0), so the box opens in the file's tab
// where the code view's comments are typed. No button on what the key
// refuses (caretEditor): an item that is no file's excerpt, or a read-only
// copy (another document than the file's). Heads, folded or not, and
// removed rows are no text item's lines: they never had it. A last press
// off code (offCode) refuses the key but not the button, which names its
// own line (testrig's MBButtonAfterClickOut).
func (w *Workspace) reviewCommentButton(l *view.List) func(view.ItemID, *view.TextItem) view.CommentHandler {
	return func(id view.ItemID, it *view.TextItem) view.CommentHandler {
		if t := w.tabs[it.Path]; t == nil || it.Path == "" || it.Doc != t.doc {
			return nil
		}
		return func(h port.Host, tv view.TextView, from, to int) {
			t := w.tabs[it.Path]
			if t == nil || it.Doc != t.doc {
				w.noComment(h, w.copyNoCommentFor(id))
				return
			}
			if !w.codeMoved(h, l.EditorOf(id), from, to) {
				w.commentHere(h, t, tv, from, to, 0)
			}
		}
	}
}

func newSyntax() *syntax.Service { return syntax.NewService(goscan.Source{}) }

func (w *Workspace) codeOptions() reviewcomp.Options {
	c := w.claim()
	o := reviewcomp.Options{ClaimMore: claim.More, Claim: []string{w.plainLine()}, Added: decor.Span{LineBg: w.th.Tints.AddedTint, Bar: w.th.Added, Tick: decor.TickChange}, Fold: w.rv.code.fold, FoldSig: w.rv.code.foldSig, FoldNotes: w.rv.code.notes, BasePath: w.baseName, Base: w.paintBase(), ReloadKey: w.keyName(CmdReviewReload), Hide: w.rv.hide, Unsaved: w.unsavedHidden(), BaseGone: w.baseGoneLine(), FoldFiles: w.rv.code.foldFiles, FileNotes: w.rv.code.fileNotes}
	if w.rv.long {
		o.ClaimMore = claim.Less
		switch {
		case w.rv.err != "":
			o.Claim = append(o.Claim, claim.NotReloadedWhy(display.SafeLine(w.rv.err)))
		case w.rv.moved != "":
			o.Claim = append(o.Claim, claim.WithdrawnReload(w.keyName(CmdReviewReload)))
		case w.rv.unchecked:
			o.Claim = append(o.Claim, claim.NotCheckedReload(w.keyName(CmdReviewReload)))
		case o.Claim[0] == claim.NoChanges:
			o.Claim = append(o.Claim, claim.NoChangesFull)
		}
		short, long := claim.Short(c, display.SafeLine), claim.LongForm(c, display.SafeLine).Lines()
		o.Claim = append(append(o.Claim, short), long...)
	}
	return o
}

// sinceLine says what the shown document compares (claim.Since).
func (w *Workspace) sinceLine() string {
	return claim.Since(w.claim(), display.SafeLine)
}

// plainLine is the one line above the items (R77): "No changes yet." only with nothing wrong.
func (w *Workspace) plainLine() string {
	rv, d := &w.rv, w.rv.shown
	if d == nil || len(d.Items) > 0 || len(d.Rows) == 0 || rv.err != "" || rv.moved != "" || rv.unsure || rv.torn > 0 ||
		rv.loading || rv.again || rv.againNext || rv.looking || rv.code.src.Changed(d) || d.Ledger != nil && d.Ledger.ChangeSet != nil && d.Ledger.ChangeSet.Torn {
		return w.sinceLine()
	}
	if _, ok := d.Rows[0].(*reviewdoc.BannerRow); ok {
		return w.sinceLine() // the check failed
	}
	for _, t := range w.tabs {
		if t.doc.Modified() {
			return w.sinceLine() // the person's own change is on the screen
		}
	}
	return claim.NoChanges
}

// refreshCode builds the composite of the shown document, if the pane is
// to show one and it is not built from that document already: it begins
// the build (beginCode) and does this call's slice of it.
func (w *Workspace) refreshCode() {
	if w.beginCode() {
		w.stepCode()
	}
}

// beginCode is refreshCode's beginning alone: the build begun, if one is
// to be, and none of it done (the frames do it). It reports whether it
// began one.
func (w *Workspace) beginCode() bool {
	cv := &w.rv.code
	if cv.src == nil || w.rv.shown == nil || !w.reviewShown() {
		return false
	}
	words := cv.wordsNow(w)      // More's first lines say them
	unsaved := w.unsavedHidden() // a file of a hidden section edited, or saved: shown, or hidden again
	same := cv.long == w.rv.long && cv.words == words && cv.hide == w.rv.hide && slices.Equal(cv.unsaved, unsaved) &&
		w.foldsShown() // a fold FoldFile could not make: built whole
	if cv.doc == w.rv.shown && same {
		return false
	}
	if cv.doc != nil && same && w.patchCode(w.rv.shown) {
		// the rows that changed made again, in the frame's call (R103
		// Stage 0 part 3); a build under way of another document goes on,
		// and its end is patched to the latest (stepCode)
		if !cv.src.Building() {
			cv.doc = w.rv.shown
		}
		return false
	}
	if cv.doc != nil && cv.src.Building() {
		// a build under way is never dropped for a newer document (R102
		// follow-up: agent writes landing faster than one build takes kept
		// the review from ever appearing): it ends, then the latest is
		// built (stepCode)
		return false
	}
	cv.keepFolds(w.rv.shown)
	cv.holdAim = 0
	if _, ok := w.rv.shown.Item(cv.lastFold); !ok {
		w.dropAim() // the item of the head the caret is on went away
	} else if hd, ok := w.aimHead(); ok {
		cv.holdAim = hd // the caret's row, over the pointer's
	}
	o := w.codeOptions()
	if cv.doc != nil {
		// where the reader is: his rows stay there over a reload
		o.Reader, _ = cv.list.ReaderRow()
	}
	cv.src.Begin(w.rv.shown, o)
	cv.recordBuild(w, w.rv.shown, o, words)
	w.wakeUp() // the frames build it
	return true
}

// recordBuild records a build begun, of doc with o and o's words, for every
// caller that begins one (beginCode's same, the build's end; ui/DECISIONS.md).
func (cv *codeView) recordBuild(w *Workspace, doc *reviewdoc.Doc, o reviewcomp.Options, words string) {
	cv.doc, cv.building, cv.long, cv.words, cv.hide, cv.unsaved = doc, o, w.rv.long, words, o.Hide, o.Unsaved
}

// namedBy runs fn with the review's buffers naming by doc's load (the
// document fn builds or patches in), not the one shown (reviewed; R102
// names: a newer load landed mid-build).
func (cv *codeView) namedBy(doc *reviewdoc.Doc, fn func()) {
	was := cv.bufs.namesOf
	cv.bufs.namesOf = doc
	defer func() { cv.bufs.namesOf = was }()
	fn()
}

// stepNamed is a slice of the build under way, named by its own document.
func (cv *codeView) stepNamed(budget int) (done bool) {
	cv.namedBy(cv.doc, func() { done = cv.src.Step(budget, 0) })
	return done
}

// patchCode shows doc in the code view by making again only what changed
// from the composite shown (reviewcomp.Source.Patch): doc is its document
// with marks made since (reviewdoc.Doc.Since). It reports false when it
// cannot, and then the caller builds whole.
func (w *Workspace) patchCode(doc *reviewdoc.Doc) bool {
	cv := &w.rv.code
	cur := cv.src.Current()
	if cur.Doc == nil || doc == nil || !cv.paintedAs(w.codeOptions()) {
		// the composite painted makes other rows than the options of now (a
		// hide, an unsaved edit of a hidden file, the long form): a patch is
		// made with what it was built with (Source.Patch); a build shows them
		return false
	}
	if cur.Doc == doc {
		return true
	}
	cv.src.PatchBudget = codeStep // more than a frame's slice: built in slices (R102)
	if doc.Gen() == cur.Doc.Gen() {
		return false // a copy of the document made by hand (a test's): what changed is not known
	}
	rows, tail, ok := doc.Since(cur.Doc.Gen())
	if !ok {
		// a reload: what its loader worked out changed (PlanReload)
		p := w.rv.plan
		if p == nil || p.To() != doc {
			return false
		}
		o := w.codeOptions()
		o.Reader, _ = cv.list.ReaderRow()
		var res reviewcomp.ReloadResult
		var ok bool
		cv.namedBy(doc, func() { res, ok = cv.src.PatchReload(o, p) })
		if !ok {
			return false
		}
		for _, c := range res.Gone { // keepFolds, of the items that went
			delete(cv.fold, c)
			delete(cv.foldSig, c)
		}
		cv.keepFileFolds(doc) // as the patch dropped them (PatchReload)
		w.attachMade(cur.Doc, doc, res.Made)
		w.patched(cur.Doc, doc)
		w.dropDriftedFolds()
		return true
	}
	o := w.codeOptions()
	patchedIn := false
	cv.namedBy(doc, func() { patchedIn = cv.src.Patch(doc, o, reviewcomp.Change{Rows: rows, Tail: tail}) })
	if !patchedIn {
		return false
	}
	w.patched(cur.Doc, doc)
	return true
}

// paintedAs reports whether o makes the rows of the composite painted
// (cv.shown): Hide, Unsaved (hiderOf), ClaimMore (More's notes, hunk heads).
func (cv *codeView) paintedAs(o reviewcomp.Options) bool {
	return o.Hide == cv.shown.Hide && slices.Equal(o.Unsaved, cv.shown.Unsaved) && o.ClaimMore == cv.shown.ClaimMore
}

// patchLanded shows the files whose reads landed for the code view (their
// live excerpts, where copies or "loading" stood) by making their
// segments again, the rest of the composite as it is (R103 Stage 0 part
// 3). It reports false when it cannot: a landing it cannot name, a
// document not yet shown, a patch refused; the caller builds whole.
func (w *Workspace) patchLanded() bool {
	cv := &w.rv.code
	names := cv.bufs.landed()
	if names == nil && len(cv.bufs.sweepAfter) > 0 {
		return false // a landing it cannot name: built whole
	}
	names = append(names, cv.tinted...)
	cv.tinted = nil
	cur := cv.src.Current()
	o := w.codeOptions()
	if len(names) == 0 || cur.Doc == nil || cv.doc != cur.Doc || w.rv.shown != cur.Doc || w.reviewTab() == nil || !cv.paintedAs(o) {
		return false // built whole: off the screen, once the review is shown (beginCode)
	}
	cv.src.PatchBudget = codeStep
	ok := false
	cv.namedBy(cur.Doc, func() { ok = cv.src.Patch(cur.Doc, o, reviewcomp.Change{Tail: -1, Names: names}) })
	if !ok {
		return false
	}
	cv.bufs.sweepPending()
	w.patched(cur.Doc, cur.Doc)
	return true
}

// patched is what follows a patch of the code view from document old to
// doc: the head the caret is on holds where it is (as at a build's end),
// and the base comments' files stay attached (a mark changes no file).
func (w *Workspace) patched(old, doc *reviewdoc.Doc) {
	cv := &w.rv.code
	if _, ok := doc.Item(cv.lastFold); !ok {
		w.dropAim()
	} else if hd, ok := w.aimHead(); ok {
		cv.list.HoldItem(hd)
	}
	if w.baseDoc == old {
		w.baseDoc = doc
	}
	w.wakeUp()
}

// codeStep is the code view's build work per frame (reviewcomp.Step
// ticks, R102): 512 rows of the review (an item with its heads and
// excerpts each), or as many fewer as files prepared for live excerpts
// take (32 rows' ticks each), a few ms on an M-series Mac, the same work
// under any load; a review of 2000 files (6000 items) is in after about
// 13 frames, one of 150 files in the frame that takes it in.
var codeStep = 512 * 64 // a variable for tests

// A step is bounded by codeStep's ticks only, never by the clock: the
// work a frame does is the same for one input on every machine and under
// any load (a growth test measures one frame's work; R102 follow-up). A
// loaded machine makes the same slice take longer, not do less.

// stepCode goes on with the code view's build, if one is under way, for a
// frame's slice; at its end, the new composite is the pane's: the reader's
// place holds as refreshCode decided, and the base comments are attached.
// Until then each frame asks for the next one (wakeUp).
func (w *Workspace) stepCode() {
	cv := &w.rv.code
	if cv.src == nil || !cv.src.Building() {
		return
	}
	if w.reviewTab() == nil { // closed: no work for it (Busy false); a reopen builds again
		cv.src.Drop()
		cv.doc = nil
		return
	}
	// one slice per call of the host's (Frame, Event), however many
	// builds it begins
	left := codeStep - cv.spent
	if left <= 0 {
		w.wakeUp()
		return
	}
	done := cv.stepNamed(left)
	cv.spent += cv.src.Ticks()
	if !done {
		w.wakeUp()
		return
	}
	if cv.src.Restarted() {
		// it was of a document older than a patch showed since: the newest
		// is built (the pane shows the patched one meanwhile)
		cv.holdAim = 0
		cv.doc = nil
		w.refreshCode()
		w.wakeUp()
		return
	}
	if cv.holdAim != 0 {
		cv.list.HoldItem(cv.holdAim)
	}
	cv.holdAim = 0
	cv.shown = cv.building
	if c := cv.foldLand; c != (reviewdoc.ContentID{}) {
		cv.foldLand = reviewdoc.ContentID{}
		if hd, ok := cv.src.Current().FoldedHead(c); ok && cv.lastFold == c {
			w.holdFoldedHead(hd)
		}
	}
	w.attachBases(cv.doc)
	// a document that came while it was built (a mark made meanwhile) is
	// patched in now, in this call: no frame paints the build's older one
	// (R103 Stage 0 part 3); one that cannot be is built now (refreshCode)
	w.refreshCode()
	w.dropDriftedFolds()
	w.jumpPending()
	if cv.dirty {
		// files landed during this build: the frame takes them in
		// (patchLanded) and lets go of the ones it does not hold; this
		// one may have passed their rows before they landed
		w.wakeUp()
		return
	}
	// files read for the code view that this build does not hold are let
	// go now, not before: a build in steps holds a file only when it gets
	// to its rows
	if !cv.src.Building() {
		cv.bufs.sweepPending()
	}
}

// patchTinted makes again, before the frame paints, the items of the
// files whose added lines became unknown or known again (SettleTints):
// "loading…" in their heads, no code shown as settled, until the file's
// diff off the UI goroutine lands; then their code again. A build under
// way does not hold it back, whatever its options: the composite shown is
// patched with its own (the words above the items, the hidden sections,
// their unsaved items: those it was built with). Refused, they are made
// with the next build (dirty).
func (w *Workspace) patchTinted() {
	cv := &w.rv.code
	if cv.src == nil || w.reviewTab() == nil {
		return
	}
	cv.tinted = append(cv.tinted, cv.src.SettleTints()...)
	if len(cv.tinted) == 0 {
		return
	}
	cur := cv.src.Current()
	if cur.Doc == nil || cv.doc == nil {
		cv.dirty = true
		return
	}
	o := w.codeOptions()
	o.Claim, o.ClaimMore, o.Hide, o.Unsaved, o.BaseGone = cv.shown.Claim, cv.shown.ClaimMore, cv.shown.Hide, cv.shown.Unsaved, cv.shown.BaseGone
	o.Base = w.paintBaseOf(cur.Doc) // the base the shown document was loaded against, not a newer load's being built
	cv.src.PatchBudget = codeStep
	ok := false
	names := slices.Compact(slices.Sorted(slices.Values(cv.tinted)))
	cv.namedBy(cur.Doc, func() { ok = cv.src.Patch(cur.Doc, o, reviewcomp.Change{Tail: -1, Names: names}) })
	if !ok {
		cv.dirty = true
		return
	}
	cv.tinted = nil
	w.patched(cur.Doc, cur.Doc)
}

// wordsNow is the words above the items the frame would build with
// (beginCode's).
func (cv *codeView) wordsNow(w *Workspace) string {
	words := w.plainLine()
	if w.rv.long {
		words += w.rv.moved + "\x00" + w.rv.err
		if w.rv.unchecked {
			words += "\x00unchecked" // the long claim's NOT CHECKED line
		}
	}
	if w.rv.baseGone != "" {
		words += "\x00gone:" + w.rv.baseGone
	}
	return words
}

// ReviewProgress says how far the review's composite is being built: its
// files laid out, of all of them (total 0 until counted); building is false
// when no build is under way. The pane says it (reviewNoteText, Coverage).
func (w *Workspace) ReviewProgress() (done, total int, building bool) {
	if w.rv.code.src == nil {
		return 0, 0, false
	}
	return w.rv.code.src.Progress()
}

// buildWords is what the pane says of a build under way: "laying out 340
// of 2000 files…", or "" with none.
func (w *Workspace) buildWords() string {
	done, total, building := w.ReviewProgress()
	switch {
	case !building:
		return ""
	case total == 0:
		return "laying out the review…"
	}
	return fmt.Sprintf("laying out %d of %s…", done, plural(total, "file"))
}

// firstBuild reports whether the review's first composite is being built:
// there is none to show yet, so the pane shows the build's progress.
func (w *Workspace) firstBuild() bool {
	return w.codeBuilding() && w.rv.code.src.Current().Doc == nil
}

// holdFold is List.HoldFold for the review's list after a fold, at once:
// HoldFold reads the source's snapshot, which must be the folded one, and
// a fold is in the composite shown from its press on (refoldItems),
// whatever builds after it.
func (w *Workspace) holdFold() { w.rv.code.list.HoldFold() }

// codeBuilding reports whether the code view's composite is being built:
// the pane shows the last one meanwhile.
func (w *Workspace) codeBuilding() bool {
	return w.rv.code.src != nil && w.rv.code.src.Building()
}

// CodeView reports whether the review pane shows the code: a document is
// shown and no multibuffer is in its place.
func (w *Workspace) CodeView() bool { return w.reviewCode() != nil }

// ReviewList is the list that paints the review pane as code.
func (w *Workspace) ReviewList() *view.List { return w.rv.code.list }

// ReviewComposite is the composite the code view shows.
func (w *Workspace) ReviewComposite() *reviewcomp.Snapshot { return w.rv.code.src.Current() }

func (w *Workspace) codeAction(h port.Host, id view.ItemID, action string) {
	cv := &w.rv.code
	switch action {
	case reviewcomp.ActClaim:
		w.rv.long = !w.rv.long
		w.refreshReview()
	case reviewcomp.ActDismiss:
		// the banner (and the rows it keeps) as the screen shows it, not one
		// a reload brought since
		if w.unpaintedAt(id) {
			return
		}
		o, words := w.codeOptions(), cv.wordsNow(w) // both before the notice goes: the build's end sees the words change
		cv.src.Dismiss(o)                           // a build begun: what it is built with, as beginCode's
		cv.recordBuild(w, cv.src.Current().Doc, o, words)
		w.stepCode()
	case reviewcomp.ActUseHead:
		w.useHeadAsBase(h)
	case reviewcomp.ActMark:
		// The press was aimed at what the last frame painted. If the review
		// was loaded again since (rows keep their place over a reload, so
		// this row may be another item now), the press marks nothing: nobody
		// saw what it would mark (shown.go). A patch of another file since
		// changes nothing of its rows: the press acts (unpaintedAt).
		if w.unpaintedAt(id) {
			return
		}
		w.markItem(cv.src.Current().ItemOf(id))
	case reviewcomp.ActFold:
		if w.unpaintedAt(id) {
			return
		}
		w.foldCell(h, id)
	case reviewcomp.ActFoldFile:
		if w.unpaintedAt(id) {
			return
		}
		if it := cv.src.Current().ItemOf(id); it != nil {
			w.setFileFold(h, !w.fileFoldedNow(it.Header.Title), it.Header.Title)
		}
	case reviewcomp.ActOpenFile:
		w.openFileHead(h, id, false)
	default:
		if w.unpaintedAt(id) {
			return
		}
		if n, ok := strings.CutPrefix(action, reviewcomp.ActSection); ok {
			if sec, err := strconv.Atoi(n); err == nil {
				w.hideSection(reviewdoc.Section(sec), !w.rv.hide.Has(reviewdoc.Section(sec)))
			}
			return
		}
		if n, ok := strings.CutPrefix(action, reviewcomp.ActMarkLane); ok {
			if sec, err := strconv.Atoi(n); err == nil {
				w.tickSection(id, reviewdoc.Section(sec)) // bulktick.go
			}
			return
		}
		if items, what := w.bulkOf(cv.src.Current().ItemOf(id), action); what != "" {
			w.markMany(items, what)
		}
	}
}

// markItem ticks an item of the code view, or takes its tick back. A tick
// folds its item (rulings R55, R69a, R115). An item whose lines changed
// since the review loaded (Snapshot.Drifted: unsaved edits) is not ticked:
// a tick binds to the loaded bytes and would lapse at the save.
func (w *Workspace) markItem(it *reviewdoc.Item) {
	rv := &w.rv
	if rv.sess == nil || it == nil {
		w.say("Cursor is not in a review item")
		return
	}
	if w.reading() {
		return
	}
	if it.State == reviewdoc.Reviewed {
		if err := rv.sess.Unmark(it.Content); err != nil {
			w.say("not unmarked: %s", display.SafeLine(err.Error()))
			return
		}
		folded := rv.code.fold[it.Content]
		if folded {
			delete(rv.code.fold, it.Content) // the mark's fold goes with it (R69a's cmd-E at the head)
		}
		w.refreshReview()
		if folded {
			w.refoldItems([]reviewdoc.ContentID{it.Content})
		}
		w.msg = "" // a tick takes the strip, as its count once did; the header's counter says the count
		return
	}
	if rv.code.src != nil && rv.code.src.Current().Drifted(it.Content) || w.changedFolded()[it.Content] || w.zeroTextTabChanged(it) {
		w.say("Unsaved changes — save to tick")
		return
	}
	if err := rv.sess.Mark(it.Content); err != nil {
		w.say("not marked: %s", display.SafeLine(err.Error()))
		return
	}
	w.refreshReview()
	w.autoFold(it)
	w.msg = "" // as at an untick: no older note stays over a tick
}

// autoFold folds those of items that are ticked now (R69a, R115). It is called
// at two events and no other: the person's mark, and a load that folds
// (reviewPane.foldLoad); so an item opened by hand stays open, and none
// folds by an undo or an agent's update. A caret inside goes to the head,
// aimed at it; the screen keeps what is being read (List.HoldFold).
func (w *Workspace) autoFold(items ...*reviewdoc.Item) { w.autoFoldOf(items, false) }

// autoFoldOf is autoFold; more: items is a later slice of the same press
// (autoFoldQ), whose folds add to the press's (pressFold).
func (w *Workspace) autoFoldOf(items []*reviewdoc.Item, more bool) {
	cv := &w.rv.code
	if w.rv.shown == nil || cv.src == nil {
		return
	}
	var cs []reviewdoc.ContentID
	for _, x := range items {
		// as shown now: items may be of the document before the mark
		if it, ok := w.rv.shown.Item(x.Content); ok && !cv.fold[it.Content] && w.reviewedNow(it) {
			cs = append(cs, it.Content)
		}
	}
	if len(cs) == 0 {
		return
	}
	w.setFolds(true, cs...)
	if _, ok := w.aimHead(); !ok { // else that head is held (refreshCode)
		w.holdFold()
	}
	if it := w.caretItem(); it != nil && cv.fold[it.Content] {
		w.landHead(w.host, it.Content)
		cv.byMark = true
	} else if id, _ := cv.list.Focused(); id == 0 && cv.list.OffText {
		if more {
			cs = append(cv.pressFold, cs...)
		}
		cv.pressFold = cs
	}
}

// keepFileFolds drops the folds of files gone from the review (doc).
func (cv *codeView) keepFileFolds(doc *reviewdoc.Doc) {
	for t := range cv.foldFiles {
		if len(doc.FileContents(t)) == 0 {
			cv.setFileFolded(t, false)
			delete(cv.fileNotes, t)
		}
	}
}

// keepFolds drops the folds of items that are not in doc: an item whose
// bytes, mode or place changed is another item, and comes open.
func (cv *codeView) keepFolds(doc *reviewdoc.Doc) {
	if doc == nil {
		return
	}
	cv.keepFileFolds(doc)
	if len(cv.fold) == 0 {
		return
	}
	keep, sig := map[reviewdoc.ContentID]bool{}, map[reviewdoc.ContentID][32]byte{}
	for _, it := range doc.Items {
		if cv.fold[it.Content] {
			keep[it.Content], sig[it.Content] = true, cv.foldSig[it.Content]
		}
	}
	cv.fold, cv.foldSig = keep, sig
}

// reviewedNow reports whether it is reviewed and its lines are still the
// reviewed ones: only such an item folds or counts for the fold keys
// (R69); one changed under its mark is lapsed until the review reloads.
func (w *Workspace) reviewedNow(it *reviewdoc.Item) bool {
	cv := &w.rv.code
	return it != nil && it.State == reviewdoc.Reviewed && cv.src != nil && !cv.src.Current().Drifted(it.Content) && !w.changedFolded()[it.Content]
}

// dropDriftedFolds opens, for good, each folded item whose lines changed
// since it folded: a live item folded after the person's own edit stays
// folded, its head saying "unsaved", until its lines change again (R69a,
// job B); a guarded copy or zero-text item (NeedsTabGuard) named by
// changedFolded always unfolds so it never stays folded over unsaved edits
// (R115). Called every poll and after build/reload commits, before paint.
func (w *Workspace) dropDriftedFolds() {
	cv := &w.rv.code
	if len(cv.fold) == 0 || cv.src == nil {
		return
	}
	snap := cv.src.Current()
	var drop []reviewdoc.ContentID
	for _, c := range snap.LiveItems() { // only live lines drift: not a pass over every fold (R102)
		if !cv.fold[c] {
			continue
		}
		if snap.Drifted(c) && snap.LiveSig(c) != cv.foldSig[c] {
			delete(cv.fold, c)
			drop = append(drop, c)
		}
	}
	for c := range w.changedFolded() {
		if it, ok := snap.Doc.Item(c); cv.fold[c] && (snap.NeedsTabGuard(c) || ok && !w.foldedUnseen(snap, it)) { // a live item: its bytes' format moved (tabMoved)
			delete(cv.fold, c)
			delete(cv.foldSig, c)
			drop = append(drop, c)
		}
	}
	w.refoldItems(drop)
}

// setFolds folds the items of cs (fold) or opens them (R69, R69a). A fold
// only stops rows being painted.
func (w *Workspace) setFolds(fold bool, cs ...reviewdoc.ContentID) {
	cv := &w.rv.code
	if cv.fold == nil {
		cv.fold, cv.foldSig = map[reviewdoc.ContentID]bool{}, map[reviewdoc.ContentID][32]byte{}
	}
	w.foldNow(fold, cs)
	w.wakeUp()
}

// foldNow sets the fold state of cs and applies it to them alone
// (refoldItems): the composite shown has it at once, nothing is built
// again for it (R103 Stage 0 part 3: the second whole build a fold began
// is gone), and one call's work is the items of cs (R102 follow-up).
func (w *Workspace) foldNow(fold bool, cs []reviewdoc.ContentID) {
	cv := &w.rv.code
	if cv.fold == nil {
		cv.fold, cv.foldSig = map[reviewdoc.ContentID]bool{}, map[reviewdoc.ContentID][32]byte{}
	}
	for _, c := range cs {
		if fold {
			cv.fold[c], cv.foldSig[c] = true, cv.src.Current().LiveSig(c)
		} else {
			delete(cv.fold, c)
		}
	}
	w.refoldItems(cs) // the fold is in the composite shown, nothing built again (Refold)
}

// refoldItems applies the fold state (cv.fold, foldSig, notes) of the
// items cs at once to what is built: the composite shown and the build
// under way, which goes on (R102 round 2: fold keys held faster than a
// build takes never restart it). Nothing is built again for a fold, and no
// item but those of cs is gone over (R102 follow-up: one call's work is
// bounded however many files there are).
func (w *Workspace) refoldItems(cs []reviewdoc.ContentID) {
	cv := &w.rv.code
	if len(cs) == 0 || cv.src == nil || w.rv.shown == nil || w.reviewTab() == nil {
		return
	}
	cv.src.RefoldItems(w.codeOptions(), cs)
}

// foldWant is what a fold key asks: fold or open as the item is (the
// standalone keys), or one way only (the presets', R86).
type foldWant uint8

const (
	foldToggle foldWant = iota
	foldClose
	foldOpen
)

// foldKey runs fold command id where the keys are: in a multibuffer in
// the review's place (results.go), or in the review as code. It reports
// whether the key was taken.
func (w *Workspace) foldKey(h port.Host, id string) bool {
	if w.keysRole() == paneLeft && w.focusIs(kindFile) {
		return w.fileFoldKey(h, id)
	}
	if w.keysRole() != paneRight {
		return false
	}
	want, all := foldToggle, id == CmdFoldReviewed || id == CmdFoldCloseAll || id == CmdFoldOpenAll
	switch id {
	case CmdFoldClose, CmdFoldCloseAll:
		want = foldClose
	case CmdFoldOpen, CmdFoldOpenAll:
		want = foldOpen
	}
	if p := w.focusedResults(); p != nil {
		return w.mbFoldKey(h, p, all, want)
	}
	if w.focusedCode() == nil {
		return false
	}
	if all {
		w.foldAll(want)
	} else {
		w.foldFocused(h, want)
	}
	return true
}

// foldFileKey is the file keys (R114, piece 10): fold the file of the item
// the keys act on (the caret's, or the aimed head's) to its head row, or
// open it. It reports whether the key was taken.
func (w *Workspace) foldFileKey(h port.Host, fold bool) bool {
	if w.keysRole() != paneRight || w.focusedCode() == nil {
		return false
	}
	if it := w.targetItem(); it != nil {
		w.setFileFold(h, fold, it.Header.Title)
	} else {
		w.say("Cursor is not in a review item")
	}
	return true
}

// foldFocused is the item key (R69, job B). It acts on the item the caret
// is in; with the caret in no item, on the aimed head (aimed): the item it
// folded last, or the folded head the item keys stopped at. It folds an
// open item and opens a folded one (want: only one way), so pressed twice
// it gives back what it did. A fold takes the caret out of the item (a
// folded head holds none) and leaves the aim on its head. Any live item
// folds, one the person edited too (its head then says "unsaved":
// foldNotes); a guarded copy or zero-text item whose open tab differs from
// the review load unfolds instead (dropDriftedFolds).
func (w *Workspace) foldFocused(h port.Host, want foldWant) {
	cv := &w.rv.code
	if w.reviewCode() == nil {
		return
	}
	it := w.targetItem()
	if t, ok := w.aimedFile(); ok && w.caretItem() == nil {
		if want != foldClose { // the head of a folded file: the file opens (piece 10)
			w.foldFile(false, t)
		}
		return
	}
	switch {
	case it != nil && cv.fold[it.Content]:
		if want != foldClose {
			w.setFolds(false, it.Content)
		}
	case it != nil:
		if want != foldOpen {
			w.landHead(h, it.Content)
			w.setFolds(true, it.Content)
		}
	default:
		w.say("Cursor is not in a review item")
	}
}

// targetItem is the item the keys act on: the caret's, or the aimed
// head's (R69a: never the one below it).
func (w *Workspace) targetItem() *reviewdoc.Item {
	if it := w.caretItem(); it != nil && !w.rv.code.list.OffText {
		return it
	}
	return w.aimed()
}

// aimed is the item whose head the item key acts on with the caret in no
// item (foldFocused), or nil.
func (w *Workspace) aimed() *reviewdoc.Item {
	if _, ok := w.aimHead(); !ok || w.rv.shown == nil {
		return nil
	}
	it, _ := w.rv.shown.Item(w.rv.code.lastFold)
	return it
}

// aimHead is the head the caret is on, if the last frame painted it: only
// a head on screen is an aim, something the person sees.
func (w *Workspace) aimHead() (view.ItemID, bool) {
	hd, ok := w.headWithCaret()
	return hd, ok && slices.Contains(w.rv.code.list.Visible(), hd)
}

// headWithCaret is the head the caret is on, in view or not: where an
// arrow or a step goes on from.
func (w *Workspace) headWithCaret() (view.ItemID, bool) {
	cv := &w.rv.code
	if id, _ := cv.list.Focused(); id != 0 {
		return 0, false
	}
	snap := cv.src.Current()
	if hd, ok := snap.Head(cv.lastFold); ok {
		return hd, true
	}
	return snap.FoldedHead(cv.lastFold) // its file folded: the file's head (piece 10)
}

// landHead puts the caret on the head of item c, which holds none: the one
// place the aim is set.
func (w *Workspace) landHead(h port.Host, c reviewdoc.ContentID) {
	w.rv.code.list.Unfocus(paneHost{h}) // drops the aim there was (OnFocus)
	w.rv.code.lastFold, w.rv.code.byMark = c, false
}

// caretOnFoldedHead reports whether the keys are the review pane's and
// its caret is on the head of an item folded by the mark that put it there
// (R69a, autoFold), or in no item after a press that marked and folded
// items (pressFold). A comment gesture there has no code to act on and is
// refused with foldedNoComment (R84). A head reached by a fold key or a
// step keeps the press-off-code sentence (R84 E.1).
func (w *Workspace) caretOnFoldedHead() bool {
	cv := &w.rv.code
	if cv.list == nil || cv.src == nil || w.target() != paneRight || w.focusedList() != cv.list {
		return false
	}
	if _, ok := w.headWithCaret(); ok {
		return cv.byMark && cv.fold[cv.lastFold]
	}
	// the caret in no item, the last press a mark's that folded items
	if id, _ := cv.list.Focused(); id == 0 && cv.list.OffText {
		for _, c := range cv.pressFold {
			if cv.fold[c] {
				return true
			}
		}
	}
	return false
}

// foldedNoComment is the one sentence a comment gesture on a folded
// item's head is refused with: why, and what opens it.
func (w *Workspace) foldedNoComment() string {
	open := "click its head"
	if ks := w.keymap().Keys(CmdFoldItem); len(ks) > 0 {
		open += " or " + KeyString(ks[0])
	}
	return "Folded: open it to comment (" + open + ")"
}

// dropAim ends the aim, and is the one place that does (R69a, rev11f). It
// is called when the caret goes into an item (List.OnFocus), the keys to
// another pane (syncFocus), the aimed item away (refreshCode), a press
// elsewhere (pressEndsAim) and a step to a comment (cycleComment).
func (w *Workspace) dropAim() {
	var none reviewdoc.ContentID
	w.rv.code.lastFold, w.rv.code.byMark = none, false // (pressFold ends at a press, or the caret's next place)
}

// pressEndsAim ends the aim at a press anywhere but on the aimed head as
// the last frame painted it; a multibuffer's at any press.
func (w *Workspace) pressEndsAim(p port.Point) {
	w.rv.code.pressFold = nil // a press of its own: what it folds, autoFold says
	for _, r := range w.results() {
		r.setAim(0) // a press on a head aims there again (mbHeadPress)
	}
	if q, r := w.sideAt(p); q != noSide && w.sides[q].cur.kind == kindReview {
		if hd, ok := w.aimHead(); ok {
			if rc, ok := w.rv.code.list.ItemRect(hd); ok && p.Y-r.Min.Y >= rc.Min.Y && p.Y-r.Min.Y < rc.Max.Y {
				return
			}
		}
	}
	w.dropAim()
}

// reviewArrow is Up or Down with the caret in no item of the code view: off
// the head it is on, to the text above or below that. Before a frame
// painted the pane as it is now it does nothing (a fold just made would
// hand the caret to the next item). It reports whether the key was taken.
func (w *Workspace) reviewArrow(h port.Host, s port.Stroke) bool {
	l := w.focusedCode()
	if l == nil || (s.Key != port.KeyUp && s.Key != port.KeyDown) {
		return false
	}
	if id, _ := l.Focused(); id != 0 {
		return false
	}
	hd, ok := w.headWithCaret()
	if ok && w.unpaintedAt(hd) || !ok && w.unpainted() {
		return true
	}
	if ok {
		l.EnterBeside(paneHost{h}, hd, s.Key == port.KeyUp)
	}
	return ok
}

// openFoldedHead is a press (a click or a tap) on header row id: on the
// head of a folded item it opens the item (R69, note 14 step 4), as the
// item key does. Like every press it is aimed at the last painted frame
// (shown.go). Opening only lets its rows be painted: they count as seen
// by the frames that paint them, as ever (RISK row 9).
func (w *Workspace) openFoldedHead(h port.Host, id view.ItemID) bool {
	if w.unpaintedAt(id) || !w.foldedHead(id) {
		return false
	}
	w.setFolds(false, w.rv.code.src.Current().ItemOf(id).Content)
	return true
}

// foldedHead reports whether item id is the head of a folded item (HeadItem),
// which a press opens (openFoldedHead; the pointer's shape asks it too). A
// folded file's HeadFile is not one: its path opens the file, its caret
// unfolds it, and the rest of the row does nothing (piece 12).
func (w *Workspace) foldedHead(id view.ItemID) bool {
	cv := &w.rv.code
	if !w.reviewPaintedAt(id) {
		return false
	}
	snap := cv.src.Current()
	it := snap.ItemOf(id)
	if it == nil || !cv.fold[it.Content] {
		return false // the rest of an open head is off code (R80.1): its fold cell folds it (foldCell)
	}
	hd, ok := snap.Head(it.Content)
	return ok && hd == id
}

// foldCell is a press on the fold cell of the head of item id (job B):
// it folds the item, as the item key does (a caret inside goes to the
// head; the head stays where it was painted), or opens it.
func (w *Workspace) foldCell(h port.Host, id view.ItemID) {
	cv := &w.rv.code
	it := cv.src.Current().ItemOf(id)
	switch {
	case it == nil:
	case cv.fold[it.Content]:
		w.setFolds(false, it.Content)
	default:
		inside := false
		if c := w.caretItem(); c != nil && c.Content == it.Content {
			inside = true
		}
		w.setFolds(true, it.Content)
		w.holdFold()
		if inside {
			w.landHead(h, it.Content)
		}
	}
}

// caretItem is the review item the caret is in, or nil.
func (w *Workspace) caretItem() *reviewdoc.Item {
	id, _ := w.rv.code.list.Focused()
	return w.rv.code.src.Current().ItemOf(id)
}

// foldAllFolds is what the all key does now, and so what its hint says
// (one decision for both, from the counts kept with the composite: no pass
// over the items, R102): fold every item when any is open, else open them
// all.
func (w *Workspace) foldAllFolds() bool {
	snap := w.rv.code.src.Current()
	return snap.Folded() < snap.Heads()
}

// foldAll is the all key (R69, R69b, job B): foldAllFolds, or one way only
// (want), a fold-all job (foldJob) of which this call does the items on the
// screen and a slice. A caret in an item it folds lands on that item's head.
func (w *Workspace) foldAll(want foldWant) {
	if w.reviewCode() == nil || w.rv.shown == nil {
		return
	}
	cv := &w.rv.code
	if len(w.rv.shown.Items) == 0 {
		w.say("No items to fold")
		return
	}
	fold := w.foldAllFolds()
	switch want {
	case foldClose:
		fold = true
	case foldOpen:
		fold = false
	}
	if !fold && len(cv.foldFiles) > 0 {
		// open all opens the folded files too (piece 10): built whole, in
		// slices (R102); fold all folds items, never files
		for t := range cv.foldFiles {
			cv.setFileFolded(t, false)
		}
		w.refreshCode()
	}
	if j := cv.foldJob; j == nil || j.fold != fold {
		cv.foldJob = &foldJob{doc: w.rv.shown, fold: fold}
	}
	// the caret's item and those on the screen at once
	var cs []reviewdoc.ContentID
	seen := map[reviewdoc.ContentID]bool{}
	snap := cv.src.Current()
	add := func(it *reviewdoc.Item) {
		if it != nil && !seen[it.Content] && cv.fold[it.Content] != fold {
			seen[it.Content] = true
			cs = append(cs, it.Content)
		}
	}
	add(w.caretItem())
	for _, p := range cv.list.PaintedItems() {
		add(snap.ItemOf(p.ID))
	}
	w.foldNow(fold, cs)
	w.stepFold()
	if it := w.caretItem(); it != nil && cv.fold[it.Content] {
		w.holdFold()
		w.landHead(w.host, it.Content) // R69b: never inside the next item
	}
	w.wakeUp()
}

// stepFold goes on with the fold-all under way for a slice (foldSlice
// items); a reload goes on over the new document's items, from its first.
// Each call of the host's (the key's, a Frame) does one.
func (w *Workspace) stepFold() {
	cv := &w.rv.code
	j := cv.foldJob
	if j == nil {
		return
	}
	if w.rv.shown == nil || w.reviewTab() == nil {
		cv.foldJob = nil
		return
	}
	if j.doc != w.rv.shown {
		// a mark since keeps every item where it was: the job goes on; a
		// reload starts it over the new document
		if _, _, ok := w.rv.shown.Since(j.doc.Gen()); !ok {
			j.next = 0
		}
		j.doc = w.rv.shown
	}
	items := j.doc.Items
	end := min(len(items), j.next+foldSlice)
	work.Add(work.Items, end-j.next)
	var cs []reviewdoc.ContentID
	for _, it := range items[j.next:end] {
		if cv.fold[it.Content] != j.fold {
			cs = append(cs, it.Content)
		}
	}
	j.next = end
	if len(cs) > 0 {
		w.foldNow(j.fold, cs)
		if j.fold {
			w.dropDriftedFolds()
		}
	}
	if j.next >= len(items) {
		cv.foldJob = nil
		return
	}
	w.wakeUp()
}

// foldNotes gives each folded item's head the words for what its fold
// hides (job B: never hidden without a word): "unsaved" for live items
// folded over unsaved edits (guarded copy and zero-text items unfold in
// dropDriftedFolds instead), and the drafts on its lines (foldOf). Every
// poll; the composite is built again only when the words change.
func (w *Workspace) foldNotes() {
	cv := &w.rv.code
	w.fileNotesNow() // a folded file's head's (piece 10)
	if len(cv.fold) == 0 && len(cv.notes) == 0 {
		return
	}
	notes := map[reviewdoc.ContentID]string{}
	if d := w.rv.shown; d != nil && len(cv.fold) > 0 {
		drafts := map[reviewdoc.ContentID]int{}
		list := w.trayList()
		for i := range list {
			if list[i].State == comments.Open {
				if it := w.foldOf(&list[i]); it != nil {
					drafts[it.Content]++
				}
			}
		}
		// the folded items of files with unsaved edits, from those files
		// (few) and the load's file index, not a pass over every fold (R102)
		unsaved := map[reviewdoc.ContentID]bool{}
		byName := w.rv.byName[d.Ledger]
		for name, t := range w.tabs {
			if !t.doc.Modified() {
				continue
			}
			for _, c := range byName[name] {
				if cv.fold[c] {
					unsaved[c] = true
				}
			}
		}
		for c := range unsaved {
			if words := hiddenWords(true, drafts[c]); words != "" {
				notes[c] = words
			}
		}
		for c, n := range drafts {
			if !unsaved[c] && cv.fold[c] {
				if words := hiddenWords(false, n); words != "" {
					notes[c] = words
				}
			}
		}
	}
	if !maps.Equal(notes, cv.notes) {
		var cs []reviewdoc.ContentID // the folds whose words changed
		for c, n := range notes {
			if cv.notes[c] != n {
				cs = append(cs, c)
			}
		}
		for c := range cv.notes {
			if _, ok := notes[c]; !ok {
				cs = append(cs, c)
			}
		}
		cv.notes = notes
		w.refoldItems(cs)
	}
}

// bulkOf is the items a bulk action names, from the item of the row it
// was pressed on (nil for a section's row), and how the strip names them; ""
// for an action that is not a bulk mark.
func (w *Workspace) bulkOf(it *reviewdoc.Item, action string) ([]*reviewdoc.Item, string) {
	d := w.rv.shown
	if d == nil {
		return nil, ""
	}
	var out []*reviewdoc.Item
	pick := func(f func(*reviewdoc.Item) bool) {
		for _, x := range d.Items {
			if f(x) {
				out = append(out, x)
			}
		}
	}
	switch {
	case action == reviewcomp.ActMarkFile && it != nil:
		pick(func(x *reviewdoc.Item) bool { return x.Header.Title == it.Header.Title })
		return out, "the file " + display.SafeLine(it.Header.Title)
	case strings.HasPrefix(action, reviewcomp.ActMarkTag):
		tag := strings.TrimPrefix(action, reviewcomp.ActMarkTag)
		pick(func(x *reviewdoc.Item) bool { return slices.Contains(x.Tags, tag) })
		return out, "every item tagged " + display.SafeLine(tag)
	case strings.HasPrefix(action, reviewcomp.ActMarkLane):
		n, err := strconv.Atoi(strings.TrimPrefix(action, reviewcomp.ActMarkLane))
		if err != nil {
			return nil, ""
		}
		// its rows, which follow its head: no item of another section read
		// (a hidden one's Section is not free, R102)
		in := false
		for _, r := range d.Rows {
			switch x := r.(type) {
			case *reviewdoc.SectionHeader:
				if in {
					return out, "the " + reviewdoc.Section(n).String() + " section"
				}
				in = int(x.Section) == n
			case *reviewdoc.ItemRow:
				if in {
					out = append(out, x.Item)
				}
			case *reviewdoc.Placeholder:
				if in {
					out = append(out, x.Items...)
				}
			}
		}
		return out, "the " + reviewdoc.Section(n).String() + " section"
	}
	return nil, ""
}

// markFocused is the key for the mark control of the caret's item or of the
// aimed head's: at the head a mark folded, it takes that mark back (R69a).
func (w *Workspace) markFocused() {
	l := w.reviewCode()
	if l == nil {
		return
	}
	it := w.targetItem()
	if hd, ok := w.aimHead(); ok && it != nil && w.caretItem() == nil {
		if _, onFile := w.foldedFileAt(hd); onFile {
			// a folded file's head: the key ticks what it stands for, the
			// file, as its box does (piece 10)
			if w.unpaintedAt(hd) {
				return
			}
			if items, what := w.bulkOf(it, reviewcomp.ActMarkFile); what != "" {
				// ticked is decided over what the key acts on, the items
				// shown: none left it would tick and one ticked, it unticks
				// them, as an item's (piece 10)
				shown := w.shownItems(items)
				tick, _ := w.tickPlan(shown, false, &tickCount{})
				if len(tick) == 0 && slices.ContainsFunc(shown, func(it *reviewdoc.Item) bool { return it.State == reviewdoc.Reviewed }) {
					if w.rv.sess != nil && !w.reading() {
						c := tickCount{untick: true}
						err := w.untickSome(shown, &c)
						w.sayTicks(what, &c, err)
					}
				} else {
					w.markMany(items, what)
				}
			}
			return
		}
	}
	if w.unpaintedItem(it) {
		return // the key marks what the screen shows, as a press does
	}
	w.markItem(it)
}

// ---------------------------------------------------------------- gutter marks of comments

// markLook is the shape and colour of a comment's gutter mark: the shape
// says the state (draft, with the agent, answered, changed, orphaned).
func markLook(th *view.Theme, v *comments.View, status comments.AnchorStatus) (decor.MarkShape, port.Color) {
	switch {
	case status == comments.Orphaned || status == comments.Unchecked:
		return decor.MarkStruck, th.Removed
	case status == comments.Changed:
		return decor.MarkRingDot, th.NeedsYou
	case v.State == comments.Sent && v.Outcome != comments.OutcomeNone:
		return decor.MarkCheck, th.Tertiary // done is grey (note 14 §3)
	case v.State == comments.Sent:
		return decor.MarkDot, th.You
	}
	return decor.MarkRing, th.NeedsYou // a ring while a draft (note 14 §3)
}

// CommentMark is the state a comment's gutter mark shows, in words.
func (w *Workspace) CommentMark(id comments.ID) string {
	list := slices.Concat(w.commentList(), w.baseList())
	for i := range list {
		if list[i].ID == id {
			_, status := w.nowOf(&list[i])
			shape, _ := markLook(&w.th, &list[i], status)
			return [...]string{decor.MarkRing: "draft", decor.MarkDot: "with the agent", decor.MarkCheck: "answered",
				decor.MarkRingDot: "changed", decor.MarkStruck: "orphaned"}[shape]
		}
	}
	return ""
}

// fileMarks is the gutter marks of a file's comments in its tab.
func (w *Workspace) fileMarks(t *tab) func(snap *buffer.Snapshot, from, to int) []decor.Mark {
	return w.marksOf(t, nil)
}

// rangeLines is the lines of the range [a, b) of text: one that ends with
// a line break ends on the line it ends.
func rangeLines(text rope.Rope, a, b int) (first, last int) {
	first = text.OffsetToPoint(a).Line
	lp := text.OffsetToPoint(b)
	last = lp.Line
	if lp.Col == 0 && last > first {
		last--
	}
	return first, last
}

// excerptIn says, for a view of an excerpt of a file (not its tab),
// whether what is said about the range [a, b) of snap (a comment's mark, or
// its box) shows in that excerpt, and the lines the excerpt shows. nil is
// the file's tab: everything shows there.
type excerptIn func(snap *buffer.Snapshot, a, b int) (wFirst, wLast int, ok bool)

// reviewExcerpt is the excerptIn of item of the review pane's code view: a
// line that two excerpts show has its comments, mark and box, in one of
// them (reviewcomp's Snapshot.Home says which).
func (w *Workspace) reviewExcerpt(t *tab, item view.ItemID) excerptIn {
	return func(snap *buffer.Snapshot, a, b int) (int, int, bool) {
		first, last := rangeLines(snap.Text(), a, b)
		id, wf, wl, ok := w.rv.code.src.Current().Home(t.path, snap, first, last)
		return wf, wl, ok && id == item
	}
}

// laneKeyOf names what the file pane's Decor spans with a tick role depend
// on besides the text (view.Editor.LaneKey): the find on t (its matches
// slice, which find makes anew whenever they change), the comments (the
// book's version), and the review shown (its snapshot).
type laneKeyOf struct {
	f     *finding
	ms    *findMatch
	n     int
	book  uint64
	rv    any // the file pane: the composite; the review list: its live excerpts (LivesKey)
	shown bool
	chg   uint64 // the file pane: its change marks' diffs landed (changediff.go)
}

func (w *Workspace) laneKey(t *tab) any { return w.laneKeyIn(paneLeft, t) }

// listLaneKey is laneKey for a List (view.List.LaneKey): find in a list is
// find on the list side's.
func (w *Workspace) listLaneKey() any { return w.laneKeyIn(paneRight, nil) }

func (w *Workspace) laneKeyIn(pane paneID, t *tab) any {
	k := laneKeyOf{book: w.bookVer.Load(), shown: w.rv.shown != nil}
	if t != nil {
		k.chg = t.chg.landed
	}
	if in := w.inp; in != nil && in.find != nil && in.pane == pane && (pane != paneLeft || in.tab == t) {
		k.f, k.n = in.find, len(in.find.ms)
		if k.n > 0 {
			k.ms = &in.find.ms[0]
		}
	}
	if cv := &w.rv.code; cv.src != nil {
		if pane == paneLeft {
			k.rv = cv.src.Current()
		} else {
			// the review list's ticks are kept per segment (view.Blocked):
			// a patch of other rows leaves them (R103 Stage 0 part 3)
			k.rv = cv.src.Current().LivesKey()
		}
	}
	return k
}

// marksOf is the gutter marks of a file's comments, asked every frame for
// the snapshot being painted: a mark on the line each comment starts on,
// placed through the comment's anchor, so it moves with the text. A
// comment whose text is gone keeps a mark at its last known line.
//
// in is nil for the file's tab. For an excerpt (of the review pane, or of
// a multibuffer) it says whether the excerpt has the comment's mark; the
// mark is then on the first of the comment's lines that the excerpt shows.
// It is asked for the range of the comment's group (the comments that
// begin on its line, boxGroups), as boxesOf asks it for the group's box:
// a line's mark and the box it opens are in one excerpt.
func (w *Workspace) marksOf(t *tab, in excerptIn) func(snap *buffer.Snapshot, from, to int) []decor.Mark {
	return func(snap *buffer.Snapshot, from, to int) []decor.Mark {
		var out []decor.Mark
		list := w.commentList()
		text := snap.Text()
		var group map[comments.ID]*boxGroup
		if in != nil {
			gs := w.boxGroups(t.path, snap, nil)
			group = map[comments.ID]*boxGroup{}
			for i := range gs {
				for _, v := range gs[i].members {
					group[v.ID] = &gs[i]
				}
			}
		}
		for i := range list {
			v := &list[i]
			if v.Path != t.path || v.State == comments.Resolved {
				continue
			}
			status := v.Status
			a, b, ok := w.place(v, snap)
			if !ok {
				// orphaned: where it was last known to be
				status = comments.Orphaned
				line := max(v.Now.First, v.Anchor.Lines.First)
				a = text.LineStart(max(0, min(line-1, text.LineCount()-1)))
				b = a
			}
			at := a // a byte of the line the mark is on
			if in != nil {
				if b < from || a > to {
					continue
				}
				ga, gb := a, b
				if g := group[v.ID]; g != nil {
					ga, gb = g.a, g.b
				}
				wf, _, mine := in(snap, ga, gb)
				if !mine {
					continue
				}
				if text.OffsetToPoint(a).Line < wf {
					at = text.LineStart(wf)
				}
			}
			if at > to || max(b, at) < from {
				continue // neither its mark nor its range's bar is in view
			}
			if ok && !v.Anchor.Truncated() {
				// only for the marks in view: is the text still the text
				// commented on (as the tray's nowOf says it)
				status = comments.Changed
				if b-a == v.Anchor.QuoteLen && text.Slice(a, b).String() == v.Anchor.Quote {
					status = comments.Current
				}
			}
			shape, col := markLook(&w.th, v, status)
			out = append(out, decor.Mark{From: at, To: max(at, b), Shape: shape, Color: col, Active: w.activeComment(v.ID) || w.box.open[v.ID], ID: string(v.ID)})
		}
		return out
	}
}

// activeComment reports whether a comment's range is the tinted one now:
// its tray row is selected or under the pointer, the pointer is on its
// gutter mark, or the caret is on the line of its mark.
func (w *Workspace) activeComment(id comments.ID) bool {
	return id != "" && (id == w.traySel || id == w.hoverComment || id == w.caretComment)
}

// noteCaretComment finds the comment whose mark is on the caret's line, in
// the pane that has the keys. Once a frame.
func (w *Workspace) noteCaretComment() {
	w.caretComment = ""
	var ed *view.Editor
	path := ""
	switch w.target() {
	case paneLeft:
		ed, path = w.cur.ed, w.cur.path
	case paneRight:
		if w.focusIs(kindResults) {
			if fe, t := w.mbCaret(); fe != nil {
				ed, path = fe, t.path
			}
		}
		if l := w.focusedCode(); l != nil {
			id, fe := l.Focused()
			if p := w.rv.code.src.Current().PathOf(id); fe != nil && p != "" {
				ed, path = fe, p
			}
		}
	}
	t := w.tabs[path]
	if ed == nil || t == nil || ed.Doc != t.doc {
		return // no caret in a file: a read-only copy of the review's text is not one
	}
	tv := ed.TextView()
	snap := t.doc.Buf.Snapshot()
	if snap.Rev() != tv.Rev {
		return
	}
	line := tv.Text.OffsetToPoint(tv.Selections.Main().Head).Line
	list := w.commentList()
	for i := range list {
		v := &list[i]
		if v.Path != path || v.State == comments.Resolved {
			continue
		}
		if a, _, ok := w.place(v, snap); ok && tv.Text.OffsetToPoint(a).Line == line {
			w.caretComment = v.ID
			return
		}
	}
}

// MarkPoint is where the gutter mark of comment id is painted in the file
// pane, in window coordinates.
func (w *Workspace) MarkPoint(id comments.ID) (port.Point, bool) {
	p, ok := w.cur.ed.MarkPoint(string(id))
	fr := w.bodyOf(w.fileSide())
	return port.Point{X: p.X + fr.Min.X, Y: p.Y + fr.Min.Y}, ok
}

// TraySelected is the comment selected in the tray.
func (w *Workspace) TraySelected() comments.ID { return w.traySel }

// TintedComments returns the comments whose range is tinted in the file
// pane's file now.
func (w *Workspace) TintedComments() []comments.ID {
	var out []comments.ID
	for _, v := range w.commentList() {
		if v.Path == w.cur.path && w.activeComment(v.ID) {
			out = append(out, v.ID)
		}
	}
	return out
}

// ---------------------------------------------------------------- for scripts and scenarios

// CodeDump is what the code view showed in the last frame, a row per line
// (view.List.Dump); "" while no composite is built.
func (w *Workspace) CodeDump() string {
	l := w.reviewCode()
	if l == nil {
		return ""
	}
	return strings.Join(l.Dump(), "\n")
}

// codeHeads lists the item head rows of the composite, in order.
func (w *Workspace) codeHeads() []view.ItemID {
	return w.rv.code.src.Current().ItemHeads() // kept with the snapshot (R102)
}

// CodeReveal scrolls the code view so that its n-th item (from 1) is at
// the top at the next frame.
func (w *Workspace) CodeReveal(n int) error {
	l, heads := w.reviewCode(), w.codeHeads()
	if l == nil || n < 1 || n > len(heads) {
		return fmt.Errorf("the code view has no item %d (%d items)", n, len(heads))
	}
	l.ScrollToItem(heads[n-1])
	return nil
}

// CodeMarkPoint is where the mark control of the code view's n-th item was
// painted in the last frame, in window coordinates.
func (w *Workspace) CodeMarkPoint(n int) (port.Point, bool) {
	l, heads := w.reviewCode(), w.codeHeads()
	if l == nil || n < 1 || n > len(heads) {
		return port.Point{}, false
	}
	p, ok := l.ActionPoint(heads[n-1], reviewcomp.ActMark)
	rev := w.bodyOf(w.listSide())
	return port.Point{X: p.X + rev.Min.X, Y: p.Y + rev.Min.Y}, ok
}

// CodeActionPoint is where a header control with action of the code view's
// n-th item (its head, its notes, its file's header) was painted in the last
// frame, in window coordinates; an action ending in ':' matches any with
// that prefix, and a lane's control (markLane:) matches on any row.
func (w *Workspace) CodeActionPoint(n int, action string) (port.Point, bool) {
	l, heads := w.reviewCode(), w.codeHeads()
	if l == nil || n < 1 || n > len(heads) {
		return port.Point{}, false
	}
	snap := w.rv.code.src.Current()
	target := snap.ItemOf(heads[n-1])
	for i := 0; i < snap.Len(); i++ {
		it := snap.Item(i)
		if it.Head == nil {
			continue
		}
		for _, c := range it.Head.Cells {
			match := c.Action == action || strings.HasSuffix(action, ":") && strings.HasPrefix(c.Action, action)
			if !match || (snap.ItemOf(it.ID) != target && !strings.HasPrefix(action, reviewcomp.ActMarkLane)) {
				continue
			}
			if p, ok := l.ActionPoint(it.ID, c.Action); ok {
				rev := w.bodyOf(w.listSide())
				return port.Point{X: p.X + rev.Min.X, Y: p.Y + rev.Min.Y}, true
			}
		}
	}
	return port.Point{}, false
}

// CodeGoTo gives the review pane the keys and puts the caret at the first
// needle that a live excerpt of the code view shows, scrolled into view.
func (w *Workspace) CodeGoTo(h port.Host, needle string) error {
	l := w.reviewCode()
	if l == nil {
		return errors.New("Review pane is not showing code")
	}
	snap := w.rv.code.src.Current()
	for i := 0; i < snap.Len(); i++ {
		it := snap.Item(i)
		if it.Kind != view.TextWindow || it.Text == nil || it.Folded || it.Text.Path == "" || it.Text.Window == nil {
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
		ed := l.EditorOf(it.ID)
		if at < 0 || ed == nil {
			continue
		}
		w.leave() // where the keys were
		w.quietly(func() {
			w.setFocus(h, paneRight)
			l.FocusItem(paneHost{h}, it.ID)
			w.jumpTo(h, ed, from+at, from+at)
		})
		return nil
	}
	return fmt.Errorf("no excerpt of the code view shows %q", needle)
}

// reviewPartTarget identifies the first changed part of a review item: its
// excerpt/part indices (to ask Snapshot.LiveForPart whether it is live), its
// 0-based review target line, and its saved-text byte offset (TargetOff).
type reviewPartTarget struct {
	excerpt    int
	part       int
	targetLine int
	targetOff  int
}

func (a reviewPartTarget) before(b reviewPartTarget) bool {
	if a.targetOff >= 0 && b.targetOff >= 0 {
		return a.targetOff < b.targetOff
	}
	return a.targetLine < b.targetLine
}

// itemFirstPart returns the earliest line-change part of it, or false when it
// has no line hunks (binary, pure rename, mode-only).
func itemFirstPart(it *reviewdoc.Item) (reviewPartTarget, bool) {
	if it == nil {
		return reviewPartTarget{}, false
	}
	var best reviewPartTarget
	ok := false
	for e := range it.Excerpts {
		for p, pt := range it.Excerpts[e].Parts {
			if !pt.Lines {
				continue
			}
			cand := reviewPartTarget{excerpt: e, part: p, targetLine: pt.TargetLine, targetOff: pt.TargetOff}
			if !ok || cand.before(best) {
				best, ok = cand, true
			}
		}
	}
	return best, ok
}

// openFileHead is a plain primary single-click on a file header's path (real
// header row or pinned copy). On a real row it opens the file as a tab at its
// first change in the file (not by rank); on a pinned copy it opens at the
// item nearest to the pin. For a deleted file, the status line says the file
// is deleted and nothing opens.
func (w *Workspace) openFileHead(h port.Host, id view.ItemID, pinned bool) {
	if w.unpaintedAt(id) {
		return
	}
	snap := w.rv.code.src.Current()
	it := snap.ItemOf(id)
	if it == nil {
		return
	}
	if pinned {
		title := it.Header.Title
		if near, ok := w.rv.code.list.NearPin(func(nid view.ItemID) bool {
			x := snap.ItemOf(nid)
			return x != nil && x.Header.Title == title
		}); ok {
			if x := snap.ItemOf(near); x != nil {
				it = x
			}
		}
	} else if w.rv.shown != nil {
		// First change is by position in the file, not by review ranking.
		bestIt := it
		bestPart, hasBest := itemFirstPart(it)
		for _, c := range w.rv.shown.FileContents(it.Header.Title) {
			if other, ok := w.rv.shown.Item(c); ok {
				if pt, ok := itemFirstPart(other); ok && (!hasBest || pt.before(bestPart)) {
					bestIt, bestPart, hasBest = other, pt, true
				}
			}
		}
		it = bestIt
	}
	w.openReviewItem(h, it)
}

// openItemHead is a plain primary double-click on an item heading's name
// (CellPlace on HeadItem, real or pinned): opens the file as a tab at that
// item's first line, as cmd-alt-G does.
func (w *Workspace) openItemHead(h port.Host, id view.ItemID) bool {
	if w.unpaintedAt(id) {
		return false
	}
	it := w.rv.code.src.Current().ItemOf(id)
	if it == nil {
		return false
	}
	return w.openReviewItem(h, it)
}

// openReviewLine is a plain primary double-click on a text item's line number:
// opens the file as a tab at that 0-based line, as cmd-alt-G does.
func (w *Workspace) openReviewLine(h port.Host, id view.ItemID, ed *view.Editor, line int) bool {
	if w.unpaintedAt(id) {
		return false
	}
	snap := w.rv.code.src.Current()
	if path := snap.PathOf(id); path != "" {
		w.jumped = true
		w.openExistingThen(h, path, func(h port.Host, t *tab, err error) {
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					w.say("%s is deleted", display.SafeLine(path))
					return
				}
				w.say("Failed to open %s: %v", display.SafeLine(path), err)
				return
			}
			w.leave()
			w.nav.quiet++
			defer func() { w.nav.quiet-- }()
			w.show(t)
			w.setFocus(h, w.sideFor(t))
			off := lineStartClamped(t.doc.Buf.Snapshot().Text(), line)
			t.ed.Jump(paneHost{h}, off, off)
		})
		return true
	}
	if it := snap.ItemOf(id); it != nil {
		if targetOff, ok := snap.CopyTargetOff(id, line); ok {
			// A copy row's target is a saved-text byte offset: always map
			// through ChangesSince/MapPos, never through another part's LiveLine.
			return w.openReviewItemAt(h, it, 0, reviewPartTarget{targetOff: targetOff}, true, true)
		}
		return w.openReviewItem(h, it)
	}
	return false
}

// openReviewItem opens review item it's file as a tab at its first change
// (for additions, modifications, renames, and pure deletions; start of file
// for binary files or changes with no line hunks). For a deleted file, the
// status line says the file is deleted and nothing opens.
func (w *Workspace) openReviewItem(h port.Host, it *reviewdoc.Item) bool {
	if it == nil {
		return false
	}
	targetIt := it
	pt, hasTarget := itemFirstPart(it)
	if !hasTarget && w.rv.shown != nil {
		for _, c := range w.rv.shown.FileContents(it.Header.Title) {
			if other, ok := w.rv.shown.Item(c); ok {
				if cand, ok := itemFirstPart(other); ok && (!hasTarget || cand.before(pt)) {
					targetIt, pt, hasTarget = other, cand, true
				}
			}
		}
	}
	var liveID view.ItemID
	if hasTarget {
		liveID = w.rv.code.src.Current().LiveForPart(targetIt.Content, pt.excerpt, pt.part)
	}
	return w.openReviewItemAt(h, targetIt, liveID, pt, hasTarget, liveID == 0)
}

func (w *Workspace) openReviewItemAt(h port.Host, it *reviewdoc.Item, liveID view.ItemID, target reviewPartTarget, hasTarget, byOffset bool) bool {
	if it == nil {
		return false
	}
	if it.Header.Status == changeset.Deleted || it.NewPath == "" {
		name := it.OldPath
		if name == "" {
			name = it.Header.Title
		}
		w.say("%s is deleted", display.SafeLine(name))
		return true
	}
	path, err := w.reviewed(it.NewPath)
	if err != nil {
		w.say("Failed to open %s: %v", display.SafeLine(it.NewPath), err)
		return true
	}
	snap := w.rv.code.src.Current()
	w.jumped = true // a double-click on the path never opens twice
	w.openExistingThen(h, path, func(h port.Host, t *tab, err error) {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				w.say("%s is deleted", display.SafeLine(path))
				return
			}
			w.say("Failed to open %s: %v", display.SafeLine(path), err)
			return
		}
		w.leave()
		w.nav.quiet++ // recorded: the show and the jump are one
		defer func() { w.nav.quiet-- }()
		w.show(t)
		w.setFocus(h, w.sideFor(t))
		bs := t.doc.Buf.Snapshot()
		off := 0
		if hasTarget {
			if !byOffset && liveID != 0 {
				if lvLine, _, ok := snap.LiveLine(liveID, bs, target.targetLine); ok {
					off = lineStartClamped(bs.Text(), lvLine)
				} else if target.targetOff >= 0 {
					off = mapSavedOff(t.doc.Buf, bs, target.targetOff)
				} else {
					off = lineStartClamped(bs.Text(), target.targetLine)
				}
			} else if target.targetOff >= 0 {
				off = mapSavedOff(t.doc.Buf, bs, target.targetOff)
			} else {
				off = lineStartClamped(bs.Text(), target.targetLine)
			}
		}
		t.ed.Jump(paneHost{h}, off, off)
	})
	return true
}

// openExistingThen verifies via Store.Stat (off the UI goroutine) that path
// still exists on disk before opening it via openAt. If the file is gone
// (!id.Exists or fs.ErrNotExist), it reports "<path> is deleted" on the
// status line and opens nothing (even when w.tabs holds an excerpt buffer).
// While the stat is in flight it shows "opening <path>… (esc cancels)" so
// Esc cancels a hung stat cleanly (same as follow / openAt).
func (w *Workspace) openExistingThen(h port.Host, path string, fn func(h port.Host, t *tab, err error)) {
	name, err := w.rel(path)
	if err != nil {
		fn(h, nil, err)
		return
	}
	p := w.takePlace()
	if w.cfg.Store == nil {
		w.openAt(h, p, name, fn)
		return
	}
	ctx := p.ctx
	if ctx == nil {
		ctx = w.life
	}
	if ctx == nil {
		ctx = context.Background()
	}
	note := fmt.Sprintf("opening %s…", shortPath(name))
	w.mu.Lock()
	w.checks++ // Loading and Busy until the check lands
	if !w.ended(p) {
		p.note = note
	}
	w.mu.Unlock()
	w.sayOpening(p, note)
	w.loader("path check", func() {
		id, err := w.cfg.Store.Stat(ctx, w.storePath(name))
		w.postDone(w.checkDone, func(h port.Host) {
			w.mu.Lock()
			if p.note == note {
				p.note = ""
			}
			w.mu.Unlock()
			w.unsayOpening(p)
			if w.ended(p) {
				h.Invalidate()
				return
			}
			if errors.Is(err, fs.ErrNotExist) || (err == nil && !id.Exists) {
				w.withdraw(p)
				w.say("%s is deleted", display.SafeLine(name))
				w.changed()
				h.Invalidate()
				return
			}
			if err != nil {
				w.withdraw(p)
				fn(h, nil, err)
				w.changed()
				h.Invalidate()
				return
			}
			w.openAt(h, p, name, fn)
			w.changed()
			h.Invalidate()
		})
	})
}

// mapSavedOff maps a byte offset from the saved/target file bytes into a
// caret byte offset in bs (the buffer's current snapshot) through any unsaved
// edits since buf.Saved(), accounting for a UTF-8 BOM stripped on open.
func mapSavedOff(buf *buffer.Buffer, bs *buffer.Snapshot, targetOff int) int {
	if targetOff < 0 {
		return 0
	}
	savedRev := buf.Saved()
	var savedSnap *buffer.Snapshot
	if savedRev == bs.Rev() {
		savedSnap = bs
	} else if s, err := buf.SnapshotAt(savedRev); err == nil {
		savedSnap = s
	}
	off := targetOff
	if savedSnap != nil {
		if f := savedSnap.Format(); f.Encoding == buffer.UTF8 && f.BOM {
			off = max(0, off-3)
		}
	} else if f := bs.Format(); f.Encoding == buffer.UTF8 && f.BOM {
		off = max(0, off-3)
	}
	if savedRev != bs.Rev() {
		if cs, err := buf.ChangesSince(savedRev); err == nil {
			if off > cs.LenBefore() {
				off = cs.LenBefore()
			}
			off, _ = cs.MapPos(off, rope.Right, change.TrackDel)
		}
	}
	text := bs.Text()
	if off > text.Len() {
		return text.Len()
	}
	if off == text.Len() {
		return off // EOF pure deletion stays at EOF boundary
	}
	return text.LineStart(text.OffsetToPoint(off).Line)
}

// itemFirstLine is the 0-based target line of it's first line change, or
// false when it has no line hunks (binary, pure rename, mode-only). Works
// for additions, modifications, and pure deletions alike.
func itemFirstLine(it *reviewdoc.Item) (int, bool) {
	pt, ok := itemFirstPart(it)
	if !ok {
		return 0, false
	}
	return pt.targetLine, true
}

// lineStartClamped returns the byte offset of 0-based line in text, clamped
// to [0, text.Len()].
func lineStartClamped(text rope.Rope, line int) int {
	lines := text.LineCount()
	if lines == 0 || line <= 0 {
		return 0
	}
	if line >= lines {
		return text.Len()
	}
	return text.LineStart(line)
}

// itemToFile shows, in the file pane, the place at the caret of the code
// view: an excerpt is the file's own buffer, so the offset is the file's.
// With the caret aimed on a folded item head (no excerpt focused), opens
// that item's file at its first change (keyboard parity).
func (w *Workspace) itemToFile(h port.Host) {
	id, ed := w.rv.code.list.Focused()
	snap, path := w.rv.code.src.Current(), ""
	if ed == nil {
		if it := w.aimed(); it != nil {
			w.openReviewItem(h, it)
			return
		}
		w.say("Cursor is not in an excerpt")
		return
	}
	for i := 0; i < snap.Len() && ed != nil; i++ {
		if it := snap.Item(i); it.ID == id && it.Text != nil {
			path = it.Text.Path
		}
	}
	copied := false // a read-only copy of the review's text: no place in the file to keep
	if it := snap.ItemOf(id); path == "" && ed != nil && it != nil {
		if it.Header.Status == changeset.Deleted || it.NewPath == "" {
			name := it.OldPath
			if name == "" {
				name = it.Header.Title
			}
			w.say("%s is deleted", display.SafeLine(name))
			return
		}
		if name, err := w.reviewed(it.NewPath); err == nil {
			path, copied = name, true
		}
	}
	if path == "" {
		w.say("Cursor is not in an excerpt")
		return
	}
	sel := ed.Selections()
	w.openThen(h, path, func(h port.Host, t *tab, err error) {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				w.say("%s is deleted", display.SafeLine(path))
				return
			}
			w.say("Failed to open %s: %v", path, err)
			return
		}
		w.leave()
		w.nav.quiet++ // recorded: the show and the jump are one
		defer func() { w.nav.quiet-- }()
		w.show(t)
		w.setFocus(h, paneLeft)
		if copied {
			w.say("Opened live file — review item is a read-only snapshot")
			return
		}
		t.ed.SelectFrom(paneHost{h}, sel, true) // a jump, its direction kept
	})
}

// itemStep puts the caret at the start of the next (or previous) item's
// first excerpt, with the item's head at the top of the pane. A folded
// item has no excerpt to hold the caret: the step stops at its head with
// the caret in no item, aimed at it (lastFold), so the item key opens it
// and the next step goes on from it (R69). An item with no text at all (a
// new file's "whole file" row) is stopped at the same way, so the mark key
// reaches it (2026-12-14).
func (w *Workspace) itemStep(h port.Host, fwd bool) {
	cv := &w.rv.code
	l, snap, heads := w.reviewCode(), cv.src.Current(), w.codeHeads()
	id, _ := l.Focused()
	cur, k, step := snap.ItemOf(id), -1, 1
	if hd, ok := w.headWithCaret(); ok {
		cur = snap.ItemOf(hd)
	}
	if !fwd {
		k, step = len(heads), -1
	}
	for i, hd := range heads {
		if cur != nil && snap.ItemOf(hd) == cur {
			k = i
		}
	}
	// what the step passed by of hidden sections, said once, as it lands
	skipped := func(to *reviewdoc.Item) {
		a, b := cur, to
		if cur == nil && !fwd { // from the end
			a, b = to, nil
		}
		if n := w.hiddenBetween(a, b); n > 0 {
			w.say("%s", skippedWords(n))
		}
	}
	for k += step; k >= 0 && k < len(heads); k += step {
		target := snap.ItemOf(heads[k])
		if cs := snap.FoldedItems(heads[k]); len(cs) > 0 {
			// a folded file's head: the file opens, the step lands on its
			// first item (its last, stepping back) as on any (piece 10)
			c := cs[0]
			if !fwd {
				c = cs[len(cs)-1]
			}
			w.landItem(h, c)
			skipped(target)
			return
		}
		for i := 0; i < snap.Len(); i++ {
			x := snap.Item(i)
			if x.Kind != view.TextWindow || x.Text == nil || x.Folded || snap.ItemOf(x.ID) != target || l.EditorOf(x.ID) == nil {
				continue
			}
			at := 0 // a read-only copy of the review's text has no window: its start
			if x.Text.Window != nil {
				bs := x.Text.Doc.Buf.Snapshot()
				win, ok := x.Text.Window(bs)
				if !ok {
					continue
				}
				at = bs.Text().LineStart(win.First)
			}
			l.FocusItem(paneHost{h}, x.ID)
			l.EditorOf(x.ID).SelectRange(paneHost{h}, at, at)
			l.ScrollToItem(heads[k])
			skipped(target)
			return
		}
		if target != nil && (cv.fold[target.Content] || target.Unmarkable == "" && !hasText(snap, target)) {
			// a folded item, or one with no text to hold the caret (a new
			// file's "whole file" row): the step stops at its head
			w.landHead(h, target.Content)
			l.ScrollToItem(heads[k])
			w.wakeUp()
			skipped(target)
			return
		}
	}
	if s := skippedWords(w.hiddenEnd(cur, fwd)); s != "" {
		w.say("No more review items · %s", s)
		return
	}
	w.say("No more review items")
}

// hasText reports whether item it has a text item in snap, built or not.
func hasText(snap *reviewcomp.Snapshot, it *reviewdoc.Item) bool {
	for i := 0; i < snap.Len(); i++ {
		if x := snap.Item(i); x.Kind == view.TextWindow && x.Text != nil && snap.ItemOf(x.ID) == it {
			return true
		}
	}
	return false
}

// itemHints is the keys that move between items and to the file (R66).
func (w *Workspace) itemHints() []hint {
	var hs []hint
	if w.caretItem() != nil {
		hs = append(hs, hint{w.keyHint(CmdItemToFile), "in the file"})
	}
	if w.rv.code.src.Current().Heads() > 1 {
		hs = append(hs, hint{w.keyHint(CmdItemNext) + " / " + w.keyHint(CmdItemPrevious), "items"})
	}
	return hs
}

// foldHints is the fold keys where they apply (R69, in the R66 key line):
// the item's when the caret is in one (or on its head), and the all key.
func (w *Workspace) foldHints() []hint {
	cv := &w.rv.code
	if w.rv.shown == nil {
		return nil
	}
	var hs []hint
	if _, onFile := w.aimedFile(); onFile && w.caretItem() == nil {
		hs = append(hs, hint{w.foldKeyHint(false, true), "open"}) // a folded file's head (piece 10)
	} else if it := w.targetItem(); it != nil && cv.fold[it.Content] {
		hs = append(hs, hint{w.foldKeyHint(false, true), "open"})
	} else if it != nil {
		hs = append(hs, hint{w.foldKeyHint(false, false), "fold"})
	}
	// from the counts kept with the composite, not a pass over the items
	// (R102): open all when every item is folded
	if snap := cv.src.Current(); snap.Heads() > 0 { // counts kept with the snapshot: no list of heads made (R102)
		hs = append(hs, foldAllHint(w, snap.Folded() == snap.Heads()))
	}
	return hs
}

// foldAllHint is the all key's hint: open all when every one is folded.
func foldAllHint(w *Workspace, all bool) hint {
	if all {
		return hint{w.foldKeyHint(true, true), "open all"}
	}
	return hint{w.foldKeyHint(true, false), "fold all"}
}

// foldKeyHint is the key that folds (or opens) one item, or all: the
// toggle's where it has one (standalone), else the preset's one-way key.
func (w *Workspace) foldKeyHint(all, open bool) string {
	toggle, one := CmdFoldItem, CmdFoldClose
	switch {
	case all && open:
		toggle, one = CmdFoldReviewed, CmdFoldOpenAll
	case all:
		toggle, one = CmdFoldReviewed, CmdFoldCloseAll
	case open:
		one = CmdFoldOpen
	}
	return either(w.keyHint(toggle), w.keyHint(one))
}

// fileFoldKey runs fold command id in a file tab (R116, view/fold.go):
// the top-level declaration at the caret, or all of them. The key is
// taken even where there is nothing to fold.
func (w *Workspace) fileFoldKey(h port.Host, id string) bool {
	ed := w.focusedEditor()
	if ed == nil {
		return false
	}
	switch id {
	case CmdFoldClose:
		ed.Fold()
	case CmdFoldOpen:
		ed.Unfold()
	case CmdFoldCloseAll:
		ed.FoldAll()
	case CmdFoldOpenAll:
		ed.UnfoldAll()
	case CmdFoldItem:
		_ = ed.Unfold() || ed.Fold()
	case CmdFoldReviewed:
		_ = ed.UnfoldAll() || ed.FoldAll()
	}
	h.Invalidate()
	return true
}

// paintBase is where the code view's paint reads a file's base text (R117
// A): git's blob of the file at the base commit the shown load resolved
// (the change set's Base.ID: one pinned base for both readers), through
// the workspace's one `git cat-file --batch-command` (blameLister, R104's
// guards). None without git here (a host's loader, a remote workspace,
// remote): the paint diffs the change set's base bytes. A git older than
// 2.36 (gitlist.MinVersion) fails every read: the paint then diffs the
// change set's bytes of the same blob, and a file the change set did not
// hold (too large) is painted by its parts.
func (w *Workspace) paintBase() *reviewcomp.BaseText { return w.paintBaseOf(w.rv.shown) }

// paintBaseOf is paintBase of document d's load: the composite shown, of
// an older document while a newer one builds, is patched with its own base
// (patchTinted), never the newer load's. Only the shown load's is kept.
func (w *Workspace) paintBaseOf(d *reviewdoc.Doc) *reviewcomp.BaseText {
	if d == nil || d.Ledger == nil || d.Ledger.ChangeSet == nil || w.cfg.ReviewLoad != nil || w.cfg.Remote || w.cfg.Root == "" {
		return nil
	}
	id := d.Ledger.ChangeSet.Base.ID
	if id == "" || strings.ContainsAny(id, ":\r\n") {
		return nil
	}
	if p := w.rv.paint; p != nil && p.Key == id {
		return p
	}
	// noGit: git missing, too old, or hung (a read past paintReadMax): the
	// first such failure stands for every file of this base, which then
	// reads the change set's copy (or is painted by its parts) at once
	// rather than each waiting on git in turn.
	var noGit atomic.Pointer[error]
	bt := &reviewcomp.BaseText{Key: id, Read: func(asked context.Context, path string, max int64) ([]byte, error) {
		if e := noGit.Load(); e != nil {
			return nil, *e
		}
		ctx, cancel := context.WithTimeout(asked, paintReadMax)
		defer cancel()
		bad := func(err error) error {
			switch k := gitlist.KindOf(err); {
			case k == gitlist.NoGit, k == gitlist.OldGit, k == gitlist.NotRepo,
				k == gitlist.Timeout && asked.Err() == nil && ctx.Err() == context.DeadlineExceeded: // hung, not let go
				noGit.Store(&err)
			}
			return err
		}
		l, err := w.blameLister(ctx)
		if err != nil {
			return nil, bad(err)
		}
		oid, size, err := l.BlobInfo(ctx, id+":"+l.Prefix()+path) // path is below the root; git's is from the top
		if err != nil {
			return nil, bad(err)
		}
		if size > max {
			return nil, &gitlist.Error{Kind: gitlist.TooBig, Call: "git cat-file", Detail: path}
		}
		data, err := l.Blob(ctx, oid, max)
		return data, bad(err)
	}}
	if d == w.rv.shown {
		w.rv.paint = bt
	}
	return bt
}

// paintReadMax bounds one read of a file's base for the paint.
const paintReadMax = 10 * time.Second
