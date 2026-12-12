package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Reviewer (rev-tabs-c, of 598ec0dc): a composition in the filter does
// not outlive the keys leaving the Keys tab (the editors end theirs on a
// focus loss: view.Editor.endComposition). Left marked, the input method
// is told a composition is still open when the keys come back, and the
// first esc only forgets the stale mark: the filter is not cleared.
func TestZZRevTabsCMarkEndsWhenTheKeysLeave(t *testing.T) {
	w, s, _ := newSearch(t)
	s.key("cmd-shift-/")
	ti := w.TextInput()
	ti.ReplaceText(0, 0, "k")
	ti.SetMarkedRange(0, 1) // composing "k"
	s.key("cmd-shift-[")    // away to a.go, mid-composition
	s.key("cmd-shift-]")    // back
	if w.Focus() != "keys" {
		t.Fatalf("focus %q", w.Focus())
	}
	if a, b, ok := w.TextInput().MarkedRange(); ok {
		t.Errorf("a composition left marked across the keys leaving: [%d,%d)", a, b)
	}
	s.press(port.KeyEscape, 0)
	if k := w.keysFocused(); k == nil || k.filter != "" {
		t.Errorf("esc did not clear the filter: %+v", k)
	}
}
