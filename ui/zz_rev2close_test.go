package ui

import (
	"testing"
)

// Re-review of be-close (R85) at 3bac79de: the fix round makes every
// auto-repeat of the tab-close key close nothing (frame.go key: "a held close
// key is one close"). That cures the held cmd-W that discarded, but it also
// stops a held cmd-W from closing clean tabs one after another, which VS
// Code, Sublime, Zed and every browser do (owner's bar: "as good as current
// editors"). The data-safe rule they share: a repeat may close a clean tab,
// and is never the "close again" that discards (their dialog swallows it).

// SMALL: three clean tabs, cmd-W held (one press, two repeats): mainstream
// editors close c and b; here only c closes.
func TestZZRev2HeldCloseKeyClosesCleanTabs(t *testing.T) {
	w, s := newTabs(t, "a.go", "b.go", "c.go")
	s.open("b.go")
	s.open("c.go")
	press, ok := ParseKey("cmd-W")
	if !ok {
		t.Fatal("cmd-W does not parse")
	}
	rep := press
	rep.Repeat = true
	s.w.Event(s.h, press)
	s.settle()
	s.w.Event(s.h, rep)
	s.settle()
	s.w.Event(s.h, rep)
	s.settle()
	if w.tabs["b.go"] != nil || w.tabs["c.go"] != nil {
		t.Fatalf("cmd-W held over clean tabs closed c.go only (b.go open: %v, c.go open: %v); mainstream editors close one tab per repeat until a tab with unsaved edits stops them",
			w.tabs["b.go"] != nil, w.tabs["c.go"] != nil)
	}
}

// The other half of the same rule, which holds today and must keep holding
// if the one above is fixed: a repeat that reaches a tab with unsaved edits
// is its first close at most (refused, the line said), never its discard.
func TestZZRev2HeldCloseKeyNeverDiscards(t *testing.T) {
	w, s := newTabs(t, "a.go", "b.go", "c.go")
	b := s.open("b.go")
	b.ed.ReplaceText(0, 0, "typed ")
	s.settle()
	s.open("c.go")
	press, _ := ParseKey("cmd-W")
	rep := press
	rep.Repeat = true
	s.w.Event(s.h, press)
	s.settle()
	for range 4 {
		s.w.Event(s.h, rep)
		s.settle()
	}
	if w.tabs["b.go"] == nil || b.doc.Buf.Snapshot().Text().String() != "typed one\ntwo\n" {
		t.Fatal("cmd-W held: the repeats discarded b.go's unsaved text")
	}
}
