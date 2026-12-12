package ui

import "testing"

func TestLastingNoteLeavesOutAnOpeningLine(t *testing.T) {
	w := &Workspace{}
	w.sayOpening(&place{}, "opening a.go…")
	if got := w.LastingNote(); got != "" {
		t.Fatalf("an opening line lasts: %q", got)
	}
	w.say("search stopped: internal error")
	if got := w.LastingNote(); got != "search stopped: internal error" {
		t.Fatalf("a later note over it: %q", got)
	}
}
