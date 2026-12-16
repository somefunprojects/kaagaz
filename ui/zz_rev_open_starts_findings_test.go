package ui

import (
	"testing"
)

// Host Workspace.CloseFile reveals the neighbour .go tab via showIn with hostShows==0, firing SetOpened on a host action.
func TestZZRevOpenStartsHostCloseFileTellsOpened(t *testing.T) {
	w, s, _, got := openedRig(t)
	s.open("b.go")
	wantTold(t, w, got, "host Open b.go")
	if err := w.CloseFile(s.h, "b.go"); err != nil {
		t.Fatalf("CloseFile: %v", err)
	}
	s.settle()
	if w.cur.path != "a.go" {
		t.Fatalf("after host CloseFile: %s shown, want a.go", w.cur.path)
	}
	wantTold(t, w, got, "host CloseFile revealing neighbour a.go")
}
