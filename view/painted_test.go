package view

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
)

// A header row that wraps says all of what its cells say, on as many rows
// as that takes at the view's width; one that does not is one row and
// reports that it is cut (PaintedItems).
func TestListHeadWrapsOrSaysItIsCut(t *testing.T) {
	long := strings.Repeat("mode=0→100644 content=1(text) ", 8)
	cut := headItem(1, HeadNotice, HeadCell{Text: long})
	wrap := headItem(2, HeadNotice, HeadCell{Text: long})
	wrap.Head.Wrap = true
	short := headItem(3, HeadItem, HeadCell{Role: CellMark, Action: "mark"}, HeadCell{Role: CellPlace, Text: "func A"})
	short.Head.Wrap = true
	x := newListHarness(t, cut, wrap, short)
	c := x.frame()
	got := map[ItemID]PaintedItem{}
	for _, p := range x.l.PaintedItems() {
		got[p.ID] = p
	}
	if p := got[1]; !p.Head || p.Rows != 1 || !p.Cut {
		t.Fatalf("the row that does not wrap: %+v, want one row, cut", p)
	}
	p := got[2]
	if p.Rows < 2 || p.Cut || p.R0 != 0 || p.R1 != p.Rows-1 {
		t.Fatalf("the row that wraps: %+v, want several rows, all whole, none cut", p)
	}
	if p := got[3]; p.Rows != 1 || p.Cut {
		t.Fatalf("a short row that may wrap: %+v, want one row", p)
	}
	// every byte of the wrapped row's text was drawn, in order, each piece
	// inside the view
	var drawn strings.Builder
	for _, g := range c.glyphs {
		if g.text != long && strings.Contains(long, g.text) {
			drawn.WriteString(g.text)
			if w := float32(len([]rune(g.text))) * 8; g.origin.X+w > x.W {
				t.Fatalf("a piece of the wrapped row runs past the view: %q at x %v", g.text, g.origin.X)
			}
		}
	}
	if drawn.String() != long {
		t.Fatalf("the wrapped row did not draw its text, all of it and once:\n%q", drawn.String())
	}
	// the row under it starts below its last row
	r2, _ := x.l.ItemRect(2)
	r3, _ := x.l.ItemRect(3)
	if r3.Min.Y < r2.Max.Y-0.5 {
		t.Fatalf("the wrapped row %v does not make room: the next is at %v", r2, r3)
	}
}

// A frame reports the rows it painted whole: a line cut by the bottom of
// the view is not one of them. (R115: the removed rows are no longer
// recorded.)
func TestPaintedRowsAreTheRowsWhollyInView(t *testing.T) {
	doc := NewDocument(lines(60, "word"), buffer.Options{})
	it, _ := excerptOf(t, 5, doc, offOfLine(doc, 10), offOfLine(doc, 40), "removed one", "removed two")
	x := newListHarness(t, headItem(1, HeadItem, HeadCell{Role: CellPlace, Text: "func A"}), it)
	x.H = 10.5 * x.l.Theme.RowHeight(x.l.Font) // the last row in view is cut
	x.frame()
	snap, lines := x.l.EditorOf(5).PaintedRows()
	if snap == nil {
		t.Fatal("the frame reports nothing of the text item")
	}
	wholeLines, cutLines, last := 0, 0, -1
	for _, l := range lines {
		if l.R0 <= l.R1 {
			wholeLines++
			last = l.Line
		} else {
			cutLines++
		}
	}
	if wholeLines == 0 || cutLines > 1 {
		t.Fatalf("%d lines whole, %d cut; want some whole and at most the one at the bottom edge cut: %+v", wholeLines, cutLines, lines)
	}
	if rows := wholeLines + cutLines + 2; rows > 11 { // and the two removed rows
		t.Fatalf("%d rows reported in a view of ten and a half", rows)
	}
	if last >= 30 {
		t.Fatalf("line %d is reported painted in a view of ten rows", last+1)
	}
}

// A frame records, of a wrapped line, the bytes its whole rows show side to
// side (PaintedLine.SeenFrom, SeenTo, the R93 record): what of the line was
// painted, whatever the width made of its rows. (R115 restated: this was
// PaintedLine.From, To, the review's record.)
func TestPaintedLineSaysWhichBytesItsWholeRowsHold(t *testing.T) {
	var ws []string
	for i := 0; i < 60; i++ {
		ws = append(ws, "word"+string(rune('a'+i%26)))
	}
	long := strings.Join(ws, " ")
	doc := NewDocument("first\n"+long+"\nlast\n", buffer.Options{})
	it, _ := excerptOf(t, 5, doc, 0, len("first\n"+long+"\nlast"))
	x := newListHarness(t, it)
	x.l.EditorOf(5).Wrap = true
	of := func() (PaintedLine, *recCanvas) {
		t.Helper()
		c := x.frame()
		if ed := x.l.EditorOf(5); ed != nil {
			_, lines := ed.PaintedRows()
			for _, l := range lines {
				if l.Line == 1 {
					return l, c
				}
			}
		}
		return PaintedLine{R0: 1}, c
	}
	// all of it in view: every byte
	x.W, x.H = 320, 400
	all, _ := of()
	if all.Rows < 2 || all.R0 != 0 || all.R1 != all.Rows-1 || all.SeenFrom != 0 || all.SeenTo != len(long) || len(all.SeenMore) != 0 {
		t.Fatalf("the line whole in view: %+v, want bytes 0..%d on several rows", all, len(long))
	}
	// the view grows until the line's first row is whole: the bytes are
	// that row's, and the next row starts where they end
	var narrow PaintedLine
	var c *recCanvas
	for x.H = 8; ; x.H++ {
		if narrow, c = of(); narrow.R0 == 0 && narrow.R1 >= 0 {
			break
		}
		if x.H > 200 {
			t.Fatal("the line's first row never came into view")
		}
	}
	if narrow.R1 != 0 || narrow.SeenFrom != 0 || narrow.SeenTo <= 0 || narrow.SeenTo >= len(long) {
		t.Fatalf("the first row alone: %+v", narrow)
	}
	row0 := strings.TrimRight(long[:narrow.SeenTo], " ")
	drew := false
	for _, g := range c.glyphs {
		drew = drew || strings.HasPrefix(long, g.text) && len(g.text) > 5 && g.from == 0 && g.to >= len(row0) && g.to <= narrow.SeenTo
	}
	if !drew {
		t.Fatalf("bytes 0..%d (%q) are not what the frame drew on the first row", narrow.SeenTo, row0)
	}
	// wider: the first row holds more
	x.W = 480
	wide, _ := of()
	if wide.R0 != 0 || wide.SeenFrom != 0 || wide.SeenTo <= narrow.SeenTo {
		t.Fatalf("wider, the first row: %+v; narrow it held bytes 0..%d", wide, narrow.SeenTo)
	}
}
