package ui

import (
	"testing"
)

// Review 3 of keys-modal (R95, 04810753): failing tests only.

// BIG (Promise 4: "Nothing closes until every named file is clean or the
// person chose Discard or Cancel"):
// When a results tab shows b.go (dirty) and c.go (clean), closing the results
// tab opens the close modal naming only b.go. If an agent edit lands on c.go
// while the modal is open, choosing Discard all runs askTabClose's callback
// with discarded=true, skipping len(w.onlyHere(p))==0, setting
// p.bufs.discard=true, and closing the results tab — silently releasing and
// discarding c.go's unsaved edit without ever naming c.go or asking about it.
func TestZZModalRev3ResultsDiscardWithNewDirtyFileDropsUnnamedEdit(t *testing.T) {
	w, _, s := newMemWorkspace(t, map[string]string{
		"a.go": "package main\n",
		"b.go": "package b\n",
		"c.go": "package c\n",
	}, "a.go", nil)
	s.settle()

	if err := w.OpenMultibuffer(s.h, []string{"b.go:1-1", "c.go:1-1"}); err != nil {
		t.Fatal(err)
	}
	s.settle()

	bTab := w.tabs["b.go"]
	cTab := w.tabs["c.go"]
	if bTab == nil || cTab == nil {
		t.Fatalf("setup: expected b.go and c.go held by results tab, got b=%v c=%v", bTab != nil, cTab != nil)
	}
	if w.fileTab(bTab) != nil || w.fileTab(cTab) != nil {
		t.Fatal("setup: b.go and c.go should only be in the results tab")
	}

	// Make b.go dirty; c.go stays clean.
	agentEdit(t, bTab.doc.Buf)
	s.settle()

	// Close the results tab: modal opens naming only b.go.
	w.CloseMultibuffer(s.h)
	s.frame()
	if !w.CloseModalOpen() {
		t.Fatal("setup: CloseMultibuffer with dirty b.go did not open close modal")
	}

	// While the modal is open, an agent edit lands on c.go (unnamed in modal).
	agentEdit(t, cTab.doc.Buf)
	s.settle()
	if !cTab.doc.CloseState().Asks() {
		t.Fatalf("setup: expected c.go CloseState().Asks(), got %+v", cTab.doc.CloseState())
	}

	// Choose Discard all for b.go.
	s.tap("cmd-D")

	// c.go was never named in the modal: its unsaved edit must not be silently dropped.
	if w.tabs["c.go"] == nil && !w.CloseModalOpen() {
		t.Fatalf("Discard all closed results tab and silently dropped unnamed c.go's unsaved edit")
	}
}
