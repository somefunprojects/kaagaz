package ui

import (
	"testing"
)

// 6: When Find is open in the second side and the first side's only tab closes,
// roles() shifts sides[paneRight] to sides[paneLeft] without updating w.inp.at.
// The Find box disappears from layout while remaining open and eating all keys.
func TestZZNeonInputBoxVanishesWhenFirstSideCloses(t *testing.T) {
	w, s := newFind(t, map[string]string{"a.go": abc, "b.go": "one\ntwo\nthree\n"})
	w.Open(s.h, "b.go", nil)
	s.settle()
	w.Run(s.h, CmdTabToSecond)
	s.frame()
	s.chord('f', 0)
	s.typ("two")
	s.frame()
	if w.lay.inputBox.Dy() <= 0 {
		t.Fatalf("Find box not laid out initially: %v", w.lay.inputBox)
	}
	// Close the only tab in the first side (a.go).
	w.closeTab(s.h, "a.go")
	s.frame()
	if w.inp != nil && w.lay.inputBox.Dy() <= 0 {
		t.Fatalf("Find box is still open (Focus=%q, eating keys) but vanished from layout: inputBox=%v", w.Focus(), w.lay.inputBox)
	}
}
