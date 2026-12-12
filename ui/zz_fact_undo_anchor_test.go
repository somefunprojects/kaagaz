package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/view"
)

// Fact-finding (front, 2026-11-24), no line commands involved: does an
// ordinary edit that deletes a comment's text, then one cmd-Z, bring the
// comment's anchor back? It asserted the gap; b-ghost flipped it (builder,
// on the brief) to assert the promise: back on the same text after undo,
// detached again after redo, back again after a second undo.
func TestZZFactUndoAnchor(t *testing.T) {
	for _, c := range []struct {
		name string
		sent bool
		edit func(s *surface, ed *view.Editor, a, z int)
	}{
		{"cut the line, draft", false, cutLine},
		{"type over it, draft", false, typeOver},
		{"cut the line, sent", true, cutLine},
		{"type over it, sent", true, typeOver},
	} {
		t.Run(c.name, func(t *testing.T) {
			l, _ := newLoop(t)
			defer l.Close()
			s := newSurface(t, l.W)
			s.settle()
			tx := l.W.Document().Buf.Snapshot().Text()
			line := strings.Count(tx.String()[:strings.Index(tx.String(), "type Point")], "\n")
			quote := tx.Slice(tx.LineStart(line), tx.LineEnd(line)).String()
			id := addLineDraft(t, l, line, "about it")
			if c.sent {
				if _, err := l.Book.Seal(comments.SealOptions{}); err != nil {
					t.Fatal(err)
				}
				l.W.bookChanged()
			}
			s.frame()
			ed := l.W.FileEditor()
			c.edit(s, ed, tx.LineStart(line), tx.LineEnd(line))
			s.settle()
			if v, _ := l.Book.Get(id); v.Status != comments.Orphaned {
				t.Fatalf("premise: the edit did not orphan it: %v", v.Status)
			}
			ed.Exec(s.h, "edit.undo", view.Args{})
			s.settle()
			now := l.W.Document().Buf.Snapshot().Text()
			if now.String() != tx.String() {
				t.Fatal("premise: one undo did not give the text back")
			}
			check := func(when string, want bool) {
				t.Helper()
				now := l.W.Document().Buf.Snapshot().Text()
				v, ok := l.Book.Get(id)
				restored := ok && v.Status == comments.Current && now.Slice(v.Start, v.End).String() == quote
				if restored != want || !want && (v.Status != comments.Orphaned || v.Reason != comments.ReasonTextDeleted) {
					t.Errorf("%s, %s: restored=%v (want %v) status=%v reason=%v", c.name, when, restored, want, v.Status, v.Reason)
				}
			}
			check("after the undo", true)
			ed.Exec(s.h, "edit.redo", view.Args{})
			s.settle()
			check("after the redo", false)
			ed.Exec(s.h, "edit.undo", view.Args{})
			s.settle()
			check("after a second undo", true)
		})
	}
}

func cutLine(s *surface, ed *view.Editor, a, _ int) {
	ed.SelectRange(s.h, a, a)
	ed.Exec(s.h, "clipboard.cut", view.Args{})
}

func typeOver(s *surface, ed *view.Editor, a, z int) {
	ed.SelectRange(s.h, a-1, z+1) // from the line before's end into the line after
	ed.Exec(s.h, "edit.insert", view.Args{Text: "X"})
}
