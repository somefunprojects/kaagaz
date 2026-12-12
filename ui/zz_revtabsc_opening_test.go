package ui

import (
	"strings"
	"testing"
)

// Reviewer (rev-tabs-c, of 598ec0dc): the Keys tab opened while a
// person's open is still reading (quick open of b.go, its read gated).
// The Keys tab has the keys: what is typed is the filter's, never refused
// as "b.go is still opening" (that line is about the file left, and the
// filter is no file); and when b.go lands, no letter typed into the
// filter goes into b.go's code.
func TestZZRevTabsCKeysWhileAnOpenReads(t *testing.T) {
	w, _, s, gate := quickOpenGated(t, "b.go")
	s.key("cmd-shift-/")
	if w.Focus() != "keys" {
		t.Fatalf("cmd-shift-/ during the read: focus %q, said %q", w.Focus(), w.Message())
	}
	s.typ("fo")
	if k := w.keysFocused(); k == nil || k.filter != "fo" || strings.Contains(w.Message(), "still opening") {
		t.Errorf("typed into the filter during the read: filter %+v, said %q", k, w.Message())
	}
	close(gate)
	s.landed()
	s.settle()
	s.typ("ld")
	if tabText(w, "b.go") != "package b\n" || tabText(w, "a.go") != "package a\n" {
		t.Fatalf("letters typed in the Keys tab reached code: b.go %q a.go %q (focus %q)", tabText(w, "b.go"), tabText(w, "a.go"), w.Focus())
	}
}
