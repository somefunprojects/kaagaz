package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/view"
)

// Promise 3 & R84: a comment on the trailing empty line of a file (which
// lineSpec pins as a zero-width marker at EOF) must not be silently jumped
// over or left stranded on another line by moveLineDown.
func TestZZNeonLinesMoveOverCommentedEmptyLastLine(t *testing.T) {
	l, _ := newLoop(t)
	defer l.Close()
	s := newSurface(t, l.W)
	s.settle()
	tx := l.W.Document().Buf.Snapshot().Text()
	lastLine := tx.LineCount() - 1
	if tx.LineStart(lastLine) != tx.Len() {
		t.Fatalf("premise: last line %d is not empty at EOF (start %d, len %d)", lastLine, tx.LineStart(lastLine), tx.Len())
	}
	id := addLineDraft(t, l, lastLine, "about trailing empty line")
	s.frame()

	ed := l.W.FileEditor()
	at := tx.LineStart(lastLine - 1)
	ed.SelectRange(s.h, at, at)
	res, _ := ed.Exec(s.h, "edit.moveLineDown", view.Args{})
	s.settle()

	now := l.W.Document().Buf.Snapshot().Text()
	v, ok := l.Book.Get(id)
	if !ok {
		t.Fatal("comment disappeared")
	}
	if res != view.Failed || now.String() != tx.String() || !strings.Contains(ed.Message(), "line has a comment") {
		t.Errorf("moveLineDown over commented empty last line was not refused: res=%v msg=%q; comment now at [%d,%d) line %d (status %v)",
			res, ed.Message(), v.Start, v.End, now.OffsetToPoint(v.Start).Line+1, v.Status)
	}
	if v.Status == comments.Orphaned {
		t.Errorf("comment became orphaned: %v", v.Reason)
	}
}
