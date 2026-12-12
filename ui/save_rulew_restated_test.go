package ui

import (
	"testing"
)

// Restates TestZZNeonR9798QuitPressedTwiceAfterDiscardOverHungSave
// (zz_neon_r9798_quit_twice_test.go), the promise unchanged: quit pressed
// twice after Discard all over a hung save does not reopen the modal or
// stall the quit. The original's store held "/ws/a.go" while the tab
// opens memRoot+"/a.go", so the tab read no file and no entry: under rule
// W (no base, a store with no exclusive create) its cmd-S now asks instead
// of reaching the store, and the hung save never starts. Here the store
// holds the file the tab opens.
func TestRuleWRestatedQuitPressedTwiceAfterDiscardOverHungSave(t *testing.T) {
	orig := newMemStore(map[string]string{memRoot + "/a.go": "package p\n"})
	st, entered, release := blockStore(t, orig, "a.go", false)
	defer release()

	quits := 0
	w, _, s := newMemWorkspace(t, nil, "a.go", func(cfg *Config) {
		cfg.Store = st
		cfg.Quit = func() { quits++ }
	})

	// Dirty a.go and start a save that hangs.
	s.typ("// hung\n")
	press(t, w, s.h, "cmd-S")
	waitCh(t, entered, "hung save reached store")

	// First quit opens the close modal.
	if w.MayClose() {
		t.Fatal("premise: MayClose returned true while save is in flight")
	}
	if !w.CloseModalOpen() {
		t.Fatal("premise: close modal did not open")
	}

	// User chooses Discard all over the hung save.
	w.TestAnswerCloseModal(ChooseDiscardAll)
	if w.CloseModalOpen() {
		t.Fatal("premise: close modal stayed open after Discard all over hung save")
	}

	// Second quit arrives before the next frame runs closeStep.
	w.MayClose()

	// Run frames: closeStep should complete the quit, not be stuck in a
	// reopened modal for the already-discarded hung save.
	for range 5 {
		s.frame()
	}
	if w.CloseModalOpen() {
		t.Fatalf("second MayClose reopened close modal after Discard all: %q", w.ModalText())
	}
	if quits != 1 {
		t.Fatalf("quits = %d, want 1 (quit stalled after second MayClose)", quits)
	}
}
