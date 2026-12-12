package view

import (
	"strconv"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/selection"
)

// R84 (made exact after round 7): "his own edits since the frame count as
// seen; only others' edits on the target lines refuse". The person's caret
// is at the end of F's line (above the view, the band showing it); they
// type one letter and press the band before the next frame. The band's
// line changed by their own hand: the press jumps, it does not say "press
// again".
func TestRevStickyOwnEditThenBandPress(t *testing.T) {
	src := stickySrc()
	x := newSticky(t, src)
	at := strings.Index(src, headF) + len(headF)
	x.setSel(0, selection.Caret(at))
	x.top(lnF+10, 0)
	if !x.ed.band.ok || x.ed.band.line != lnF {
		t.Fatal("no band on F")
	}
	x.typ("x")
	x.click2(x.bandAt(1))
	if strings.Contains(x.ed.Message(), "press again") {
		t.Fatalf("own edit on the band's line refused the jump: %q", x.ed.Message())
	}
	x.wantSel(strconv.Itoa(strings.Index(src, headF)))
}

// Promise 1 in a generated file: a //line directive (goyacc, cgo, templ
// output) re-numbers lines for go/token's adjusted positions. The band must
// pin F's own line, not the line the directive names.
func TestRevStickyLineDirectiveBand(t *testing.T) {
	var b strings.Builder
	b.WriteString("package p\n\nvar a, b int\n\n//line gram.y:1\nfunc F() {\n")
	for range 60 {
		b.WriteString("\tprintln(a, b)\n")
	}
	b.WriteString("}\n")
	x := newSticky(t, b.String())
	x.top(30, 0)
	if !x.ed.band.ok || x.ed.band.text != "func F() {" {
		t.Fatalf("band %v on line %d reads %q, want F's line 5", x.ed.band.ok, x.ed.band.line, x.ed.band.text)
	}
}

// Promise 1 in an ordinary file: a func longer than the memo's 1 KB window
// whose body has string literals. A window that ends inside "..." is read
// as an error of the text (only raw strings and block comments are known
// cuts), the memo sticks, and no band is painted.
func TestRevStickyLongFuncWithStrings(t *testing.T) {
	var b strings.Builder
	b.WriteString("package p\n\nfunc F() {\n")
	for i := range 200 {
		b.WriteString("\tprintln(\"a message of a usual length\", " + strconv.Itoa(i) + ")\n")
	}
	b.WriteString("}\n")
	x := newSticky(t, b.String())
	var none []int
	for _, top := range []int{20, 60, 100, 150} {
		x.top(top, 0)
		if !x.ed.band.ok || x.ed.band.text != "func F() {" {
			none = append(none, top)
		}
	}
	if len(none) > 0 {
		t.Fatalf("no band on F with the top row at lines %v", none)
	}
}
