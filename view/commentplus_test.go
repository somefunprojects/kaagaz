package view

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// No + on the empty line past the last line break, hovered or tapped: the
// pane's comment key refuses it (nothing to comment on); the line before
// has it.
func TestCommentPlusNotPastLastLineBreak(t *testing.T) {
	x := newBtnRig(t, "one\ntwo\n", false)
	x.send(port.PointerMove, at(2, 10), 0)
	x.frame()
	if _, _, _, ok := x.ed.CommentButton(); ok {
		t.Fatal("a + on the empty line past the last line break")
	}
	x.send(port.PointerMove, at(1, 10), 0)
	x.frame()
	if l, _, _, ok := x.ed.CommentButton(); !ok || l != 1 {
		t.Fatalf("no + on the last line: %d %v", l, ok)
	}
	x.send(port.PointerLeave, at(1, 10), 0)
	x.send(port.PointerPress, at(2, 0.5), 0) // a tap on its gutter
	x.send(port.PointerRelease, at(2, 0.5), 0)
	x.frame()
	if l, _, _, ok := x.ed.CommentButton(); ok {
		t.Fatalf("a tap on the gutter past the last line break showed a + on %d", l)
	}
}
