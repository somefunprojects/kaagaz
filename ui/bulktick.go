package ui

import (
	"errors"
	"fmt"
	"slices"
	"strconv"

	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/review/ledger"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

// Bulk ticks: a file's box, a tag's control, a section's box (R55(2)).
//
// A file's or a tag's bulk tick is one action of the session
// (Session.MarkAll: one store write however many items). A section's box
// is tickSlice items an action, one in the press and one a frame after
// (tickJob): the session's work is linear in the items (R102). What the
// screen does about either is in slices: the composite is patched, or
// built again a slice a frame, as for any mark (refreshCode), and the items
// ticked fold foldSlice a frame (autoQ), those on the screen and the
// caret's first; the items a bulk untick opens are opened as many a frame
// (refoldQ).

// markMany ticks every item of items that has no tick yet, in one action
// of the session (Session.MarkAll): a bulk mark (ruling R55(2)) of what
// names the group. Each item ticked folds (R69a); one with unsaved changes
// is skipped, as markItem refuses it, and the strip counts it. An item of a
// hidden section is skipped and counted too: a bulk tick ticks what is
// shown (hidesections.go).
func (w *Workspace) markMany(items []*reviewdoc.Item, what string) {
	if w.rv.sess == nil || w.reading() {
		return
	}
	var c tickCount
	err := w.tickSome(items, false, &c)
	w.sayTicks(what, &c, err)
}

// tickCount is what a bulk tick did: ticked (n, of them hidden), and
// skipped for unsaved edits or for being hidden.
type tickCount struct {
	n, hiddenTicked, unsaved, hidden int
	untick                           bool
}

// tickSome ticks items in one action of the session, folds those ticked
// (autoFoldBulk) and adds what it did to c. With hiddenToo it ticks the
// items of hidden sections too (a section's box).
func (w *Workspace) tickSome(items []*reviewdoc.Item, hiddenToo bool, c *tickCount) error {
	rv := &w.rv
	marking, hid := w.tickPlan(items, hiddenToo, c)
	cs := make([]reviewdoc.ContentID, len(marking))
	for i, it := range marking {
		cs[i] = it.Content
	}
	n, err := rv.sess.MarkAll(cs)
	c.n += n
	for _, h := range hid[:min(n, len(hid))] {
		if h {
			c.hiddenTicked++
		}
	}
	w.refreshReview()
	w.autoFoldBulk(marking[:min(n, len(marking))])
	return err
}

// tickPlan is what tickSome does with items: the items it ticks (hid:
// whether each is of a hidden section), and, added to c, the unticked ones
// it skips: unsaved (drifted, or changed by changedFolded, which refuses a
// tick and never gives one), or hidden unless hiddenToo. An item of a
// folded file ticks on the loaded bytes (R121): a change on disk not yet
// reloaded lapses it at the reload.
func (w *Workspace) tickPlan(items []*reviewdoc.Item, hiddenToo bool, c *tickCount) (marking []*reviewdoc.Item, hid []bool) {
	rv := &w.rv
	snap := rv.code.src.Current()
	shown := w.unsavedHidden()
	folded := w.changedFolded()
	for _, it := range items {
		if it.State == reviewdoc.Reviewed || it.Unmarkable != "" {
			continue
		}
		h := rv.hide != 0 && w.hidden(it, shown)
		if h && !hiddenToo {
			c.hidden++ // a bulk tick ticks what is shown (hidesections.go)
			continue
		}
		if snap.Drifted(it.Content) || folded[it.Content] || w.zeroTextTabChanged(it) { // the cache refuses, never grants
			c.unsaved++
			continue
		}
		marking, hid = append(marking, it), append(hid, h)
	}
	return marking, hid
}

// shownItems is items without those a hidden section hides: what the
// mark key on a folded file's head acts on (markFocused).
func (w *Workspace) shownItems(items []*reviewdoc.Item) []*reviewdoc.Item {
	if w.rv.hide == 0 {
		return items
	}
	unsaved := w.unsavedHidden()
	var out []*reviewdoc.Item
	for _, it := range items {
		if !w.hidden(it, unsaved) {
			out = append(out, it)
		}
	}
	return out
}

// untickSome takes back the ticks of the ticked items of items in one
// action of the session (Session.UnmarkAll); the folds the ticks made go
// with them (as markItem's), a slice a frame (refoldBulk).
func (w *Workspace) untickSome(items []*reviewdoc.Item, c *tickCount) error {
	rv := &w.rv
	cv := &rv.code
	var cs []reviewdoc.ContentID
	for _, it := range items {
		if it.State == reviewdoc.Reviewed {
			cs = append(cs, it.Content)
		}
	}
	n, err := rv.sess.UnmarkAll(cs)
	c.n += n
	var opened []reviewdoc.ContentID
	doc := rv.sess.Doc()
	for _, x := range cs {
		if it, ok := doc.Item(x); ok && it.State != reviewdoc.Reviewed && cv.fold[x] {
			delete(cv.fold, x) // the mark's fold goes with it
			opened = append(opened, x)
		}
	}
	w.refreshReview()
	w.refoldBulk(opened)
	return err
}

// sayTicks puts what a bulk tick did in the strip; the review's counts
// are the header's counter, said once.
func (w *Workspace) sayTicks(what string, c *tickCount, err error) {
	done := fmt.Sprintf("%d ticked", c.n)
	if c.untick {
		done = fmt.Sprintf("%d unticked", c.n)
	}
	if c.hiddenTicked > 0 {
		done += fmt.Sprintf(" (%d hidden)", c.hiddenTicked)
	}
	if c.unsaved > 0 {
		done += fmt.Sprintf(", %d unsaved skipped", c.unsaved)
	}
	if c.hidden > 0 {
		done += fmt.Sprintf(", %d hidden skipped", c.hidden)
	}
	if err != nil {
		w.say("%s: stopped after %s: %s", what, done, display.SafeLine(err.Error()))
		return
	}
	w.say("%s: %s", what, done)
}

// tickJob is a section's box pressed: every item of the section ticked,
// hidden ones too, or unticked, tickSlice items a call (R102: a session
// action is linear in its items, about 8 µs each, so a section of
// thousands takes some frames). Its items are the section's at the press.
type tickJob struct {
	sec   reviewdoc.Section
	what  string
	items []*reviewdoc.Item
	next  int
	c     tickCount
	// step: the items of the next call (tickSlice, or a first share)
	step int
	// load: the load its items are of; another load landing ends it
	load *ledger.Ledger
}

// tickSlice is how many items one call of a section's tick or untick
// takes: about the work of a build's slice (codeStep: 512 rows). A section
// of up to that many is done in the press, one store write (as before:
// TestZZRevFL2BulkMarkIsNotQuadratic); a larger one takes the screen's
// share in the press (foldSlice items, the section's first, as a fold-all
// does) and tickSlice a frame after. A press costs at most tickSlice
// items, whatever the section's size.
const tickSlice = 512

// tickSection is a press on section sec's box (the head with id): every
// item of the section ticked, hidden ones too, and the strip says how many
// were hidden (the manager, 2026-12-02); or, when the box is ticked, every
// item unticked, as an item's box does (the manager, 2026-12-03). A slice
// in this call, the rest a slice a frame (stepTicks). A press on a section
// whose tick is under way starts it again from the box as it is now.
func (w *Workspace) tickSection(id view.ItemID, sec reviewdoc.Section) {
	rv := &w.rv
	cv := &rv.code
	if rv.sess == nil || cv.src == nil || w.reading() {
		return
	}
	items, what := w.bulkOf(nil, reviewcomp.ActMarkLane+strconv.Itoa(int(sec)))
	if what == "" {
		return
	}
	j := &tickJob{sec: sec, what: what, items: items, step: len(items), load: rv.sess.Doc().Ledger}
	if len(items) > tickSlice {
		j.step = foldSlice
	}
	j.c.untick = w.sectionTicked(id)
	cv.ticks = slices.DeleteFunc(cv.ticks, func(o *tickJob) bool { return o.sec == sec })
	cv.ticks = append(cv.ticks, j)
	if len(cv.ticks) == 1 {
		w.stepTicks()
	}
}

// stepTicks goes on with the first section's tick under way for a slice
// (tickSlice items); at its end the strip says what it did. A load of
// another review since stops it, saying how far it got.
func (w *Workspace) stepTicks() {
	rv := &w.rv
	cv := &rv.code
	if len(cv.ticks) == 0 {
		return
	}
	j := cv.ticks[0]
	if rv.sess == nil || rv.shown == nil || cv.src == nil || w.reviewTab() == nil {
		cv.ticks = nil
		return
	}
	end := min(len(j.items), j.next+max(1, j.step))
	j.step = tickSlice
	var err error
	if rv.sess.Doc().Ledger != j.load { // not rv.load: poll has moved that to the new load already
		err = errors.New("the review reloaded") // its items are of the last load
	} else {
		// as the document is now: a mark or an untick since is kept
		doc := rv.sess.Doc()
		some := make([]*reviewdoc.Item, 0, end-j.next)
		for _, it := range j.items[j.next:end] {
			if cur, ok := doc.Item(it.Content); ok {
				some = append(some, cur)
			}
		}
		if j.c.untick {
			err = w.untickSome(some, &j.c)
		} else {
			err = w.tickSome(some, true, &j.c)
		}
	}
	j.next = end
	if err == nil && j.next < len(j.items) {
		w.say("%s: %d of %d…", j.what, j.next, len(j.items))
		w.wakeUp()
		return
	}
	cv.ticks = cv.ticks[1:]
	if len(cv.ticks) == 0 {
		cv.ticks = nil
	}
	w.sayTicks(j.what, &j.c, err)
	if len(cv.ticks) > 0 {
		w.wakeUp()
	}
}

// sectionTicked reports whether the section head id's box is ticked now
// (Snapshot.Item: an item changed since its tick opens it).
func (w *Workspace) sectionTicked(id view.ItemID) bool {
	snap := w.rv.code.src.Current()
	i, ok := snap.Index(id)
	if !ok {
		return false
	}
	if it := snap.Item(i); it.Head != nil {
		for _, c := range it.Head.Cells {
			if c.Role == view.CellMark {
				return c.Mark == view.MarkDone
			}
		}
	}
	return false
}

// autoFoldBulk folds the items a bulk tick ticked (autoFold): in this call
// the caret's, those on the screen and the first foldSlice; the rest
// foldSlice a frame (stepBulkFolds).
func (w *Workspace) autoFoldBulk(items []*reviewdoc.Item) {
	cv := &w.rv.code
	if len(items) <= foldSlice {
		w.autoFold(items...)
		return
	}
	in := make(map[reviewdoc.ContentID]bool, len(items))
	for _, it := range items {
		in[it.Content] = true
	}
	now := append([]*reviewdoc.Item(nil), items[:foldSlice]...)
	if it := w.caretItem(); it != nil && in[it.Content] {
		now = append(now, it)
	}
	if cv.src != nil {
		snap := cv.src.Current()
		for _, p := range cv.list.PaintedItems() {
			if it := snap.ItemOf(p.ID); it != nil && in[it.Content] {
				now = append(now, it)
			}
		}
	}
	w.autoFold(now...)
	cv.autoQ = append(cv.autoQ, items[foldSlice:]...) // one folded already is passed by (autoFold)
	w.wakeUp()
}

// refoldBulk applies the fold state of items cs (refoldItems), foldSlice
// in this call and as many a frame after.
func (w *Workspace) refoldBulk(cs []reviewdoc.ContentID) {
	cv := &w.rv.code
	k := min(foldSlice, len(cs))
	w.refoldItems(cs[:k])
	if k < len(cs) {
		cv.refoldQ = append(cv.refoldQ, cs[k:]...)
		w.wakeUp()
	}
}

// bulkFolding reports whether a section's tick, or a bulk tick's folds,
// are still being applied.
func (w *Workspace) bulkFolding() bool {
	cv := &w.rv.code
	return len(cv.ticks) > 0 || len(cv.autoQ) > 0 || len(cv.refoldQ) > 0
}

// stepBulkFolds goes on with a bulk tick's folds for a slice (foldSlice
// items). A closed review drops them: a reopen builds with the fold state.
func (w *Workspace) stepBulkFolds() {
	cv := &w.rv.code
	if len(cv.ticks) > 0 {
		w.stepTicks()
	}
	if len(cv.autoQ) == 0 && len(cv.refoldQ) == 0 {
		return
	}
	if w.rv.shown == nil || w.reviewTab() == nil {
		cv.autoQ, cv.refoldQ = nil, nil
		return
	}
	if len(cv.autoQ) > 0 {
		k := min(foldSlice, len(cv.autoQ))
		items := cv.autoQ[:k]
		cv.autoQ = cv.autoQ[k:]
		w.autoFoldOf(items, true)
	}
	if len(cv.refoldQ) > 0 {
		k := min(foldSlice, len(cv.refoldQ))
		cs := cv.refoldQ[:k]
		cv.refoldQ = cv.refoldQ[k:]
		w.refoldItems(cs)
	}
	if len(cv.autoQ) == 0 {
		cv.autoQ = nil
	}
	if len(cv.refoldQ) == 0 {
		cv.refoldQ = nil
	}
	if w.bulkFolding() {
		w.wakeUp()
	}
}
