package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/wire"
)

// rev2-tabs-d: PutSides after a host placed the keys and lines.
//
// PutSides says "its caret and scroll put back as PutBack does", and
// PutBack yields to a host's Open with lines or to the person, who came
// first. A file kept in the second side only is carried there and its
// caret put back with fresh=true, whatever happened to that view since:
// the host's lines (a dt open --lines, an agent's "look here") are lost.
func TestRev2TabsDPutSidesKeepsTheHostsLines(t *testing.T) {
	w, s, _ := newSearch(t)
	if err := w.Open(s.h, "b.go", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if err := w.Open(s.h, "b.go", &wire.LineRange{From: 2, To: 2}); err != nil { // the host: look at line 2
		t.Fatal(err)
	}
	s.settle()
	b := w.tabs["b.go"]
	want := b.ed.Selections().Main()
	if want.Head == 0 && want.Anchor == 0 {
		t.Fatal("setup: the host's lines selected nothing")
	}
	if w.PutBack(TabState{Path: "b.go", Line: 0, Col: 0}) {
		t.Fatal("setup: PutBack did not yield to the host")
	}
	w.PutSides([]string{"a.go"}, SideState{Tabs: []TabState{{Path: "b.go", Line: 0, Col: 0}}, Active: 0}, SidesLayout{Share: 0.5, ReviewSide: 1})
	s.frame()
	v := w.fileTab(b)
	if got := v.ed.Selections().Main(); got != want {
		t.Fatalf("the reopen took the host's lines away: selection %v, the host put %v", got, want)
	}
}
