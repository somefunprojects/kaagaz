package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// A range comment and a comment on its first line (Piyush, 2026-11-21:
// two dots over each other, neither reachable): the line has one mark, a
// press on it opens both comments in one box, in the order they were
// made, each with its own state; a second press closes it.
func TestMarkOfALineOpensAllItsComments(t *testing.T) {
	l, _ := newLoop(t)
	defer l.Close()
	s := newSurface(t, l.W)
	d := s.driver()
	s.settle()
	w := l.W
	if err := d.GoTo("// Dx returns"); err != nil {
		t.Fatal(err)
	}
	d.Keys(port.KeyDown, port.ModShift, 2) // a range of three lines
	d.Chord('K', 0)
	d.Type("over the range")
	d.Key(port.KeyEnter, 0)
	s.settle()
	r := w.commentsBy("over the range")
	if len(r) != 1 {
		t.Fatalf("the range comment was not added: %q", w.Message())
	}
	// a selection in its first line (the comment key on the whole line
	// would go on with the range's draft, which begins there: no second box)
	if err := d.GoTo("Dx returns"); err != nil {
		t.Fatal(err)
	}
	d.Keys(port.KeyEnd, port.ModShift, 1)
	c := addComment(t, s, d, "", "on its first line")
	a := r[0].ID
	s.frame()
	pa, okA := w.MarkPoint(a)
	pc, okC := w.MarkPoint(c)
	if !okA || !okC || pa != pc {
		t.Fatalf("marks at %v %v and %v %v: want one mark for the line", pa, okA, pc, okC)
	}
	if w.BoxOpen(a) || w.BoxOpen(c) {
		t.Fatal("a box is open before any press")
	}
	d.Click(pa, 1)
	s.frame()
	if !w.BoxOpen(a) || !w.BoxOpen(c) {
		t.Fatalf("after a press on the mark: open %v %v, want both", w.BoxOpen(a), w.BoxOpen(c))
	}
	text := w.BoxText(a)
	if text == "" || text != w.BoxText(c) {
		t.Fatalf("the two comments are not in one box:\n%s\n--\n%s", text, w.BoxText(c))
	}
	i, j := strings.Index(text, "over the range"), strings.Index(text, "on its first line")
	if i < 0 || j < 0 || i > j {
		t.Fatalf("the box does not hold both in the order made:\n%s", text)
	}
	// each part keeps its own head (who and state)
	if strings.Count(text, "\n  ") < 2 || len(strings.Split(text, "\n")) < 4 {
		t.Fatalf("the box has not a head and text for each comment:\n%s", text)
	}
	// each comment can be pressed in the box
	if _, ok := w.BoxPoint(a); !ok {
		t.Error("the range comment has no place in the box")
	}
	if _, ok := w.BoxPoint(c); !ok {
		t.Error("the line comment has no place in the box")
	}
	d.Click(pa, 1)
	s.frame()
	if w.BoxOpen(a) || w.BoxOpen(c) {
		t.Fatalf("a second press left open %v %v", w.BoxOpen(a), w.BoxOpen(c))
	}
}
