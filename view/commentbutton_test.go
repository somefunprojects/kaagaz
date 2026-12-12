package view

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/decor"
)

// The comment button's geometry and frames (R47.7), on the cell surface:
// a cell is 8 x 21 px, the row height. The gutter (Piyush, 2026-11-21):
// the comment cell x in [0, 21) (a row's height, square), the number
// [21, 45), the marker column to 56, the text from 56 (column 7). The
// button's target is the whole comment cell of its line; on a line with a
// mark the mark keeps [0, 10.5) and the button [10.5, 21).

type btnRig struct {
	t    *testing.T
	ed   *Editor
	sf   *textsurface.Surface
	now  time.Time
	got  []string // what OnComment was asked for, "from-to"
	mark bool
}

func newBtnRig(t *testing.T, text string, withMark bool) *btnRig {
	t.Helper()
	doc := NewDocument(text, buffer.Options{})
	t.Cleanup(doc.Close)
	ed := NewEditor(doc, port.FontSpec{Family: "Go Mono", Weight: 400, Size: 14})
	ed.NoStats, ed.NoStatus = true, true
	x := &btnRig{t: t, ed: ed, now: time.Unix(1000, 0), mark: withMark}
	ed.OnComment = func(_ port.Host, tv TextView, from, to int) {
		x.got = append(x.got, fmt.Sprintf("%d-%d", from, to))
	}
	if withMark { // a comment on line 2 (index 1)
		ed.Marks = func(snap *buffer.Snapshot, from, to int) []decor.Mark {
			ls := snap.Text().LineStart(1)
			return []decor.Mark{{From: ls, To: ls + 1, Shape: decor.MarkDiamond, Color: ed.Theme.NeedsYou, ID: "c1"}}
		}
	}
	x.sf = textsurface.New(ed, textsurface.Options{Cols: 30, Rows: 6})
	x.frame()
	return x
}

func (x *btnRig) frame() {
	x.now = x.now.Add(20 * time.Second) // past the blink: a caret asks for no frames
	x.sf.Frame(x.now)
}

// at is a point in cell (row, col): a quarter into it, as the rig's.
func at(row int, col float32) port.Point {
	return port.Point{X: (col + 0.25) * 8, Y: (float32(row) + 0.5) * 21}
}

func (x *btnRig) send(k port.PointerKind, p port.Point, d time.Duration) {
	x.sf.Send(port.PointerEvent{Kind: k, Pos: p, Clicks: 1, Time: d})
}

func (x *btnRig) button() string {
	l, _, sel, ok := x.ed.CommentButton()
	switch {
	case !ok:
		return "none"
	case sel:
		return fmt.Sprintf("%d sel", l)
	}
	return fmt.Sprint(l)
}

func TestCommentButtonHitGeometry(t *testing.T) {
	x := newBtnRig(t, "one\ntwo\nthree\nfour\n", true)
	x.send(port.PointerMove, at(1, 20), 0) // over the text of line 2 (index 1)
	x.frame()
	if b := x.button(); b != "1" {
		t.Fatalf("button = %s, want 1", b)
	}
	cases := []struct {
		p      port.Point
		btn    bool
		mark   bool
		what   string
		btnRow int
	}{
		{port.Point{X: 10.5, Y: 30}, true, false, "left edge of the button's half of the cell", 1},
		{port.Point{X: 20.9, Y: 30}, true, false, "right edge of the comment cell", 1},
		{port.Point{X: 10.4, Y: 30}, false, true, "just left of it: the mark's half", 1},
		{port.Point{X: 0, Y: 30}, false, true, "the cell's left edge: the mark's", 1},
		{port.Point{X: 21, Y: 30}, false, false, "the number", 1},
		{port.Point{X: 50, Y: 30}, false, false, "the marker column", 1},
		{port.Point{X: 15, Y: 21 + 20.9}, true, false, "the line's last px", 1},
		{port.Point{X: 15, Y: 42}, false, false, "the next line: no button there", 1},
		{port.Point{X: 15, Y: 20.9}, false, false, "the line above", 1},
	}
	for _, c := range cases {
		_, btn := x.ed.CommentButtonAt(c.p)
		_, mark := x.ed.MarkAt(c.p)
		if btn != c.btn || mark != c.mark {
			t.Errorf("%s %v: button %v mark %v, want %v %v", c.what, c.p, btn, mark, c.btn, c.mark)
		}
	}
	// the point the button reports is on it
	_, p, _, _ := x.ed.CommentButton()
	if _, ok := x.ed.CommentButtonAt(p); !ok {
		t.Errorf("CommentButton's point %v is not on it", p)
	}
	// below the last line, and off the view: no line, no button
	x.send(port.PointerMove, at(5, 20), 0)
	x.frame()
	if b := x.button(); b != "none" {
		t.Errorf("below the text: button = %s, want none", b)
	}
}

func TestCommentButtonNoPaneNoButton(t *testing.T) {
	x := newBtnRig(t, "one\ntwo\n", true)
	x.ed.OnComment = nil
	x.send(port.PointerMove, at(1, 20), 0)
	x.frame()
	if b := x.button(); b != "none" {
		t.Errorf("button = %s without OnComment", b)
	}
	if _, ok := x.ed.MarkAt(port.Point{X: 18, Y: 30}); !ok {
		t.Errorf("without a button the mark keeps the whole comment cell")
	}
}

// A still pointer asks for no frame; one moving along its line neither;
// one moving to another line asks for one, which changes only the gutter
// cells of the two lines.
func TestCommentButtonFramesOnlyOnChange(t *testing.T) {
	x := newBtnRig(t, "one\ntwo\nthree\nfour\n", false)
	x.send(port.PointerMove, at(1, 20), 0)
	if !x.sf.Dirty() {
		t.Fatal("the first hover asked for no frame")
	}
	x.frame()
	before := snapshotCells(x.sf.Grid())
	for _, p := range []port.Point{at(1, 20), at(1, 20), at(1, 9), {X: 30, Y: 22}} {
		x.send(port.PointerMove, p, 0)
		if x.sf.Dirty() {
			t.Fatalf("a move to %v on the same line asked for a frame", p)
		}
	}
	x.send(port.PointerMove, at(2, 20), 0)
	if !x.sf.Dirty() {
		t.Fatal("a move to the next line asked for no frame")
	}
	x.frame()
	after := snapshotCells(x.sf.Grid())
	for i := range before {
		if !reflect.DeepEqual(before[i], after[i]) {
			r, c := i/30, i%30
			if c >= 3 || (r != 1 && r != 2) { // the comment cell: columns 0-2
				t.Errorf("cell %d:%d changed: %+v -> %+v", r, c, before[i], after[i])
			}
		}
	}
	// onto the button itself: it turns hot, one frame
	x.send(port.PointerMove, port.Point{X: 10, Y: 50}, 0)
	if !x.sf.Dirty() {
		t.Error("onto the button: no frame")
	}
	x.frame()
	x.send(port.PointerLeave, port.Point{}, 0)
	if !x.sf.Dirty() {
		t.Error("the pointer left: no frame")
	}
	x.frame()
	if b := x.button(); b != "none" {
		t.Errorf("after leaving: button = %s", b)
	}
}

func snapshotCells(g *textsurface.Grid) []textsurface.Cell {
	return append([]textsurface.Cell(nil), g.Cells...)
}

func TestCommentButtonClickAndDrag(t *testing.T) {
	x := newBtnRig(t, "one\ntwo\nthree\nfour\n", false)
	x.send(port.PointerMove, at(1, 20), 0)
	x.frame()
	_, p, _, _ := x.ed.CommentButton()
	x.send(port.PointerPress, p, 0)
	x.send(port.PointerRelease, p, 0)
	if len(x.got) != 1 || x.got[0] != "4-7" {
		t.Fatalf("click: %v, want [4-7] (line 2)", x.got)
	}
	// drag from line 2 down to line 4: in the middle the column is tinted
	// on lines 2..4
	x.frame()
	_, p, _, _ = x.ed.CommentButton()
	x.send(port.PointerPress, p, 0)
	x.send(port.PointerDrag, at(3, 20), 0) // the pointer may wander onto the text
	x.frame()
	g := x.sf.Grid()
	sel := x.ed.Theme.Tints.Selection
	for r := 0; r < 5; r++ {
		in := r >= 1 && r <= 3
		if got := g.At(r, 1).BG == sel; got != in {
			t.Errorf("mid-drag, row %d column 1 tinted %v, want %v", r, got, in)
		}
	}
	if a := x.ed.Selections().Main(); !a.Empty() {
		t.Errorf("a drag from the button selected %v", a)
	}
	x.send(port.PointerRelease, at(3, 20), 0)
	if len(x.got) != 2 || x.got[1] != "4-18" {
		t.Fatalf("drag 2..4: %v, want 4-18", x.got)
	}
	// up: from line 3 to line 1
	x.send(port.PointerMove, at(2, 20), 0)
	x.frame()
	_, p, _, _ = x.ed.CommentButton()
	x.send(port.PointerPress, p, 0)
	x.send(port.PointerDrag, at(-3, 2), 0) // above the view: the first line
	x.send(port.PointerRelease, at(-3, 2), 0)
	if len(x.got) != 3 || x.got[2] != "0-13" {
		t.Fatalf("drag 3..1: %v, want 0-13", x.got)
	}
}

func TestCommentButtonAtSelection(t *testing.T) {
	x := newBtnRig(t, "one\ntwo\nthree\nfour\n", false)
	// a triple click selects line 2 with its terminator: the head is at
	// the start of line 3, the button stays on line 2
	x.sf.Send(port.PointerEvent{Kind: port.PointerPress, Pos: at(1, 8), Clicks: 3}, port.PointerEvent{Kind: port.PointerRelease, Pos: at(1, 8)})
	x.send(port.PointerMove, at(3, 20), 0) // the pointer elsewhere
	x.frame()
	if b := x.button(); b != "1 sel" {
		t.Fatalf("button = %s, want 1 sel", b)
	}
	_, p, _, _ := x.ed.CommentButton()
	x.send(port.PointerPress, p, 0)
	x.send(port.PointerDrag, at(3, 2), 0) // a drag does not change what a selection's button names
	x.send(port.PointerRelease, at(3, 2), 0)
	if len(x.got) != 1 || x.got[0] != "4-8" {
		t.Fatalf("got %v, want [4-8] (the selection)", x.got)
	}
}

// No hover (a touch screen): a tap on a line's gutter shows the button, a
// tap on it then comments; a long press on the text shows it too.
func TestCommentButtonWithoutHover(t *testing.T) {
	x := newBtnRig(t, "one\ntwo\nthree\nfour\n", false)
	x.send(port.PointerPress, at(2, 1), time.Second) // the comment cell, nothing shown: shows it only
	x.send(port.PointerRelease, at(2, 1), time.Second)
	x.frame()
	if b := x.button(); b != "2" || len(x.got) != 0 {
		t.Fatalf("first tap: button %s, comments %v; want 2 and none", b, x.got)
	}
	x.send(port.PointerPress, at(2, 1), 2*time.Second)
	x.send(port.PointerRelease, at(2, 1), 2*time.Second)
	if len(x.got) != 1 || x.got[0] != "8-13" {
		t.Fatalf("second tap: %v, want [8-13]", x.got)
	}
	// a tap on the number shows it and puts the caret on the line, as a
	// press on the number always did
	mc := port.Point{X: 30, Y: 3*21 + 10}
	x.send(port.PointerPress, mc, 3*time.Second)
	x.send(port.PointerRelease, mc, 3*time.Second)
	x.frame()
	if b := x.button(); b != "3" {
		t.Errorf("tap on the number: button %s, want 3", b)
	}
	if c := x.ed.Selections().Main(); c.Head != 14 {
		t.Errorf("tap on the number: caret %d, want 14", c.Head)
	}
	// a short press on text: no change; a long one: the button on its line
	x.send(port.PointerPress, at(0, 8), 4*time.Second)
	x.send(port.PointerRelease, at(0, 8), 4*time.Second+100*time.Millisecond)
	x.frame()
	if b := x.button(); b != "3" {
		t.Errorf("short press: button %s, want 3 still", b)
	}
	x.send(port.PointerPress, at(1, 8), 5*time.Second)
	x.send(port.PointerRelease, at(1, 8), 5*time.Second+600*time.Millisecond)
	x.frame()
	if b := x.button(); b != "1" {
		t.Errorf("long press on line 2: button %s, want 1", b)
	}
}

// A drag from the button held below the view scrolls it, as a selection
// drag does, and the range follows the line now at the edge.
func TestCommentButtonDragAutoscrolls(t *testing.T) {
	var sb strings.Builder
	for i := 1; i <= 40; i++ {
		fmt.Fprintf(&sb, "line %d\n", i)
	}
	text := sb.String()
	x := newBtnRig(t, text, false)
	x.send(port.PointerMove, at(1, 20), 0)
	x.frame()
	_, p, _, _ := x.ed.CommentButton()
	below := port.Point{X: p.X, Y: 6*21 + 30}
	x.send(port.PointerPress, p, 0)
	x.send(port.PointerDrag, below, 0)
	x.frame()
	top := x.ed.TopLine()
	for range 20 {
		x.now = x.now.Add(100 * time.Millisecond)
		x.sf.Frame(x.now)
	}
	if x.ed.TopLine() <= top {
		t.Fatalf("held below the view: top line %d -> %d, want it to scroll", top, x.ed.TopLine())
	}
	// the line at the bottom edge: the sixth row from the top, or the
	// seventh when scrolling left the top row partly in view
	top = x.ed.TopLine()
	x.send(port.PointerRelease, below, 0)
	var ok []string
	for _, last := range []int{top + 6, top + 7} { // 1-based
		end := fmt.Sprintf("line %d", last)
		ok = append(ok, fmt.Sprintf("7-%d", strings.Index(text, end+"\n")+len(end)))
	}
	if len(x.got) != 1 || (x.got[0] != ok[0] && x.got[0] != ok[1]) {
		t.Errorf("range %v, want one of %v (line 2 to the line at the bottom edge)", x.got, ok)
	}
}
