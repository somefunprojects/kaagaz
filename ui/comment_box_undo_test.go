package ui

import (
	"strings"
	"testing"
)

// The comment box out of the window's undo session (rev-undo-final): its own
// undo still works inside it, and the file's text is never touched by it.
func TestCommentBoxUndoStaysInTheBox(t *testing.T) {
	w, _, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n\nfunc A() {}\n"})
	s.landed()
	d := s.driver()
	if err := d.GoTo("func A"); err != nil {
		t.Fatal(err)
	}
	d.Chord('K', 0)
	s.frame()
	if w.comp == nil {
		t.Fatal("premise: no comment box")
	}
	d.Type("first")
	s.frame()
	d.Type(" second")
	s.frame()
	file := w.Text()
	for i := 0; i < 4 && strings.Contains(w.comp.ed.Text(), "second"); i++ {
		d.Chord('Z', 0)
		s.frame()
		s.frame()
	}
	if got := w.comp.ed.Text(); strings.Contains(got, "second") {
		t.Fatalf("undo in the comment box did not take back its own typing: %q", got)
	}
	if w.Text() != file {
		t.Fatalf("undo in the comment box changed the file: %q", w.Text())
	}
}
