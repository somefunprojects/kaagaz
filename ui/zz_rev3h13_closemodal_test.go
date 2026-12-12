package ui

import (
	"slices"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/view"
)

// BIG: When a single-tab close modal (CloseTab) is open for a.go and a
// whole-editor close request (CloseHostClose, docs == nil) joins it, m.why
// stays CloseTab. If another open file b.go becomes dirty before SaveAll
// finishes, chooseClose skips w.CloseStates() because m.why == CloseTab, and
// closes the modal reporting OutcomeSaved (Left empty) to the whole-editor
// request while b.go is still unsaved.
func TestZZRev3H13WholeEditorJoinOnCloseTabModalTracksNewDirtyOtherFile(t *testing.T) {
	w, s := newTabs(t, "a.go", "b.go")
	a := s.open("a.go")
	b := s.open("b.go")
	s.settle()

	// Dirty a.go; keep b.go clean.
	if err := w.Open(s.h, "a.go", nil); err != nil {
		t.Fatal(err)
	}
	s.frame()
	s.driver().Type("// dirty a\n")
	s.frame()

	var hostOuts []Outcome
	w.OpenCloseModal(s.h, CloseTab, []*view.Document{a.doc}, func(o Outcome) {})
	if !w.CloseModalOpen() {
		t.Fatal("premise: single-tab close modal did not open")
	}

	// Whole-editor close joins the open CloseTab modal.
	w.OpenCloseModal(s.h, CloseHostClose, nil, func(o Outcome) {
		hostOuts = append(hostOuts, o)
	})

	// b.go becomes dirty before SaveAll finishes.
	if err := w.Open(s.h, "b.go", nil); err != nil {
		t.Fatal(err)
	}
	s.frame()
	s.driver().Type("// dirty b\n")
	s.frame()

	w.TestAnswerCloseModal(ChooseSaveAll)
	deadline := time.Now().Add(5 * time.Second)
	for len(hostOuts) == 0 && time.Now().Before(deadline) {
		s.frame()
		time.Sleep(5 * time.Millisecond)
	}
	if len(hostOuts) == 0 {
		t.Fatal("modal outcome never delivered")
	}

	if !w.CloseModalOpen() && len(hostOuts[0].Left) == 0 {
		var notClean []string
		for _, fs := range w.CloseStates() {
			if !fs.Clean() {
				notClean = append(notClean, fs.Path)
			}
		}
		if slices.Contains(notClean, "b.go") {
			t.Fatalf("whole-editor close joined CloseTab modal and closed with %+v (Left empty) while b.go is still unsaved (%+v)", hostOuts[0], b.doc.CloseState())
		}
	}
}
