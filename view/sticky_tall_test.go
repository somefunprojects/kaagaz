package view

import (
	"fmt"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// frameRows paints the editor in a pane rows rows of text tall.
func (x *harness) frameRows(rows float32) {
	x.ed.Frame(x.host, port.FrameInfo{Now: time.Now(), Size: port.Point{X: testW, Y: statusH + rows*21}, Scale: 2}, &recCanvas{}, fakeShaper{W: testCW})
}

// aimable fails unless the caret's row is wholly in view, below the band,
// and a comment key aimed at it now would act (SeenAsIs): no "press again"
// loop after a landing.
func (x *harness) aimable(what string) {
	x.t.Helper()
	head := x.ed.sel.Main().Head
	top, bot, H, ok := x.ed.RowInView(head)
	if !ok || top < x.ed.bandBottom()-0.5 || bot > H+0.5 {
		x.t.Fatalf("%s: the caret's row at %v..%v of %v, the band to %v", what, top, bot, H, x.ed.bandBottom())
	}
	if !x.ed.SeenAsIs(head, head, false) {
		x.t.Fatalf("%s: a comment key on the caret's line would refuse", what)
	}
}

// Selections of the view's height less one row, the view's height and one
// row more, jumped to from far away (Jump: find next, definition, a hook),
// in a Go and a text file: the caret ends on screen and aimable.
func TestStickyTallJumps(t *testing.T) {
	for _, path := range []string{"p.go", "p.txt"} {
		for _, n := range []int{19, 20, 21} { // the view is 20 rows
			for _, back := range []bool{false, true} { // head at the end, or at the start
				t.Run(fmt.Sprint(path, n, back), func(t *testing.T) {
					x := newSticky(t, stickySrc())
					x.doc.Path = path
					x.frame()
					x.top(lnM, 0)
					a, b := x.ed.text.LineStart(lnF+5), x.ed.text.LineEnd(lnF+4+n)
					if back {
						a, b = b, a
					}
					x.ed.Jump(x.host, a, b)
					x.frame()
					x.frame()
					x.aimable("Jump")
				})
			}
		}
	}
}

// find's RevealOffset, RevealBox and a key, in panes of one to four rows:
// the caret's row whole in view (no reserve under three rows) and aimable.
func TestStickyShortPanes(t *testing.T) {
	for _, path := range []string{"p.go", "p.txt"} {
		for _, rows := range []float32{1, 1.5, 2, 3, 4} {
			t.Run(fmt.Sprint(path, rows), func(t *testing.T) {
				x := newSticky(t, stickySrc())
				x.doc.Path = path
				x.frameRows(rows)
				x.ed.setScrollU(x.ed.heights().RowTop(lnF+12, 0))
				x.frameRows(rows)
				if rows < minRows && x.ed.band.ok {
					t.Fatalf("a band in a pane of %v rows", rows)
				}
				x.setSel(0, selection.Caret(x.ed.text.LineStart(lnF+12)))
				x.do("cursor.lineDown")
				x.frameRows(rows)
				x.aimable("line down")
				off := x.ed.text.LineStart(lnF + 30)
				x.ed.Jump(x.host, off, off)
				x.frameRows(rows)
				x.aimable("Jump")
				x.ed.RevealOffset(x.host, x.ed.text.LineStart(lnT+5))
				x.frameRows(rows)
				if top, bot, H, _ := x.ed.RowInView(x.ed.text.LineStart(lnT + 5)); top < x.ed.bandBottom()-0.5 || bot > H+0.5 {
					t.Fatalf("RevealOffset: the row at %v..%v of %v, band to %v", top, bot, H, x.ed.bandBottom())
				}
			})
		}
	}
}

// RevealBox of a box around the view's height, in a Go file: the box's
// line stays in view below the band.
func TestStickyTallBoxes(t *testing.T) {
	for _, h := range []float32{18 * 21, 19 * 21, 20 * 21} {
		x := newSticky(t, stickySrc())
		const line = lnF + 20
		setBoxes(x, nil, testBox{"c", line, h})
		x.frame()
		x.top(line+3, 0)
		x.ed.RevealBox("c")
		x.frame()
		x.frame()
		if top := x.ed.lineTop(line); top < x.ed.bandBottom()-0.5 || top+x.ed.lineH > x.ed.viewH()+0.5 {
			t.Fatalf("box %v px: its line at %v, band to %v", h, top, x.ed.bandBottom())
		}
	}
}
