package view

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
)

// A new code size at run time (R47(4): sizes are theme roles a host
// changes as it likes) lays every line out again, and the line the person
// is on stays put: the caret's line is still under the pointer, and the
// caret has not moved. On the cell surface a cell is 8 x 21 px; at 28 px a
// row is two cells tall and a character two wide.
func TestCodeSizeSwitchKeepsCaretLineUnderPointer(t *testing.T) {
	var b strings.Builder
	for i := range 300 {
		fmt.Fprintf(&b, "line %03d of the file\n", i)
	}
	doc := NewDocument(b.String(), buffer.Options{})
	t.Cleanup(doc.Close)
	ed := NewEditor(doc, port.FontSpec{Family: "Go Mono", Weight: 400, Size: 14})
	ed.NoStats, ed.NoStatus = true, true
	sf := textsurface.New(ed, textsurface.Options{Cols: 50, Rows: 20})
	now := time.Unix(1000, 0)
	frame := func() { now = now.Add(time.Second); sf.Frame(now) }
	frame()
	sf.Send(port.ScrollEvent{Delta: port.Point{Y: 40 * 21}, Pos: sf.CellCenter(5, 20), Precise: true})
	frame()
	ptr := sf.CellCenter(8, 20) // the 9th row: line 48
	sf.Send(port.PointerEvent{Kind: port.PointerPress, Pos: ptr, Clicks: 1},
		port.PointerEvent{Kind: port.PointerRelease, Pos: ptr},
		port.PointerEvent{Kind: port.PointerMove, Pos: ptr})
	frame()
	head := ed.Selections().Main().Head
	line := ed.pt(head).Line
	if line != 48 {
		t.Fatalf("set-up: the click put the caret on line %d, want 48", line)
	}
	under := func() int {
		off, _ := ed.hit(ptr)
		return ed.pt(off).Line
	}
	for _, size := range []float32{28, 10, 20, 14} {
		th := ed.Theme
		th.Code.Size = size
		ed.SetTheme(th)
		frame()
		if got := ed.Selections().Main().Head; got != head {
			t.Fatalf("size %v: the caret moved from %d to %d", size, head, got)
		}
		if got := under(); got != line {
			t.Errorf("size %v: line %d is under the pointer, want the caret's line %d (row height %v)", size, got, line, ed.lineH)
		}
		if y := ed.rowTop(line, 0); y < 0 || y+ed.lineH > ed.viewH() {
			t.Errorf("size %v: the caret's line is out of view at y %v", size, y)
		}
	}

	// The pointer away from the view: the caret's row keeps its top.
	sf.Send(port.PointerEvent{Kind: port.PointerLeave})
	frame()
	top := ed.rowTop(line, 0)
	th := ed.Theme
	th.Code.Size = 28
	ed.SetTheme(th)
	frame()
	if got := ed.rowTop(line, 0); got != top {
		t.Errorf("no pointer: the caret's row moved from y %v to %v", top, got)
	}

	// The caret out of view: the top row stays, as for any relayout.
	sf.Send(port.ScrollEvent{Delta: port.Point{Y: 100 * 42}, Pos: sf.CellCenter(5, 20), Precise: true})
	frame()
	first := ed.anchorLine()
	th.Code.Size = 14
	ed.SetTheme(th)
	frame()
	if got := ed.anchorLine(); got != first {
		t.Errorf("caret out of view: the top line moved from %d to %d", first, got)
	}
}
