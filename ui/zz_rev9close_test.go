package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Ninth review of be-close (R85b, 064756e4): attacks not on the builder's
// list. Each test states the promise it holds the branch to.

// zzr9Text is the tab's text as its document has it.
func zzr9Text(t *tab) string { return t.doc.Buf.Snapshot().Text().String() }

// Promise 3 ("a held key of any kind ... never reaches a file wrongly") and
// promise 5 ("enter rule, all boxes"): the comment box is a box that enter
// closes (it adds the comment). Held, enter's repeats then reach the file
// the box was on and break its lines, as quick open's did before R85b.
func TestZZRev9HeldEnterInCommentBoxReachesTheFile(t *testing.T) {
	w, s := newTabs(t, "a.go", "b.go")
	a := w.cur
	if !w.Run(s.h, CmdComment) {
		t.Fatal("no comment box")
	}
	s.settle()
	if w.comp == nil {
		t.Fatal("the comment box did not open")
	}
	s.typeText("why?")
	s.settle()
	for range 4 { // enter held: the press and three repeats, no key-up yet
		s.press(port.KeyEnter, 0)
		s.settle()
	}
	if w.comp != nil {
		t.Fatal("enter did not add the comment")
	}
	if got := zzr9Text(a); got != "one\ntwo\n" {
		t.Fatalf("held enter in the comment box: its repeats reached a.go: %q", got)
	}
}

// Discarded, opened again: cmd-Z has nothing of the discarded edits to undo
// into the text read from disk.
func TestZZRev9UndoAfterDiscardLeavesTheDiskText(t *testing.T) {
	_, s := newTabs(t, "a.go", "b.go")
	b := s.open("b.go")
	s.typeText("typed ")
	s.settle()
	s.typeText("more ")
	s.settle()
	if !strings.HasPrefix(zzr9Text(b), "typed more ") {
		t.Fatalf("typing: %q", zzr9Text(b))
	}
	s.key("cmd-W")
	s.settle()
	s.discardPrompt()
	b2 := s.open("b.go")
	for range 3 {
		s.key("cmd-Z")
		s.settle()
	}
	if got := zzr9Text(b2); got != "one\ntwo\n" || b2.doc.Modified() {
		t.Fatalf("cmd-Z after a discard changed the disk's text: %q (modified %v)", got, b2.doc.Modified())
	}
}
