package ui

import (
	"fmt"
	"strings"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

// Find in the review (owner, 2026-12-08): cmd-F over the review's list is
// find as in a multibuffer (find.go), over the new-side text of the files
// the list paints whole. A file is searched whole or counted, never in
// part, by a whitelist: searched only when every item of it is shown and
// markable and every text of it is a live window over the file's own
// document, shown whole (reviewPart). Any other file (folded, hidden, a
// copy, a fallback, unmarkable, no window, loading) adds one to "N files
// not searched", and so does each ghost. Removed lines are never searched;
// the count line says so. Find opens no fold and changes no mark; replace is
// refused here (openReplace).

// reviewParts is findSync's texts over the review: the excerpts of the
// files searched, in the order shown, and f.unsearched set. ok is false,
// with no work done, when nothing they hang on changed since f's last
// count: the query, the composite, the document, a searched text's
// revision.
func (w *Workspace) reviewParts(f *finding, q string) (parts []findPart, ok bool) {
	cv := &w.rv.code
	if cv.src == nil {
		return nil, true
	}
	ms := cv.src.Current()
	if f.rv == ms && f.rvDoc == w.rv.shown && q == f.query {
		changed := false
		for _, p := range f.parts {
			changed = changed || p.doc.Buf.Snapshot().Rev() != p.snap.Rev()
		}
		if !changed {
			return nil, false
		}
	}
	f.rv, f.rvDoc = ms, w.rv.shown
	doc := ms.Doc
	for _, d := range []*reviewdoc.Doc{cv.doc, w.rv.shown} {
		if doc == nil {
			doc = d // the first build: nothing painted, every file counted
		}
	}
	key := func(it *reviewdoc.Item) any { // its file: by the change, not its name
		if fc := it.FileChange(); fc != nil {
			return fc
		}
		return it.Content
	}
	missed, ghosts := map[any]bool{}, map[view.ItemID]bool{}
	var keys []any
	for i := 0; ms.Doc != nil && i < ms.Len(); i++ {
		it := ms.Item(i)
		if it.Kind != view.TextWindow || it.Text == nil {
			continue
		}
		ri := ms.ItemOf(it.ID)
		if ri == nil {
			ghosts[it.Card] = true // a ghost: of no item, its own count
			continue
		}
		p, ok := reviewPart(it)
		if !ok {
			missed[key(ri)] = true
		} else { // empty too: the revision gate watches it
			parts, keys = append(parts, p), append(keys, key(ri))
		}
	}
	for i := 0; doc != nil && i < len(doc.Items); i++ { // hidden, in a folded file, not built, unmarkable, no text
		it := doc.Items[i]
		if ms.Doc == nil || it.Unmarkable != "" || len(ms.Texts(it.Content)) == 0 {
			missed[key(it)] = true
		} else if _, shown := ms.Head(it.Content); !shown {
			missed[key(it)] = true
		} else if _, folded := ms.FoldedHead(it.Content); folded {
			missed[key(it)] = true
		}
	}
	out := parts[:0]
	for i, p := range parts {
		if !missed[keys[i]] {
			out = append(out, p)
		}
	}
	f.unsearched = len(missed) + len(ghosts)
	return out, true
}

// reviewPart is the new-side text live excerpt it shows, [a, b) of its
// file's document (empty: "shown above", its lines another item's); ok is
// false for anything else: folded, a copy or fallback (no file, a fixed
// document, no window: its text may be a diff's), no window yet, loading.
func reviewPart(it view.Item) (findPart, bool) {
	ti := it.Text
	if it.Folded || ti.Doc == nil || ti.Path == "" || ti.Window == nil {
		return findPart{}, false
	}
	snap := ti.Doc.Buf.Snapshot()
	text := snap.Text()
	win, ok := ti.Window(snap)
	if !ok || snap.Fixed() {
		return findPart{}, false
	}
	a, b := 0, 0
	if !win.Hide {
		a, b = text.LineStart(win.First), text.LineEnd(win.Last)
	}
	if ti.Loading != nil && b > a && ti.Loading(snap, a, b) {
		return findPart{}, false
	}
	return findPart{id: it.ID, ti: ti, doc: ti.Doc, snap: snap, a: a, b: b}, true
}

// findInReview reports whether find is, or would open, over the review's
// list: replace is refused there (openReplace).
func (w *Workspace) findInReview() bool {
	pane, _ := w.findPane() // the box's own pane while it is open
	return pane == paneRight && w.listResults() == nil
}

// reviewMisses is what the count line adds over the review: the files not
// searched, and that removed lines are not ("" for find elsewhere). short:
// the narrow form.
func (w *Workspace) reviewMisses(f *finding, short bool) string {
	in := w.inp
	if in == nil || in.find != f || !in.review() || f.query == "" {
		return ""
	}
	n := f.unsearched
	switch {
	case short && n > 0:
		return fmt.Sprintf(" · %d+removed unsearched", n)
	case short:
		return " · removed unsearched"
	case n == 1:
		return " · 1 file not searched · removed lines not searched"
	case n > 1:
		return fmt.Sprintf(" · %d files not searched · removed lines not searched", n)
	}
	return " · removed lines not searched"
}

// missesFit is say, the count line over the review, in the first of its
// narrower forms that fits in room: the misses short, then without the
// position ("1 of 3"), so what was not searched is the last to be cut.
func (w *Workspace) missesFit(f *finding, say string, room float32) string {
	long := w.reviewMisses(f, false)
	if long == "" {
		return say
	}
	short := w.reviewMisses(f, true)
	for _, try := range []string{strings.TrimSuffix(say, long) + short, strings.TrimPrefix(short, " · ")} {
		if say = try; w.width(try) <= room {
			break
		}
	}
	return say
}
