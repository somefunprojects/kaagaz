package view

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// Promise: pressing a grid cell puts a caret at the start of the cell's text
// and flips to source; a 1-px mouse jitter before release must not sweep a
// bogus selection across unflipped/shifted source coordinates.
func TestZZNeonOneviewPressJitterSelectsSource(t *testing.T) {
	r := gridRig(t, gridSrc)
	e := r.ed
	row4, ok := painted(r, 4)
	if !ok {
		t.Fatal("premise: line 4 painted")
	}
	t4 := e.gridShown(4)
	if t4 == nil {
		t.Fatal("premise: line 4 shown as grid")
	}
	x := e.contentLeft() + t4.b.boxX[1] + 20 // inside column 2 ("Gio's ...")
	y := row4.Y + 4

	e.Event(r.host, port.PointerEvent{Kind: port.PointerPress, Pos: port.Point{X: x, Y: y}, Clicks: 1})
	// 1 px pointer jitter before release (common on real mice/trackpads).
	e.Event(r.host, port.PointerEvent{Kind: port.PointerDrag, Pos: port.Point{X: x + 1, Y: y}})
	e.Event(r.host, port.PointerEvent{Kind: port.PointerRelease, Pos: port.Point{X: x + 1, Y: y}})
	r.settle()

	m := e.sel.Main()
	if !m.Empty() {
		t.Fatalf("1-px jitter on grid press created bogus selection [%d,%d) (%q)", m.From(), m.To(), e.Text()[m.From():m.To()])
	}
}

// Promise: "the source is exactly today's prose when a caret is in the table"
// and "every edit is plain text editing as today".
//
// Because gridOff is hooked into shared offAtRowX instead of pointer hit,
// keyboard motions (cursor.lineDown, select.lineDown) entering a table from
// column 0 jump into column 2 (past "| "), corrupting line-wise selection.
func TestZZNeonOneviewKeyboardEntersGridOff(t *testing.T) {
	r := gridRig(t, gridSrc)
	e := r.ed

	// Caret at line 1 col 0 (blank line right above header "| Area | ...").
	e.setSel(0, selection.Caret(e.text.LineStart(1)))
	r.settle()
	r.runCmd("select.lineDown", Args{})
	r.settle()

	wantHead := e.text.LineStart(2) // col 0 of header line, not col 2 past "| "
	if got := e.sel.Main().Head; got != wantHead {
		t.Fatalf("select.lineDown from line 1 col 0 landed at %d (%q selected), want %d (col 0)",
			got, e.Text()[e.sel.Main().From():e.sel.Main().To()], wantHead)
	}
}

// Promise: while selecting/editing in a table's source, selecting its last line
// (select.line or triple-click) keeps the table in source with the selection shown.
//
// select.line and triple-click place Head at LineStart(last+1) (after the line's
// newline), which falls outside [LineStart(first), LineEnd(last)], causing
// gridShown to collapse the table back into a grid and hide the active selection.
func TestZZNeonOneviewSelectLastRowHidesSelection(t *testing.T) {
	r := gridRig(t, gridSrc)
	e := r.ed

	// Put caret inside the last row of the table (line 5): table is in source mode.
	e.setSel(0, selection.Caret(e.text.LineStart(5)+2))
	r.settle()
	if e.gridShown(5) != nil {
		t.Fatal("premise: caret on line 5 should show source")
	}

	// Select the whole last row (same range as triple-click or cmd-L).
	r.runCmd("select.line", Args{})
	r.settle()

	if e.gridShown(5) != nil {
		t.Fatalf("select.line on last row of table (sel=%+v) collapsed table back into grid and hid selection", e.sel.Main())
	}
}

// Promise (R84): Aim resolves a press against the frame the person saw; if an
// agent edited another row of the table (widening column 1) or opened a fence
// above (turning the table into raw code), Aim must not silently steer a click
// on column 2 into column 1 or random source text.
func TestZZNeonOneviewAimAfterPeerRowEdit(t *testing.T) {
	r := gridRig(t, gridSrc)
	e := r.ed
	row4, ok := painted(r, 4)
	if !ok {
		t.Fatal("premise: line 4 painted")
	}
	t4 := e.gridShown(4)
	if t4 == nil {
		t.Fatal("premise: line 4 shown as grid")
	}
	// Point over the left edge of column 2 ("Gio's ...").
	p := port.Point{X: e.contentLeft() + t4.b.boxX[1] + 6, Y: row4.Y + 4}

	// Agent widens column 1 in the header row (line 2), shifting column 2 right;
	// line 4's own bytes are untouched.
	at := strings.Index(gridSrc, "Area") + len("Area")
	if _, err := e.AgentReplace(at, at, "SuperWideHeaderColumnName"); err != nil {
		t.Fatal(err)
	}

	to, ok := e.Aim(p)
	if !ok {
		return // refusing the stale grid click is safe (R84)
	}
	e.Event(r.host, port.PointerEvent{Kind: port.PointerPress, Pos: to, Clicks: 1})
	e.Event(r.host, port.PointerEvent{Kind: port.PointerRelease, Pos: to})
	r.settle()

	want := e.text.LineStart(4) + strings.Index(e.line(4), "Gio")
	if got := e.sel.Main().Head; got != want {
		t.Fatalf("Aim accepted stale grid click after column 1 widened: landed at %d (%q), want %d (\"Gio\")",
			got, e.line(4)[got-e.text.LineStart(4):min(len(e.line(4)), got-e.text.LineStart(4)+10)], want)
	}
}
