package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
)

// Reviewer of tabs-a (job A). The front's ruling on R84 per view: the
// person's own edits count as seen in every view. After the person edits
// in the file tab, cmd-K on those lines in a results tab comments on the
// text as it is at the key press, on the right file and lines.
//
// Held (not kept here, they pass, with and without a frame between):
// typing on the line; new lines typed above (the comment names line 3);
// typing inside the results' own selection and splitting it (lines 1-2).
// Failing: an edit that brings into the target a line this excerpt never
// painted (a join with the next line; an undo of a line typed above),
// pressed before the results repaint: "press again", where the file tab
// itself takes the same press (seenLines walks the person's entries back
// with a left bias onto lines only the file tab painted).

// revOwnEditThenCommentInResults: search "beta", caret on "alpha beta" in
// the results, a frame; then edit applies the person's typing in the file
// tab; then, with no frame, the keys go back to the results and cmd-K
// opens the box there; the words are sent to the book.
func revOwnEditThenCommentInResults(t *testing.T, edit func(s *surface), wantQuote string, wantLine int) {
	t.Helper()
	w, s, f := newSearch(t)
	f.res["beta"] = hits(false, false, "a.go:1", "a.go:2", "b.go:1")
	s.searchFor("beta")
	if err := w.MultibufferGoTo(s.h, "alpha"); err != nil {
		t.Fatal(err)
	}
	s.frame()
	s.key("cmd-alt-\\")
	if w.Focus() != "file" {
		t.Fatalf("keys in %q", w.Focus())
	}
	edit(s)
	s.key("cmd-alt-\\")
	if w.Focus() != "results" {
		t.Fatalf("keys in %q", w.Focus())
	}
	s.key("cmd-K")
	if w.comp == nil {
		t.Fatalf("own edit in the file tab, then cmd-K in the results: no box (%q); the ruling: his own edits count as seen in every view", w.Message())
	}
	text := w.tabs["a.go"].doc.Buf.Snapshot().Text().String()
	if q := w.comp.sel.Quote; strings.TrimSuffix(q, "\n") != wantQuote || w.comp.sel.Start < 0 || w.comp.sel.End > len(text) || text[w.comp.sel.Start:w.comp.sel.End] != q {
		t.Fatalf("box on %q at %d..%d (file now %q); want %q", q, w.comp.sel.Start, w.comp.sel.End, text, wantQuote)
	}
	if w.comp.first != wantLine || w.comp.last != wantLine || w.comp.tab.path != "a.go" {
		t.Fatalf("box on %s lines %d-%d, want a.go:%d", w.comp.tab.path, w.comp.first, w.comp.last, wantLine)
	}
	s.typ("why")
	s.press(port.KeyEnter, port.ModCtrl|port.ModAlt) // the send key: add and send
	s.settle()
	var got []comments.View
	for _, v := range w.trayList() {
		if v.Path == "a.go" {
			got = append(got, v)
		}
	}
	if len(got) != 1 {
		t.Fatalf("%d comments on a.go", len(got))
	}
	if a := got[0].Anchor; strings.TrimSuffix(a.Quote, "\n") != wantQuote || a.Lines != (comments.Lines{First: wantLine, Last: wantLine}) {
		t.Fatalf("the comment carries %q on %v; want %q on line %d", a.Quote, a.Lines, wantQuote, wantLine)
	}
}

// SMALL: the line joined with the next by the person's delete in the file
// tab, cmd-K in the results before they repaint: refused.
func TestRevTabsAOwnJoinThenCmdKInResults(t *testing.T) {
	revOwnEditThenCommentInResults(t, func(s *surface) {
		at := strings.Index(searchA, "\n")
		s.w.cur.ed.SelectRange(s.h, at, at)
		s.press(port.KeyDelete, 0)
	}, "alpha betagamma beta", 1)
}

// SMALL: the person's undo in the file tab of a line he typed above, cmd-K
// in the results before they repaint: refused.
func TestRevTabsAOwnUndoThenCmdKInResults(t *testing.T) {
	revOwnEditThenCommentInResults(t, func(s *surface) {
		s.w.cur.ed.SelectRange(s.h, 0, 0)
		s.typ("one\n")
		s.frame()
		s.chord('z', 0)
	}, "alpha beta", 1)
}
