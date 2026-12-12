package ui

import (
	"bytes"
	"slices"

	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
)

// Hidden sections of the review (the owner's ask: "hide tests+generated
// code"; reviewcomp.Hidden). A hidden section is its row, which says what
// it holds, and the items it never hides (reviewcomp.Kept; files with
// unsaved edits: unsavedHidden); its other items make no rows of the code
// view, so nothing of them is laid out or opened for it. The choice is the session review's
// (reviewPane.hide), never stored; generated files start hidden
// (defaultHidden). The document is whole: `kgz review text`, marks,
// comments and the counts read it as before. What a hidden section changes
// beyond the code view, each said where it is done:
//
//   - the review's title line says how many files are hidden (coverage);
//   - the item and call-order steps pass hidden items by and say how many
//     (itemStep, callStep);
//   - a bulk tick ticks only what is shown, and says how many hidden items
//     it left (markMany);
//   - a comment on removed lines of a hidden file, opened from the tray,
//     shows its section first (jumpToBase, jumpPending).

// hideSection hides section sec of the review, or shows it: the code view
// is built again (in slices, R102), the reader's place held as over a
// reload.
func (w *Workspace) hideSection(sec reviewdoc.Section, hide bool) {
	words := sectionFiles(sec)
	if hide {
		words += " hidden"
	} else {
		words += " shown"
	}
	if w.rv.hide.Has(sec) != hide {
		w.rv.hide = w.rv.hide.With(sec, hide)
		w.refreshCode()
		w.wakeUp()
	}
	w.say("%s", words)
}

// hideCommand is the Show/Hide commands of the review's sections.
func (w *Workspace) hideCommand(id string) {
	switch id {
	case CmdShowGenerated, CmdHideGenerated:
		w.hideSection(reviewdoc.SectionGenerated, id == CmdHideGenerated)
	case CmdShowTests, CmdHideTests:
		w.hideSection(reviewdoc.SectionTests, id == CmdHideTests)
	case CmdShowBinary, CmdHideBinary:
		w.hideSection(reviewdoc.SectionBinary, id == CmdHideBinary)
	}
}

// sectionFiles names a section's files as a command does: "Test Files",
// "Generated Files".
func sectionFiles(sec reviewdoc.Section) string {
	if sec == reviewdoc.SectionTests {
		return "Test Files"
	}
	return sec.String() + " Files"
}

// hidden reports whether item it of the shown document makes no rows of
// the code view: its section is hidden and it is not one hiding never
// hides (reviewcomp.Kept, unsaved: unsavedHidden's).
func (w *Workspace) hidden(it *reviewdoc.Item, unsaved []reviewdoc.ContentID) bool {
	return w.rv.hide.Has(it.Section()) && !reviewcomp.Kept(it) && !slices.Contains(unsaved, it.Content)
}

// unsavedHidden is the items of hidden sections whose files have unsaved
// edits (reviewcomp.Options.Unsaved): from the tabs with them (few) and
// the load's file index, sorted. nil with nothing hidden.
func (w *Workspace) unsavedHidden() []reviewdoc.ContentID {
	d := w.rv.shown
	if d == nil || w.rv.hide == 0 {
		return nil
	}
	var out []reviewdoc.ContentID
	byName := w.rv.byName[d.Ledger]
	for name, t := range w.tabs {
		if !t.doc.Modified() {
			continue
		}
		for _, c := range byName[name] {
			if it, ok := d.Item(c); ok && w.rv.hide.Has(it.Section()) && !reviewcomp.Kept(it) && !slices.Contains(out, c) {
				out = append(out, c)
			}
		}
	}
	slices.SortFunc(out, func(a, b reviewdoc.ContentID) int { return bytes.Compare(a[:], b[:]) })
	return out
}

// hiddenBetween counts the items hidden strictly between items a and b of
// the shown document in its row order (nil: before the first, after the
// last): what a step from one to the other passed by. Lookups in the call
// order's index (callOrder.rowPre), O(classes + unsaved).
func (w *Workspace) hiddenBetween(a, b *reviewdoc.Item) int {
	co := w.rv.order
	if co == nil || co.rowPre == nil || w.rv.hide == 0 {
		return 0
	}
	n := len(co.rowPre[0]) - 1
	place := func(it *reviewdoc.Item, none int) (int, bool) {
		if it == nil {
			return none, true
		}
		p, ok := co.rowAt[it.Content]
		return int(p), ok
	}
	lo, ok1 := place(a, -1)
	hi, ok2 := place(b, n)
	if !ok1 || !ok2 {
		return 0
	}
	if lo > hi {
		lo, hi = hi, lo
	}
	from, to := lo+1, hi // places strictly between
	if to <= from {
		return 0
	}
	count := 0
	for c := 1; c < hideClasses; c++ {
		if w.rv.hide.Has(reviewdoc.Section(c)) {
			count += int(co.rowPre[c][to] - co.rowPre[c][from])
		}
	}
	for _, c := range w.unsavedHidden() {
		if p, ok := co.rowAt[c]; ok && int(p) >= from && int(p) < to {
			count--
		}
	}
	return count
}

// hiddenFiles counts the files of the shown document's hidden sections
// that the code view does not show: what the title line says is hidden.
func (w *Workspace) hiddenFiles() int {
	n := 0
	snap := w.rv.code.src.Current()
	for _, sec := range reviewdoc.Sections {
		if w.rv.hide.Has(sec) {
			_, files := w.rv.shown.SectionSize(sec)
			n += max(0, files-snap.ShownFiles(sec))
		}
	}
	return n
}

// skippedWords is what a step says of the hidden items it passed by: ""
// for none.
func skippedWords(n int) string {
	if n == 0 {
		return ""
	}
	if n == 1 {
		return "1 hidden item skipped"
	}
	return claim.Count(n) + " hidden items skipped"
}

// hiddenSectionOf is the hidden section that hides an item of the
// review's file path (a workspace name), if one does.
func (w *Workspace) hiddenSectionOf(path string) (reviewdoc.Section, bool) {
	d := w.rv.shown
	if d == nil || w.rv.hide == 0 {
		return 0, false
	}
	unsaved := w.unsavedHidden()
	for _, c := range w.rv.byName[d.Ledger][path] {
		if it, ok := d.Item(c); ok && w.hidden(it, unsaved) {
			return it.Section(), true
		}
	}
	return 0, false
}

// jumpPending shows the comment a press in the tray asked for while its
// section was hidden, once the code view that shows the section is built.
func (w *Workspace) jumpPending() {
	id := w.rv.jumpAfter
	if id == "" || w.codeBuilding() {
		return
	}
	w.rv.jumpAfter = ""
	if v, ok := w.baseView(id); ok {
		w.jumpToBase(nil, v)
	}
}

// hiddenEnd counts the items hidden after item it of the shown document
// in its row order (before it, !fwd; nil: all of them): what a step that
// found no more items passed by.
func (w *Workspace) hiddenEnd(it *reviewdoc.Item, fwd bool) int {
	if it == nil {
		return w.hiddenBetween(nil, nil)
	}
	if fwd {
		return w.hiddenBetween(it, nil)
	}
	return w.hiddenBetween(nil, it)
}
