package ui

import (
	"strings"
	"sync"
	"testing"
	"time"
)

// dfrev4Until runs frames until cond holds or bound passes; it reports
// whether cond held (no Fatal: the caller says what failed).
func dfrev4Until(s *surface, bound time.Duration, cond func() bool) bool {
	for end := time.Now().Add(bound); time.Now().Before(end); {
		if cond() {
			return true
		}
		s.frame()
		time.Sleep(2 * time.Millisecond)
	}
	return cond()
}

// Review round 4, BIG A: a results tab is closed over a discard whose read
// hangs. The first Discard all times out (left); the second goes through
// discardOverSaves (FlightDiscard) and ends the modal as discarded, but the
// results tab's own callback asks again (closeResults -> onlyIn -> closeAsks
// counts FlightDiscard), so the modal comes straight back and the tab never
// closes while the read hangs. File tabs are spared by discardedOverSave in
// closeTabNow; results and review tabs are not. UNRUN on the Linux test machine.
func TestZZDfrev4ResultsTabDiscardAllOverHungDiscardReadCloses(t *testing.T) {
	var st *failReadMemStore
	w, _, s := newMemWorkspace(t, map[string]string{
		"a.go": "package a\n",
		"b.go": "package b\n",
	}, "a.go", func(c *Config) {
		c.SaveWait = 60 * time.Millisecond
		st = &failReadMemStore{memStore: c.Store.(*memStore), errs: map[string]error{}, gates: map[string]chan struct{}{}}
		c.Store = st
	})
	s.settle()
	if err := w.OpenMultibuffer(s.h, []string{"b.go:1-1"}); err != nil {
		t.Fatal(err)
	}
	s.settle()
	bt := w.tabs["b.go"]
	if bt == nil {
		t.Fatal("premise: the results tab holds no b.go")
	}
	agentEdit(t, bt.doc.Buf)
	s.settle()

	gate := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(gate) }) }
	t.Cleanup(release)
	st.mu.Lock()
	st.gates["b.go"] = gate
	st.mu.Unlock()

	w.CloseMultibuffer(s.h)
	s.frame()
	if !w.CloseModalOpen() || !strings.Contains(w.ModalText(), "b.go") {
		t.Fatalf("premise: closing the results tab did not ask about b.go: %q", w.ModalText())
	}
	// Discard all #1: the discard's read hangs; DiscardDocs's bound ends it
	// (timed out) and the modal stays open naming b.go.
	w.TestAnswerCloseModal(ChooseDiscardAll)
	if !dfrev4Until(s, 5*time.Second, func() bool { return w.modal != nil && !w.modal.busy && len(w.modal.left) > 0 }) {
		t.Fatalf("premise: first Discard all did not leave b.go (modal %q)", w.ModalText())
	}
	// Discard all #2: the person's way out of the hung read.
	w.TestAnswerCloseModal(ChooseDiscardAll)
	if !dfrev4Until(s, 2*time.Second, func() bool { return !w.CloseModalOpen() && w.Multibuffer() == nil }) {
		t.Fatalf("second Discard all over b.go's hung discard read: results tab open=%v, modal open=%v %q; want the tab closed and no modal",
			w.Multibuffer() != nil, w.CloseModalOpen(), w.ModalText())
	}
}

// Review round 4, BIG B: the round-4 fix taught discardOverSaves a hung
// discard read (FlightDiscard) but not the rest of the class: a reload the
// person asked for (cmd-alt-R, FlightReload) or a merge whose read hangs.
// Discard all then goes through DiscardDocs, which waits for the flight to
// end, times out, and leaves the modal up: the tab (and a quit) cannot close
// while the read hangs, though view.Close would not wait for it (R105).
// UNRUN on the Linux test machine.
func TestZZDfrev4DiscardAllOverHungReloadClosesTab(t *testing.T) {
	var st *failReadMemStore
	w, _, s := newMemWorkspace(t, map[string]string{
		"a.go": "package a\n",
		"b.go": "package b\n",
	}, "a.go", func(c *Config) {
		c.SaveWait = 60 * time.Millisecond
		st = &failReadMemStore{memStore: c.Store.(*memStore), errs: map[string]error{}, gates: map[string]chan struct{}{}}
		c.Store = st
	})
	s.settle()
	s.typ("// mine a\n")
	s.frame()
	da := w.DocumentOf("a.go")

	gate := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(gate) }) }
	t.Cleanup(release)
	st.mu.Lock()
	st.gates["a.go"] = gate
	st.mu.Unlock()

	if !da.Reload() { // the person's cmd-alt-R; its read hangs
		t.Fatal("premise: Reload did not start")
	}
	if err := w.CloseFile(s.h, "a.go"); err != errAsking {
		t.Fatalf("premise: CloseFile = %v, want errAsking", err)
	}
	if !dfrev4Until(s, 2*time.Second, w.CloseModalOpen) {
		t.Fatal("premise: the close modal did not open")
	}
	w.TestAnswerCloseModal(ChooseDiscardAll)
	if !dfrev4Until(s, 2*time.Second, func() bool { return w.tabs["a.go"] == nil && !w.CloseModalOpen() }) {
		t.Fatalf("Discard all over a.go's hung reload: tab open=%v, modal open=%v %q; want the tab closed (the text dropped)",
			w.tabs["a.go"] != nil, w.CloseModalOpen(), w.ModalText())
	}
}
