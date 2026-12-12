package view

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/selection"
)

// Reviewer (rev-be-comment). Promise 2/attack "toggle twice returns the
// exact text": a commented line whose indentation is 254 bytes has its
// marker's following space just past the 256-byte head toggleComment
// reads, so uncomment leaves the space behind.
func TestZZRevToggleCommentDeepIndentSpace(t *testing.T) {
	ind := strings.Repeat(" ", 254)
	src := ind + "x\n"
	x := newCommentHarness(t, "a.go", src)
	x.setSel(0, selection.Caret(len(ind)))
	x.do("edit.toggleComment")
	x.wantText(ind + "// x\n")
	x.do("edit.toggleComment")
	x.wantText(src)
}

// Same cut, one byte further: with 255 bytes of indentation the head ends
// in the middle of "//", the line is not seen as commented, and a second
// press comments it again instead of uncommenting.
func TestZZRevToggleCommentDeepIndentMarker(t *testing.T) {
	ind := strings.Repeat(" ", 255)
	src := ind + "x\n"
	x := newCommentHarness(t, "a.go", src)
	x.setSel(0, selection.Caret(len(ind)))
	x.do("edit.toggleComment")
	x.wantText(ind + "// x\n")
	x.do("edit.toggleComment")
	x.wantText(src)
}

// Promise 3: "the selection keeps covering the same lines". A selection
// over line 1 that ends at the start of line 2 (so it does not touch line
// 2), with a second cursor on line 2: both lines are commented, and the
// first selection's end, at the start of line 2 where a marker goes in,
// moves past the marker, so the selection now reaches into line 2.
func TestZZRevToggleCommentSelEndStaysAtLineStart(t *testing.T) {
	x := newCommentHarness(t, "a.go", "a\nb\n")
	x.setSel(0, selection.Range{Anchor: 0, Head: 2}, selection.Caret(3))
	x.do("edit.toggleComment")
	x.wantText("// a\n// b\n")
	x.wantSel("0>5* 9") // the first still ends at the start of line 2
}
