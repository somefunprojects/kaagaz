package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Reviewer (rev-undo-final). Attacks "redo's two presses" and "undo while a
// comment box is open in the same view". The comment box's editor is made
// by newEditor, which puts its document in the window's undo session
// (history.Session); a new person group in any document of the session
// drops every older redo in every file (view DECISIONS, "A new edit clears
// redo session-wide"). So writing a comment, which is no edit of any file
// (find's box is left out of the session for exactly that reason, find.go),
// throws away the file's redo: the person undoes a change, writes a
// comment about it, closes the box, and cmd-shift-Z says nothing to redo.
func TestZZRevUndoFinalCommentTypingDropsFileRedo(t *testing.T) {
	var b strings.Builder
	b.WriteString("package a\n\nfunc A() {}\n\nfunc B() {}\n")
	w, _, s := gatedWorkspace(t, map[string]string{"a.go": b.String()})
	s.landed()
	d := s.driver()
	if err := d.GoTo("func B"); err != nil {
		t.Fatal(err)
	}
	d.Type("XYZ")
	s.frame()
	for i := 0; i < 3 && strings.Contains(w.Text(), "XYZ"); i++ {
		d.Chord('Z', 0)
		s.frame()
		s.frame()
	}
	if strings.Contains(w.Text(), "XYZ") {
		t.Fatal("premise: undo did not take XYZ back")
	}
	if err := d.GoTo("func A"); err != nil {
		t.Fatal(err)
	}
	d.Chord('K', 0)
	s.frame()
	if w.comp == nil {
		t.Fatal("premise: no comment box")
	}
	d.Type("why was this here")
	s.frame()
	d.Key(port.KeyEscape, 0)
	s.frame()
	if w.comp != nil {
		t.Fatal("premise: escape did not close the box")
	}
	for i := 0; i < 3 && !strings.Contains(w.Text(), "XYZ"); i++ {
		d.Chord('Z', port.ModShift)
		s.frame()
		s.frame()
	}
	if !strings.Contains(w.Text(), "XYZ") {
		t.Errorf("after writing a comment, three cmd-shift-Z in the file did not redo the undone XYZ: the comment box's typing is in the window's undo session and cleared the file's redo")
	}
}
