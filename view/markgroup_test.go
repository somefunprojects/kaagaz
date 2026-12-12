package view

import (
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/decor"
)

// A line shows one mark for all the comments that begin on it, with their
// count; a range of more than one line has a thin bar down the comment
// cells of its lines (Piyush, 2026-11-21: a range and a comment on its
// first line drew two dots over each other, and neither could be reached).
//
// The rig is btnRig's: rows 21 px high, cells 8 px wide, line i in row i.
// The marks' colours are not opaque, so that the cell surface keeps the
// bars under them (an opaque fill there would wipe what is under it); the
// dot shape fills no background.

const (
	colR = port.Color(0x1100fefe) // the range of lines 1-3
	colC = port.Color(0x2200fefe) // the comment on line 1
	colB = port.Color(0x3300fefe) // the range of lines 2-4
)

func markRig(t *testing.T, marks func(t textLines) []decor.Mark) *btnRig {
	t.Helper()
	x := newBtnRig(t, "l0\nl1\nl2\nl3\nl4\nl5\n", false)
	x.ed.Marks = func(snap *buffer.Snapshot, from, to int) []decor.Mark {
		return marks(snap.Text())
	}
	x.sf = textsurface.New(x.ed, textsurface.Options{Cols: 30, Rows: 7})
	x.frame()
	return x
}

type textLines interface{ LineStart(int) int }

func rangeMark(t textLines, first, last int, col port.Color, id string) decor.Mark {
	return decor.Mark{From: t.LineStart(first), To: t.LineStart(last + 1), Shape: decor.MarkDot, Color: col, ID: id}
}

func lineMark(t textLines, line int, col port.Color, id string) decor.Mark {
	return decor.Mark{From: t.LineStart(line), To: t.LineStart(line) + 2, Shape: decor.MarkDot, Color: col, ID: id}
}

// barRows is the rows whose comment cell has a bar of colour col.
func barRows(x *btnRig, col port.Color) []int {
	var rows []int
	g := x.sf.Grid()
	for r := 0; r < g.Rows; r++ {
		for c := 0; c < 3; c++ { // the comment cell, [0, 21)
			if slices.ContainsFunc(g.At(r, c).Marks, func(m textsurface.Mark) bool {
				return m.Kind == textsurface.MarkBar && m.Color == col
			}) {
				rows = append(rows, r)
				break
			}
		}
	}
	return rows
}

func press(x *btnRig, p port.Point) (string, []string) {
	id, ok := x.ed.MarkAt(p)
	if !ok {
		return "", nil
	}
	return id, x.ed.MarkGroup(id)
}

func TestMarkOneForALineWithCount(t *testing.T) {
	x := markRig(t, func(t textLines) []decor.Mark {
		return []decor.Mark{rangeMark(t, 1, 3, colR, "range"), lineMark(t, 1, colC, "line")}
	})
	if n := len(x.ed.drawn); n != 1 {
		t.Fatalf("%d marks drawn, want one for line 1", n)
	}
	// the count stands in the comment cell, [0, 21): cells 0-2 (the line
	// number "2" is right-aligned to 45, in cell 5)
	if row := x.sf.Grid().RowText(1); len(row) < 6 || !strings.Contains(row[:3], "2") || row[5] != '2' {
		t.Errorf("row 1 %q: no count 2 in the comment cell", row)
	}
	// every point of the cell is the mark, and the mark is both comments,
	// in the order given (the order they were made)
	w := x.ed.commentW()
	for _, px := range []float32{0, 1, w / 2, w - 0.1} {
		p := port.Point{X: px, Y: 21 + 10}
		id, group := press(x, p)
		if id != "range" || !slices.Equal(group, []string{"range", "line"}) {
			t.Errorf("press at %v: %q %v, want range [range line]", p, id, group)
		}
	}
	if g := x.ed.MarkGroup("line"); !slices.Equal(g, []string{"range", "line"}) {
		t.Errorf("MarkGroup(line) = %v", g)
	}
	pr, ok1 := x.ed.MarkPoint("range")
	pl, ok2 := x.ed.MarkPoint("line")
	if !ok1 || !ok2 || pr != pl {
		t.Errorf("MarkPoint: %v %v, %v %v: want both on the one mark", pr, ok1, pl, ok2)
	}
	// a line with one comment shows no count
	if row := x.sf.Grid().RowText(2); len(row) > 3 && strings.TrimSpace(row[:3]) != "" {
		t.Errorf("row 2 %q has text in the comment cell", row)
	}
}

func TestMarkRangeBarOnItsLinesOnly(t *testing.T) {
	x := markRig(t, func(t textLines) []decor.Mark {
		return []decor.Mark{rangeMark(t, 1, 3, colR, "range"), lineMark(t, 1, colC, "line"), lineMark(t, 5, colB, "five")}
	})
	if got := barRows(x, colR); !slices.Equal(got, []int{1, 2, 3}) {
		t.Errorf("the range's bar is on rows %v, want [1 2 3]", got)
	}
	// a comment on one line has no bar, nor has one that ends with the
	// line break of its line
	if got := barRows(x, colC); len(got) != 0 {
		t.Errorf("a one-line comment has a bar on rows %v", got)
	}
	if got := barRows(x, colB); len(got) != 0 {
		t.Errorf("a one-line comment has a bar on rows %v", got)
	}
}

// A range whose mark is above the view (the pane gives it all the same)
// still has its bar on its lines in view, and draws no mark.
func TestMarkRangeBarFromAbove(t *testing.T) {
	x := newBtnRig(t, "l0\nl1\nl2\nl3\nl4\nl5\nl6\nl7\nl8\nl9\nl10\nl11\nl12\n", false)
	x.ed.Marks = func(snap *buffer.Snapshot, from, to int) []decor.Mark {
		return []decor.Mark{rangeMark(snap.Text(), 1, 3, colR, "range")}
	}
	x.sf = textsurface.New(x.ed, textsurface.Options{Cols: 30, Rows: 7})
	x.frame()
	x.sf.Send(port.ScrollEvent{Delta: port.Point{Y: 2 * x.ed.lineH}})
	x.frame()
	if got := x.ed.ScrollY(); got != 2*float64(x.ed.lineH) {
		t.Fatalf("scrolled to %v", got)
	}
	if len(x.ed.drawn) != 0 {
		t.Errorf("%d marks drawn: the range's mark line is above the view", len(x.ed.drawn))
	}
	if got := barRows(x, colR); !slices.Equal(got, []int{0, 1}) {
		t.Errorf("bar on rows %v, want [0 1] (lines 2 and 3)", got)
	}
}

// Two overlapping ranges: each has its own bar, side by side where they
// overlap, and its own mark; each mark reaches its own comment.
func TestMarkOverlappingRanges(t *testing.T) {
	x := markRig(t, func(t textLines) []decor.Mark {
		return []decor.Mark{rangeMark(t, 1, 3, colR, "a"), rangeMark(t, 2, 4, colB, "b")}
	})
	if got := barRows(x, colR); !slices.Equal(got, []int{1, 2, 3}) {
		t.Errorf("a's bar on rows %v, want [1 2 3]", got)
	}
	if got := barRows(x, colB); !slices.Equal(got, []int{2, 3, 4}) {
		t.Errorf("b's bar on rows %v, want [2 3 4]", got)
	}
	if x.ed.lanes[0] == x.ed.lanes[1] {
		t.Errorf("both ranges in lane %d: they would draw one bar", x.ed.lanes[0])
	}
	for _, c := range []struct {
		row int
		id  string
	}{{1, "a"}, {2, "b"}} {
		id, group := press(x, port.Point{X: x.ed.commentW() / 2, Y: float32(c.row)*21 + 10})
		if id != c.id || !slices.Equal(group, []string{c.id}) {
			t.Errorf("press on row %d: %q %v, want %s alone", c.row, id, group, c.id)
		}
	}
	// a third range overlapping both shares a lane, and is still reached
	// through its own mark
	y := markRig(t, func(t textLines) []decor.Mark {
		return []decor.Mark{rangeMark(t, 1, 3, colR, "a"), rangeMark(t, 2, 4, colB, "b"), rangeMark(t, 3, 5, colC, "c")}
	})
	if got := barRows(y, colC); !slices.Equal(got, []int{3, 4, 5}) {
		t.Errorf("c's bar on rows %v, want [3 4 5]", got)
	}
	if id, _ := press(y, port.Point{X: 3, Y: 3*21 + 10}); id != "c" {
		t.Errorf("press on row 3: %q, want c", id)
	}
}
