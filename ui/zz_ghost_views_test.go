package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/view"
)

// b-ghost, every view of the file: with the file in both sides, a draft
// whose line is cut is detached in what the panes paint (w.place, which
// both sides, excerpts, the review's code view and the tray all read),
// and after one undo it is back on its line there too, not only in the
// Book; a move of the line above carries it up a line, and undo puts it
// back. The UI carries ranges by position between Book reads (bookview
// stamp); an entry that puts text back makes it read the Book again.
func TestGhostEveryViewAfterUndoAndMove(t *testing.T) {
	l, _ := newLoop(t)
	defer l.Close()
	s := newSurface(t, l.W)
	s.settle()
	w := l.W
	tx := w.Document().Buf.Snapshot().Text()
	line := strings.Count(tx.String()[:strings.Index(tx.String(), "type Point")], "\n")
	quote := tx.Slice(tx.LineStart(line), tx.LineEnd(line)).String()
	id := addLineDraft(t, l, line, "about it")
	press(t, w, s.h, "cmd-\\") // the same file in the other side
	s.settle()
	painted := func(when string, wantLine int, want comments.AnchorStatus) {
		t.Helper()
		var v *comments.View
		for i, c := range w.commentList() {
			if c.ID == id {
				v = &w.commentList()[i]
			}
		}
		if v == nil {
			t.Fatalf("%s: comment not listed", when)
		}
		got, status := w.nowOf(v)
		snap := w.Document().Buf.Snapshot()
		a, b, ok := w.place(v, snap)
		on := ""
		if ok {
			on = snap.Text().Slice(a, b).String()
		}
		if status != want || want != comments.Orphaned && (got != wantLine || on != quote) {
			t.Errorf("%s: painted on line %d (%q) %v, want line %d %v", when, got, on, status, wantLine, want)
		}
	}
	painted("made", line+1, comments.Current)
	ed := w.FileEditor()
	ed.SelectRange(s.h, tx.LineStart(line), tx.LineStart(line))
	ed.Exec(s.h, "clipboard.cut", view.Args{})
	s.settle()
	painted("cut", 0, comments.Orphaned)
	ed.Exec(s.h, "edit.undo", view.Args{})
	s.settle()
	if w.Document().Buf.Snapshot().Text().String() != tx.String() {
		t.Fatal("premise: one undo did not give the text back")
	}
	painted("undone", line+1, comments.Current)
	at := tx.LineStart(line - 1)
	ed.SelectRange(s.h, at, at)
	ed.Exec(s.h, "edit.moveLineDown", view.Args{}) // the commented line jumps up
	s.settle()
	painted("moved", line, comments.Current)
	ed.Exec(s.h, "edit.undo", view.Args{})
	s.settle()
	painted("move undone", line+1, comments.Current)
	both := false
	for path, tb := range w.tabs {
		if tb.doc == w.Document() {
			vs := views(w, path)
			both = vs[0] != nil && vs[1] != nil
		}
	}
	if !both {
		t.Error("premise: the file is not in both sides")
	}
}

// An empty line's draft as the comment key makes it (Selection.Line): its
// line deleted, the views show it detached; undo, back; redo, detached.
func TestGhostEmptyLineDraftInTheViews(t *testing.T) {
	l, _ := newLoop(t)
	defer l.Close()
	s := newSurface(t, l.W)
	s.settle()
	w := l.W
	bs := w.Document().Buf.Snapshot()
	tx := bs.Text()
	line := strings.Count(tx.String()[:strings.Index(tx.String(), "\n\n")+1], "\n")
	a := tx.LineStart(line)
	v, err := l.Book.Add(Sample, comments.Selection{Rev: uint64(bs.Rev()), Start: a, End: a, Line: true}, "why empty?", comments.Human)
	if err != nil {
		t.Fatal(err)
	}
	w.bookChanged()
	s.settle()
	shown := func(when string, want bool) {
		t.Helper()
		for i, c := range w.commentList() {
			if c.ID == v.ID {
				_, st := w.nowOf(&w.commentList()[i])
				_, _, ok := w.place(&w.commentList()[i], w.Document().Buf.Snapshot())
				if ok != want || (st == comments.Orphaned) == want {
					t.Errorf("%s: placed=%v status=%v, want placed=%v", when, ok, st, want)
				}
			}
		}
	}
	shown("made", true)
	ed := w.FileEditor()
	ed.SelectRange(s.h, a, a)
	ed.Exec(s.h, "edit.deleteLine", view.Args{})
	s.settle()
	shown("deleted", false)
	ed.Exec(s.h, "edit.undo", view.Args{})
	s.settle()
	shown("undone", true)
	ed.Exec(s.h, "edit.redo", view.Args{})
	s.settle()
	shown("redone", false)
}
