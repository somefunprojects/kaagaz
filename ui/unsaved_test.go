package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/wire"
)

// Unsaved lists the open buffers with unsaved edits, read off the UI
// goroutine (no frames needed): an edit puts the file there, a save takes
// it out.
func TestControlUnsaved(t *testing.T) {
	l, _ := newLoop(t)
	s := newSurface(t, l.W)
	d := s.driver()
	s.settle()
	ctl := NewControl(l.W, wire.NewHub(nil))
	if u := ctl.Unsaved(); len(u) != 0 {
		t.Fatalf("before any edit: %+v", u)
	}
	if err := d.GoTo("// Point is"); err != nil {
		t.Fatal(err)
	}
	d.Type("// Edited by hand.\n")
	s.frame()
	u := ctl.Unsaved()
	if len(u) != 1 || u[0].Path != l.W.Summary().File || !strings.Contains(u[0].Text.Text().String(), "// Edited by hand.") {
		t.Fatalf("after an edit: %+v (file %s)", u, l.W.Summary().File)
	}
	d.Chord('S', 0)
	s.until("the save", func() bool { return !l.W.Document().Modified() })
	if u := ctl.Unsaved(); len(u) != 0 {
		t.Fatalf("after the save: %+v", u)
	}
}
