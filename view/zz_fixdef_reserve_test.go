package view

import (
	"testing"

	"github.com/somefunprojects/kaagaz/text/selection"
)

// fix-def promise 4: a reveal to a row already wholly on screen below any
// band that could be painted at that scroll does not scroll; the top row is
// reserved only where a band would cover it (a declaration whose first line
// is wholly above), or may (its parse has not landed).

// stays checks that reveal, with line the top row, leaves the scroll where
// it was and the target's row on screen below any band.
func (x *harness) stays(t *testing.T, name string, line int, reveal func(off int)) {
	t.Helper()
	x.top(line, 0)
	before := x.ed.ScrollY()
	off := x.ed.text.LineStart(line)
	reveal(off)
	x.frame()
	if got := x.ed.ScrollY(); got != before {
		t.Fatalf("%s onto line %d on the top row: scrolled %v -> %v", name, line, before, got)
	}
	x.landed(off)
}

func reveals(x *harness) map[string]func(off int) {
	return map[string]func(off int){
		"Jump":         func(off int) { x.ed.Jump(x.host, off, off) },
		"RevealOffset": func(off int) { x.ed.RevealOffset(x.host, off) },
		"RevealBelow": func(off int) {
			x.setSel(0, selection.Caret(off))
			x.ed.RevealBelow(x.host, 0)
		},
	}
}

func TestFixDefTopRowNoBandDoesNotScroll(t *testing.T) {
	// SelectRange keeps the keys' margin (not a jump): not here
	for _, name := range []string{"Jump", "RevealOffset", "RevealBelow"} {
		x := newSticky(t, stickySrc())
		rv := reveals(x)[name]
		x.stays(t, name+" decl's first line", lnT, rv) // type T's line: nothing wholly above it
		x.stays(t, name+" method's first line", lnM, rv)
		x.stays(t, name+" blank between decls", lnT-1, rv)
		x.stays(t, name+" imports", 2, rv)
	}
}

func TestFixDefTopRowUnderBandScrolls(t *testing.T) {
	x := newSticky(t, stickySrc())
	for _, line := range []int{lnF + 1, lnT + 5, lnM + 20} {
		x.top(line, 0)
		if !x.ed.band.ok {
			t.Fatalf("setup: no band with line %d on top", line)
		}
		before := x.ed.ScrollY()
		off := x.ed.text.LineStart(line)
		x.ed.Jump(x.host, off, off)
		x.frame()
		if x.ed.ScrollY() == before {
			t.Fatalf("a jump onto the covered row %d did not scroll", line)
		}
		x.landed(off)
	}
}

func TestFixDefTopRowOtherFilesAndShortPanes(t *testing.T) {
	x := newSticky(t, stickySrc())
	x.doc.Path = "p.txt"
	x.frame()
	x.stays(t, "Jump in a .txt", lnF+12, func(off int) { x.ed.Jump(x.host, off, off) })

	y := newSticky(t, stickySrc())
	hgt := float32(statusH + 2*21) // two rows: no band, nothing reserved
	rev3FrameH(y, hgt)
	y.ed.setScrollU(y.ed.heights().RowTop(lnF+12, 0))
	rev3FrameH(y, hgt)
	before := y.ed.ScrollY()
	off := y.ed.text.LineStart(lnF + 12)
	y.ed.Jump(y.host, off, off)
	rev3FrameH(y, hgt)
	if y.ed.ScrollY() != before {
		t.Fatalf("a two-row pane scrolled for a jump onto its top row")
	}
}

// A big file whose parse has not landed: a band may come, so the top row
// stays reserved; once the parse lands, the target is not under the band.
func TestFixDefTopRowParsePending(t *testing.T) {
	x, settle := rev2Async(t)
	x.setSel(0, selection.Caret(0)) // the parse is per revision: an edit makes a new one pending
	x.ed.ReplaceText(0, 0, "// x\n")
	off := x.ed.text.LineStart(lnF + 13) // F's body, shifted a line by the edit
	x.ed.setScrollU(x.ed.heights().RowTop(lnF+13, 0))
	if x.ed.Doc.decls.Ready(uint64(x.ed.rev)) {
		t.Skip("parse landed before the check")
	}
	x.ed.Jump(x.host, off, off)
	settle()
	if top, under := x.caretUnderBand(); under {
		t.Fatalf("after the parse landed the target is under the band (row at %v)", top)
	}
}
