package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/view"
)

// A move over a commented line carries the comment (b-ghost; R90(4), which
// refused it, retired): for a sent comment as for a draft, it stays on its
// text, as it was; one undo puts the text and the comment back; and after
// the move the comment key acts on the line as painted (R84: no "press
// again").
func TestLineMoveOverSentCommentThenCommentKey(t *testing.T) {
	for _, sent := range []bool{false, true} {
		l, _ := newLoop(t)
		s := newSurface(t, l.W)
		s.settle()
		w := l.W
		tx := w.Document().Buf.Snapshot().Text()
		line := strings.Count(tx.String()[:strings.Index(tx.String(), "type Point")], "\n")
		quote := tx.Slice(tx.LineStart(line), tx.LineEnd(line)).String()
		id := addLineDraft(t, l, line, "about it")
		if sent {
			if _, err := l.Book.Seal(comments.SealOptions{}); err != nil {
				t.Fatal(err)
			}
			w.bookChanged()
		}
		s.frame()
		ed := w.FileEditor()
		at := tx.LineStart(line - 1)
		ed.SelectRange(s.h, at, at)
		res, _ := ed.Exec(s.h, "edit.moveLineDown", view.Args{})
		s.settle()
		now := w.Document().Buf.Snapshot().Text()
		v, ok := l.Book.Get(id)
		if res != view.Done || now.String() == tx.String() {
			t.Errorf("sent=%v: the move over the comment was not done (%v, msg %q)", sent, res, ed.Message())
		}
		if !ok || v.Status == comments.Orphaned || v.Status == comments.Changed || now.Slice(v.Start, v.End).String() != quote || (sent && v.State != comments.Sent) {
			t.Errorf("sent=%v: the comment is %v %v %v, on %q", sent, v.State, v.Status, v.Reason, now.Slice(v.Start, v.End).String())
		}
		if v.Now.First != v.Anchor.Lines.First-1 {
			t.Errorf("sent=%v: the comment is on line %d, want %d (its line, moved up)", sent, v.Now.First, v.Anchor.Lines.First-1)
		}
		press(t, w, s.h, "cmd-K") // comment on the caret's line, as painted
		s.settle()
		if w.comp == nil || strings.Contains(w.Message(), "press again") {
			t.Errorf("sent=%v: after the refused move, cmd-K did not open the box (msg %q)", sent, w.Message())
		}
		l.Close()
	}
}
