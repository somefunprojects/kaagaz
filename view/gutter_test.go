package view

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// The gutter (Piyush, 2026-11-21): [comment cell][number][marker column]
// text. The comment cell is a row's height square; the whole cell is the
// button's target; the text starts in the same place whether or not a line
// has a mark or a button, or the pane takes comments at all.

func TestGutterOrderAndSquareCell(t *testing.T) {
	x := newBtnRig(t, "one\ntwo\nthree\nfour\n", false)
	e := x.ed
	if e.commentW() != e.lineH {
		t.Errorf("comment cell %v wide, a row is %v high: not square", e.commentW(), e.lineH)
	}
	if !(0 < e.numLeft() && e.numLeft() == e.commentW() && e.numRight() < e.gutterW() && e.gutterW() <= e.textLeft()) {
		t.Errorf("gutter order: cell [0,%v) number [%v,%v) marker column to %v, text at %v",
			e.commentW(), e.numLeft(), e.numRight(), e.gutterW(), e.textLeft())
	}
	if got := e.gutterW() - e.numRight(); got < e.Theme.Space.MarkerCol {
		t.Errorf("marker column %v wide, the theme reserves %v", got, e.Theme.Space.MarkerCol)
	}
	// a wider marker column moves the text right by it (rounded to a char)
	e.Theme.Space.MarkerCol += 3 * testCW
	if got := e.textLeft(); got < e.numRight()+e.Theme.Space.MarkerCol {
		t.Errorf("text at %v, left of the marker column's end %v", got, e.numRight()+e.Theme.Space.MarkerCol)
	}
}

// textCol is the grid column where row r's text "want" begins.
func textCol(t *testing.T, x *btnRig, r int, want string) int {
	t.Helper()
	row := x.sf.Grid().RowText(r)
	i := strings.Index(row, want)
	if i < 0 {
		t.Fatalf("row %d %q has no %q", r, row, want)
	}
	return i
}

func TestGutterTextDoesNotMove(t *testing.T) {
	plain := newBtnRig(t, "one\ntwo\nthree\nfour\n", false)
	plain.ed.OnComment = nil
	plain.frame()
	want := textCol(t, plain, 1, "two")
	marked := newBtnRig(t, "one\ntwo\nthree\nfour\n", true) // a mark on "two"
	if got := textCol(t, marked, 1, "two"); got != want {
		t.Errorf("with a mark: text at column %d, without %d", got, want)
	}
	marked.send(port.PointerMove, at(1, 20), 0) // the button shows beside the mark
	marked.frame()
	if b := marked.button(); b != "1" {
		t.Fatalf("button = %s, want 1", b)
	}
	if got := textCol(t, marked, 1, "two"); got != want {
		t.Errorf("with a mark and the button: text at column %d, without %d", got, want)
	}
	if plain.ed.textLeft() != marked.ed.textLeft() {
		t.Errorf("textLeft %v with no comments, %v with", plain.ed.textLeft(), marked.ed.textLeft())
	}
}

// Every point of the comment cell of the hovered line is the button: a
// press and release anywhere in it comments on the line.
func TestGutterWholeCellIsTheButton(t *testing.T) {
	x := newBtnRig(t, "one\ntwo\nthree\nfour\n", false)
	w := x.ed.commentW()
	for i, px := range []float32{0, 1, w / 2, w - 0.1} {
		for _, py := range []float32{21, 21 + 10, 41.9} {
			x.send(port.PointerMove, at(1, 20), 0)
			x.frame()
			p := port.Point{X: px, Y: py}
			x.send(port.PointerMove, p, 0)
			x.send(port.PointerPress, p, 0)
			x.send(port.PointerRelease, p, 0)
			x.frame()
			if len(x.got) != 1 || x.got[0] != "4-7" {
				t.Errorf("press at %v (case %d): %v, want [4-7] (line 2)", p, i, x.got)
			}
			x.got = nil
		}
	}
	// just right of the cell is the number: not the button
	p := port.Point{X: w, Y: 30}
	x.send(port.PointerMove, p, 0)
	x.send(port.PointerPress, p, 0)
	x.send(port.PointerRelease, p, 0)
	if len(x.got) != 0 {
		t.Errorf("a press on the number commented: %v", x.got)
	}
}
