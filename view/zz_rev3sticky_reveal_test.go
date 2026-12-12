package view

import (
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// rev3FrameH paints the harness's editor in a pane h px tall.
func rev3FrameH(x *harness, h float32) {
	x.ed.Frame(x.host, port.FrameInfo{Now: time.Now(), Size: port.Point{X: testW, Y: h}, Scale: 2}, &recCanvas{}, fakeShaper{W: testCW})
}

// BIG. The jump rule (DECISIONS "One reveal rule for every jump": after a
// jump the caret is on screen). jumpSpan clips the span against the whole
// view H; jumpTo then adds the reserved row, so a selection whose rows fit
// H but not H minus a row is shown from the reserved row down and its last
// row - the head - is cut off. Here a 20-row selection in a 20-row view,
// jumped to from far away (find, definition, a hook's Jump): in p.txt the
// head's row is at 399..420 of 420; in p.go at 420..441, wholly off screen.
func TestRev3StickyJumpTallSelectionHeadOffScreen(t *testing.T) {
	for _, path := range []string{"p.txt", "p.go"} {
		x := newSticky(t, stickySrc())
		x.doc.Path = path
		x.frame()
		x.top(lnM, 0)
		a, b := x.ed.text.LineStart(lnF+10), x.ed.text.LineEnd(lnF+29) // 20 lines, 20 rows
		x.ed.Jump(x.host, a, b)
		x.frame()
		top, bot, H, ok := x.ed.RowInView(b)
		if !ok || top < x.ed.bandBottom()-0.5 || bot > H+0.5 {
			t.Fatalf("%s: after the jump the caret's row is at %v..%v of %v (band to %v): not on screen", path, top, bot, H, x.ed.bandBottom())
		}
	}
}

// SMALL. A pane under two rows tall (a split dragged small): the reserve is
// the only row, so a key's reveal puts the caret below the view or under
// the band. One row: line down leaves the caret at 21..42 of 21 (off
// screen; p.txt keeps it at 0..21); one and a half rows: cut at the foot.
// Editor (p.txt) keeps the caret's row whole where the view holds it.
func TestRev3StickyShortPaneCaretOffScreen(t *testing.T) {
	for _, rows := range []float32{1, 1.5} {
		x := newSticky(t, stickySrc())
		hgt := statusH + rows*21
		rev3FrameH(x, hgt)
		x.ed.setScrollU(x.ed.heights().RowTop(lnF+12, 0))
		rev3FrameH(x, hgt)
		x.setSel(0, selection.Caret(x.ed.text.LineStart(lnF+12)))
		x.do("cursor.lineDown")
		rev3FrameH(x, hgt)
		top, bot, H, _ := x.ed.RowInView(x.ed.sel.Main().Head)
		if bot > H+0.5 || top < 0 {
			t.Fatalf("pane %v rows: after line down the caret's row is at %v..%v of %v", rows, top, bot, H)
		}
	}
}
