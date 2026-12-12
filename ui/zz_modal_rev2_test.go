package ui

import (
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/view"
)

// Review 2 of keys-modal (R95, 5cebbaea): failing tests only.

// BIG 1 (Promise 4: "Nothing closes until every named file is clean or the
// person chose Discard or Cancel"):
// When an agent edit arrives on a named file while Save all is saving it,
// saveDoc sees d.SavedRev() >= rev (the revision it started saving) and
// returns FileSaved. chooseClose then removes the document from m.docs without
// checking d.CloseState(), closes the modal with OutcomeSaved, and quits the
// program while the document still has the unsaved agent edit.
func TestZZModalRev2AgentEditDuringSaveAllQuitsWithUnsavedFile(t *testing.T) {
	var g *zzModalRev1Store
	w, _, s := newMemWorkspace(t, map[string]string{"a.go": "one\ntwo\n", "b.go": "one\ntwo\n"}, "a.go", func(c *Config) {
		g = &zzModalRev1Store{memStore: c.Store.(*memStore)}
		c.Store = g
	})
	quits := 0
	w.cfg.Quit = func() { quits++ }
	s.settle()
	b := s.open("b.go")
	s.typeText("x")
	s.settle()

	if w.MayClose() {
		t.Fatal("MayClose returned true with dirty b.go")
	}
	s.frame()

	// Gate Replace so Save all stays in flight while an agent edit lands on b.go.
	gate := make(chan struct{})
	entered := make(chan struct{}, 1)
	g.mu.Lock()
	g.gate, g.entered = gate, entered
	g.mu.Unlock()

	s.key("enter")
	s.release("enter")
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		close(gate)
		t.Fatal("Save all never started saving b.go")
	}

	// Agent edits b.go while its earlier revision is being saved.
	agentEdit(t, b.doc.Buf)
	close(gate)
	s.settle()

	if b.doc.CloseState().Unsaved() && (quits > 0 || !w.CloseModalOpen()) {
		t.Fatalf("Save all quit (%d) or closed modal (%v) while b.go still has unsaved agent edit", quits, w.CloseModalOpen())
	}
}

// BIG 2 (Promise 1: "any close (a tab's x, cmd-W, cmd-Q, Dock quit, the red
// button) that meets a document that is not clean opens a modal over the
// window"):
// When a document has a save in flight AND unsaved edits made after that save
// started (CloseState().Asks() == true, Flight == FlightSave), cmd-W / tab x
// refuses in the strip via closeRefusal instead of opening the close modal.
func TestZZModalRev2TabCloseWhileSavingWithUnsavedEditsOpensModal(t *testing.T) {
	var g *zzModalRev1Store
	w, _, s := newMemWorkspace(t, map[string]string{"a.go": "one\ntwo\n", "b.go": "one\ntwo\n"}, "a.go", func(c *Config) {
		g = &zzModalRev1Store{memStore: c.Store.(*memStore)}
		c.Store = g
	})
	s.settle()
	b := s.open("b.go")
	s.typeText("x")
	s.settle()

	gate := make(chan struct{})
	entered := make(chan struct{}, 1)
	g.mu.Lock()
	g.gate, g.entered = gate, entered
	g.mu.Unlock()
	defer func() {
		select {
		case <-gate:
		default:
			close(gate)
		}
	}()

	b.doc.Save(false)
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("save never started")
	}
	// Make another edit while the save is in flight so CloseState().Asks() is true.
	s.typeText("y")
	if cs := b.doc.CloseState(); cs.Flight != view.FlightSave || !cs.Asks() {
		t.Fatalf("setup: expected FlightSave && Asks(), got %+v", cs)
	}

	s.key("cmd-W")
	s.release("cmd-W")
	s.frame()
	if !w.CloseModalOpen() {
		t.Fatalf("cmd-W on a saving+unsaved tab did not open the close modal (message=%q)", w.Message())
	}
}
