package view

import (
	"testing"

	"github.com/somefunprojects/kaagaz/text/selection"
)

// A place restored (List.Place, Restore) brings the cursors back with the
// one that was first: esc then keeps it, not the newest or the top one.
func TestEscFirstAfterRestore(t *testing.T) {
	x, a, _ := twoFileList(t)
	x.l.FocusItem(x.h, 11)
	ed := x.l.EditorOf(11)
	l10, l11, l12 := offOfLine(a, 10)+2, offOfLine(a, 11)+2, offOfLine(a, 12)+2
	ed.setSel(0, selection.Caret(l11)) // the person starts on line 11
	rs := append(ed.sel.Ranges(), selection.Caret(l12), selection.Caret(l10))
	ed.setSel(len(rs)-1, rs...) // then adds below and above
	x.frame()
	if f := ed.Selections().First(); f != selection.Caret(l11) {
		t.Fatalf("setup: first %v, want %d", f, l11)
	}
	p := x.l.Place()
	ed.setSel(0, selection.Caret(l10))
	x.l.Restore(p)
	x.frame()
	_, fe := x.l.Focused()
	if n := len(fe.Selections().Ranges()); n != 3 {
		t.Fatalf("restored %d cursors, want 3", n)
	}
	fe.setSel(0, fe.sel.First()) // what esc does
	if rs := fe.Selections().Ranges(); len(rs) != 1 || rs[0] != selection.Caret(l11) {
		t.Fatalf("esc after a restore kept %v, want the caret at %d (the first cursor)", rs, l11)
	}
}

// Motions that make carets pass one another on a line (Home twice, then
// word motions, then typing): the first cursor is the one the person
// started from all along.
func TestEscFirstThroughSwappingMotions(t *testing.T) {
	for _, tc := range []struct {
		do   []string
		want string
	}{
		{[]string{"cursor.lineStart"}, "4"},
		{[]string{"cursor.lineStart", "cursor.lineStart"}, "0"},
		{[]string{"cursor.lineStart", "cursor.wordRight"}, "6"},
		{[]string{"cursor.lineStart", "cursor.lineEnd"}, "6"},
		{[]string{"cursor.lineStart", "cursor.wordLeft"}, "0"},
	} {
		x := newHarness(t, "    xy\nzz\n")
		x.setSel(0, selection.Caret(0))                     // the person starts at column 0
		x.setSel(1, selection.Caret(0), selection.Caret(4)) // adds one at the text
		for _, c := range tc.do {
			x.do(c)
		}
		x.do("select.collapse")
		x.wantSel(tc.want)
	}
	x := newHarness(t, "    xy\nzz\n")
	x.setSel(0, selection.Caret(0))
	x.setSel(1, selection.Caret(0), selection.Caret(4))
	x.do("cursor.lineStart")
	x.typ("Q") // Q at 0 (the added cursor) and at 4 (the first)
	x.wantText("Q    Qxy\nzz\n")
	x.do("select.collapse")
	x.wantSel("6")
}
