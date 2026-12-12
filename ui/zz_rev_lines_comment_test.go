package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/view"
)

// R84: moving a line past its neighbour must not orphan or misplace the
// draft on that neighbour. The person moved line A; the draft is on B.
func TestZZRevLinesMoveKeepsNeighbourDraft(t *testing.T) {
	for _, c := range []struct {
		cmd   string
		caret int // relative to the draft's line
	}{
		{"edit.moveLineDown", -1}, // A above B moves down past B
		{"edit.moveLineUp", +1},   // A below B moves up past B
	} {
		t.Run(c.cmd, func(t *testing.T) {
			l, _ := newLoop(t)
			defer l.Close()
			s := newSurface(t, l.W)
			s.settle()
			tx := l.W.Document().Buf.Snapshot().Text()
			// a line with text whose neighbours have text too
			line := -1
			for ln := 3; ln < tx.LineCount()-3; ln++ {
				if strings.TrimSpace(tx.Slice(tx.LineStart(ln), tx.LineEnd(ln)).String()) != "" &&
					strings.TrimSpace(tx.Slice(tx.LineStart(ln+c.caret), tx.LineEnd(ln+c.caret)).String()) != "" {
					line = ln
					break
				}
			}
			bText := tx.Slice(tx.LineStart(line), tx.LineEnd(line)).String()
			id := addLineDraft(t, l, line, "about B")
			s.frame()
			ed := l.W.FileEditor()
			at := tx.LineStart(line + c.caret)
			ed.SelectRange(s.h, at, at)
			ed.Exec(s.h, c.cmd, view.Args{})
			s.settle()
			v, ok := l.Book.Get(id)
			if !ok {
				t.Fatal("the draft on the neighbouring line is gone")
			}
			now := l.W.Document().Buf.Snapshot().Text()
			if v.Status == comments.Orphaned || now.Slice(v.Start, v.End).String() != bText {
				t.Errorf("moving the line beside it: the draft on %q is %v (%v), on %q", bText, v.Status, v.Reason, now.Slice(v.Start, v.End).String())
			}
		})
	}
}

// A move and its undo leave the text as it was: the neighbour's draft must
// be back on its line (not orphaned for good by a press the person took back).
func TestZZRevLinesMoveUndoRestoresNeighbourDraft(t *testing.T) {
	l, _ := newLoop(t)
	defer l.Close()
	s := newSurface(t, l.W)
	s.settle()
	tx := l.W.Document().Buf.Snapshot().Text()
	line := strings.Count(tx.String()[:strings.Index(tx.String(), "type Point")], "\n")
	bText := tx.Slice(tx.LineStart(line), tx.LineEnd(line)).String()
	id := addLineDraft(t, l, line, "about B")
	s.frame()
	ed := l.W.FileEditor()
	at := tx.LineStart(line - 1)
	ed.SelectRange(s.h, at, at)
	ed.Exec(s.h, "edit.moveLineDown", view.Args{})
	s.settle()
	ed.Exec(s.h, "edit.undo", view.Args{})
	s.settle()
	now := l.W.Document().Buf.Snapshot().Text()
	if now.String() != tx.String() {
		t.Fatal("premise: the undo did not give the text back")
	}
	v, ok := l.Book.Get(id)
	if !ok || v.Status == comments.Orphaned || now.Slice(v.Start, v.End).String() != bText {
		t.Errorf("move then undo: the draft on %q is %v (%v), on %q", bText, v.Status, v.Reason, now.Slice(v.Start, v.End).String())
	}
}
