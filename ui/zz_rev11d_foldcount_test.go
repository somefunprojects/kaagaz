package ui

import (
	"strconv"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

// SMALL, as ruled (R70). A folded head reads "N lines": N is the
// item's text lines, not rows as laid out, so it is the same at any width.
// The attack: in a pane narrow enough for an item's "why:" notes to wrap,
// a wrapped note still counts as its one text line (not the rows it takes
// on screen), the words say "lines", and the head folded in a wide
// pane says the same N.
func TestZZRev11dFoldedRowsCountsAWrappedNoteAsOneRow(t *testing.T) {
	l, s := twoLaneSurface(t)
	defer l.Close()
	w := l.W
	w.codeAction(s.h, 0, reviewcomp.ActClaim) // Changed (R77): the "why:" notes are behind More
	wide := s.size.X
	s.size.X = 520 // a narrow window: the item notes wrap in the review pane
	for range 3 {
		s.frame()
	}
	snap := w.ReviewComposite()
	a := snap.Doc.Items[0].Content
	ha, _ := snap.Head(a)
	w.ReviewList().ScrollToItem(ha)
	for range 3 {
		s.frame()
	}
	w.codeAction(s.h, ha, reviewcomp.ActMark)
	for range 3 {
		s.frame()
	}
	if st := w.ReviewComposite().Doc.Items[0].State; st != reviewdoc.Reviewed {
		t.Fatalf("premise: the first item is %v", st)
	}
	unfoldByKey(t, w, s) // Changed (R69a): the mark folded it; opened by key to measure its rows open
	// open: the item's rows under its head; the notes that wrap on screen
	snap = w.ReviewComposite()
	painted := map[view.ItemID]view.PaintedItem{}
	for _, p := range w.ReviewList().PaintedItems() {
		painted[p.ID] = p
	}
	var rows []view.Item
	wrapped := 0
	for i := 0; i < snap.Len(); i++ {
		x := snap.Item(i)
		if x.Card != ha || x.ID == ha {
			continue
		}
		rows = append(rows, x)
		if p, ok := painted[x.ID]; ok && p.Head && p.Rows > 1 {
			wrapped++
			if strings.Contains(headWords(x.Head), "\n") {
				t.Fatalf("premise: a note of more than one text line: %q", headWords(x.Head))
			}
			if n := reviewcomp.FoldedLines([]view.Item{x}); n != 1 {
				t.Fatalf("a note of one text line, wrapped to %d rows, counts %d lines", p.Rows, n)
			}
		}
	}
	if wrapped == 0 {
		t.Fatalf("premise: none of the item's notes wraps in a pane %v", w.reviewRect())
	}
	lines := reviewcomp.FoldedLines(rows)
	fold := func() string {
		t.Helper()
		w.setFocus(s.h, paneRight)
		w.ReviewList().FocusItem(s.h, w.ReviewComposite().Texts(a)[0])
		w.Run(s.h, CmdFoldItem)
		s.frame()
		snap := w.ReviewComposite()
		h := snap.Item(headIndex(snap, ha)).Head
		if !h.Folded {
			t.Fatal("premise: not folded")
		}
		return h.Cells[len(h.Cells)-1].Text
	}
	narrow := fold()
	if want := strconv.Itoa(lines) + " lines"; narrow != want {
		t.Fatalf("narrow, the head reads %q; the folded rows hold %d text lines (%d notes wrapped)", narrow, lines, wrapped)
	}
	// open it, widen the pane, fold again: the same words
	ha, _ = w.ReviewComposite().Head(a)
	w.setFolds(false, a)
	s.size.X = wide
	for range 3 {
		s.frame()
	}
	if got := fold(); got != narrow {
		t.Fatalf("the head reads %q at width %v and %q at 520", got, wide, narrow)
	}
}
