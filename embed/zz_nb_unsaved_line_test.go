package embed

import (
	"strings"
	"testing"
)

// A host's Open at a line of a file with unsaved edits (front, 2026-11-24):
// opened, never refused, the caret at the buffer's line N, and one line
// (State.Note) says the sender counted on disk. A clean file: no sentence.
func TestZZNbUnsavedLineHostOpen(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t)})
	r.open("a.go", Lines{})            // the starting caret, nothing selected
	r.typeOK("// mine\n// mine too\n") // the buffer's lines are two below the disk's
	r.state("unsaved", func(s State) bool { return s.Dirty })
	r.open("b.go", Lines{From: 1, To: 1})
	if strings.Contains(r.ed.State().Note, "unsaved edits") {
		t.Fatalf("a clean file: %q", r.ed.State().Note)
	}
	r.open("a.go", Lines{From: 3, To: 3})
	s := r.state("a.go at 3", func(s State) bool { return s.Path == "a.go" && s.Selection.From == 3 })
	if line := strings.Split(r.text(), "\n")[2]; line != "package a" {
		t.Errorf("the caret's line 3 reads %q in %q", line, r.text())
	}
	want := "a.go has unsaved edits: line 3 is counted in what you see, the sender counted on disk"
	if s.Note != want {
		t.Errorf("note %q, want %q", s.Note, want)
	}
	// past the disk's 10 lines, inside the buffer's 12: opened, not refused
	r.open("a.go", Lines{From: 12, To: 12})
	r.state("a.go at 12", func(s State) bool { return s.Selection.From == 12 && strings.Contains(s.Note, "line 12 is counted") })
}
