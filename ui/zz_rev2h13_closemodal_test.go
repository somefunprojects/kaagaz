package ui

import (
	"os"
	"slices"
	"testing"
	"time"
)

// BIG: When a whole-editor close modal (docs == nil, CloseHostClose) is open
// for dirty a.go and another open file b.go becomes non-clean (e.g. deleted on
// disk -> DiskConflict) before/during SaveAll, chooseClose only inspects m.docs
// and closes the modal with OutcomeSaved (Left empty) even though b.go is still
// not clean in CloseStates().
func TestZZRev2H13OpenCloseModalNewDiskConflictOnOtherFileKeepsModalOpen(t *testing.T) {
	w, s := newTabs(t, "a.go", "b.go")
	_ = s.open("a.go")
	b := s.open("b.go")
	s.settle()

	// Dirty a.go; keep b.go clean.
	if err := w.Open(s.h, "a.go", nil); err != nil {
		t.Fatal(err)
	}
	s.frame()
	s.driver().Type("// dirty a\n")
	s.frame()

	var outs []Outcome
	w.OpenCloseModal(s.h, CloseHostClose, nil, func(o Outcome) {
		outs = append(outs, o)
	})
	if !w.CloseModalOpen() {
		t.Fatal("premise: close modal did not open")
	}

	// While the modal is open, b.go is deleted on disk -> DiskConflict (!Clean).
	if err := os.Remove(b.doc.Path); err != nil {
		t.Fatal(err)
	}
	b.doc.CheckDisk()
	s.settle()
	if !b.doc.CloseState().DiskConflict {
		t.Fatalf("premise: expected b.go DiskConflict=true, got %+v", b.doc.CloseState())
	}

	w.TestAnswerCloseModal(ChooseSaveAll)
	deadline := time.Now().Add(5 * time.Second)
	for len(outs) == 0 && time.Now().Before(deadline) {
		s.frame()
		time.Sleep(5 * time.Millisecond)
	}
	if len(outs) == 0 {
		t.Fatal("modal outcome never delivered")
	}

	if !w.CloseModalOpen() && len(outs[0].Left) == 0 {
		var notClean []string
		for _, fs := range w.CloseStates() {
			if !fs.Clean() {
				notClean = append(notClean, fs.Path)
			}
		}
		if slices.Contains(notClean, "b.go") {
			t.Fatalf("whole-editor close modal closed with %+v (Left empty) while b.go is still not clean (%+v)", outs[0], b.doc.CloseState())
		}
	}
}

// BIG: Workspace.Close() while the close modal is open leaves CloseModalOpen()
// true and never notifies pending modal callbacks.
func TestZZRev2H13WorkspaceCloseWithOpenModalClearsModalAndNotifies(t *testing.T) {
	w, s := newTabs(t, "a.go")
	_ = s.open("a.go")
	s.settle()

	s.driver().Type("// dirty a\n")
	s.frame()

	called := false
	w.OpenCloseModal(s.h, CloseHostClose, nil, func(o Outcome) {
		called = true
	})
	if !w.CloseModalOpen() {
		t.Fatal("premise: close modal did not open")
	}

	w.Close()

	if w.CloseModalOpen() {
		t.Fatalf("CloseModalOpen() is still true after Workspace.Close()")
	}
	if !called {
		t.Fatalf("OpenCloseModal done callback was never notified when Workspace.Close() ran")
	}
}
