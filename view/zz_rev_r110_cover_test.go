package view

// Reviewer (rev-r110): attacks on R110's promise "cmd-Z undoes on the first
// press; the view scrolls to the change and highlights what the undo
// changed (only that); redo the same". These PASS on 3cfe4a24: one-press
// replacements for skipped tests whose in-force promise went unchecked.

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

func TestZZRevR110MultiCursorUndoRedoMarksEachPlace(t *testing.T) {
	doc, ed, sf, frame := onePressView(t, "aaa\nbbb\nccc\n")
	hl := ed.Theme.Tints.UndoTarget
	ed.SelectRange(sf, 1, 1)
	ed.Exec(sf, "select.addCursorBelow", Args{})
	ed.Exec(sf, "select.addCursorBelow", Args{})
	frame()
	sf.Type("X")
	frame()
	if got := doc.Buf.Snapshot().Text().String(); got != "aXaa\nbXbb\ncXcc\n" {
		t.Fatalf("setup: %q", got)
	}
	ed.SelectRange(sf, 0, 0)
	frame()
	sf.Send(cmdZ(false))
	frame()
	if got := doc.Buf.Snapshot().Text().String(); got != "aaa\nbbb\nccc\n" {
		t.Fatalf("one press did not undo all three: %q", got)
	}
	g := sf.Grid()
	if n := r110Bars(g, ed.Theme.Removed); n != 3 {
		t.Fatalf("want 3 join marks, got %d:\n%s", n, sf.Dump())
	}
	if n, _ := r110HLCells(g, hl); n != 0 {
		t.Fatalf("undo of typing tinted %d character cells:\n%s", n, sf.Dump())
	}
	sf.Send(cmdZ(true))
	frame()
	g = sf.Grid()
	n, texts := r110HLCells(g, hl)
	if n != 3 || strings.Join(texts, "") != "XXX" {
		t.Fatalf("redo highlighted %d cells %q, want the three X:\n%s", n, texts, sf.Dump())
	}
}

func TestZZRevR110NonASCIIHighlightExact(t *testing.T) {
	text := "héllo 日本語 end\n"
	doc, ed, sf, frame := onePressView(t, text)
	hl := ed.Theme.Tints.UndoTarget
	at := strings.Index(text, "日")
	ed.SelectRange(sf, at, at)
	ed.Exec(sf, "delete.wordRight", Args{})
	frame()
	if got := doc.Buf.Snapshot().Text().String(); got != "héllo  end\n" {
		t.Fatalf("setup: %q", got)
	}
	sf.Send(cmdZ(false))
	frame()
	if got := doc.Buf.Snapshot().Text().String(); got != text {
		t.Fatalf("one press did not undo: %q", got)
	}
	g := sf.Grid()
	n, texts := r110HLCells(g, hl)
	if n == 0 {
		t.Fatalf("restored CJK word not highlighted:\n%s", sf.Dump())
	}
	for _, s := range texts {
		if s != "" && !strings.Contains("日本語", s) {
			t.Fatalf("highlight covers %q, not part of the restored word (%q):\n%s", s, texts, sf.Dump())
		}
	}
	sf.Send(cmdZ(true))
	frame()
	g = sf.Grid()
	r := rowOf(g, "héllo")
	bars := barCols(g, r, ed.Theme.Removed)
	if len(bars) != 1 {
		t.Fatalf("redo: want one join mark, got %v:\n%s", bars, sf.Dump())
	}
	// "héllo " is 6 cells; the mark is at the 7th column of the text.
	want := strings.Index(g.RowText(r), "h") + 6
	if bars[0] != want && bars[0] != want-1 {
		t.Fatalf("redo: join mark at col %d, want %d (after \"héllo \"):\n%s", bars[0], want, sf.Dump())
	}
}

func TestZZRevR110LongLineRevealAndHighlight(t *testing.T) {
	line := strings.Repeat("a", 300) + " XYZ " + strings.Repeat("b", 100)
	doc, ed, sf, frame := onePressView(t, "top\n"+line+"\nend\n")
	hl := ed.Theme.Tints.UndoTarget
	at := 4 + 301
	ed.SelectRange(sf, at, at) // a caret, not a selection: the restored selection would hide the highlight
	ed.Exec(sf, "delete.wordRight", Args{})
	frame()
	ed.SelectRange(sf, 0, 0)
	frame()
	if rowOf(sf.Grid(), "bbbb") >= 0 {
		t.Fatalf("setup: the change's columns are on screen:\n%s", sf.Dump())
	}
	sf.Send(cmdZ(false))
	frame()
	if !strings.Contains(doc.Buf.Snapshot().Text().String(), "a XYZ b") {
		t.Fatal("one press did not undo")
	}
	g := sf.Grid()
	if r := rowOf(g, "XYZ"); r < 0 {
		t.Fatalf("undo did not scroll sideways to the change:\n%s", sf.Dump())
	}
	if n, _ := r110HLCells(g, hl); n == 0 {
		t.Fatalf("restored XYZ not highlighted:\n%s", sf.Dump())
	}
}

func TestZZRevR110WrappedTailRevealAndHighlight(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 60; i++ {
		b.WriteString("word ")
	}
	long := b.String() + "XYZ " + b.String()
	text := strings.Repeat("filler\n", 30) + long + "\nend\n"
	doc, ed, sf, frame := onePressView(t, text)
	ed.Wrap = true
	frame()
	hl := ed.Theme.Tints.UndoTarget
	at := strings.Index(text, "XYZ")
	ed.SelectRange(sf, at, at)
	ed.Exec(sf, "delete.wordRight", Args{})
	frame()
	ed.SelectRange(sf, 0, 0)
	frame()
	sf.Send(cmdZ(false))
	frame()
	if !strings.Contains(doc.Buf.Snapshot().Text().String(), "XYZ") {
		t.Fatal("one press did not undo")
	}
	g := sf.Grid()
	if rowOf(g, "XYZ") < 0 {
		t.Fatalf("undo did not scroll to the wrapped row:\n%s", sf.Dump())
	}
	if n, _ := r110HLCells(g, hl); n == 0 {
		t.Fatalf("restored XYZ not highlighted:\n%s", sf.Dump())
	}
}

func TestZZRevR110DeleteLineUndoHighlightsOnlyThatLine(t *testing.T) {
	doc, ed, sf, frame := onePressView(t, "alpha\nbravo\ncharlie\n")
	hl := ed.Theme.Tints.UndoTarget
	ed.SelectRange(sf, 8, 8)
	ed.Exec(sf, "edit.deleteLine", Args{})
	frame()
	if got := doc.Buf.Snapshot().Text().String(); got != "alpha\ncharlie\n" {
		t.Fatalf("setup: %q", got)
	}
	sf.Send(cmdZ(false))
	frame()
	if got := doc.Buf.Snapshot().Text().String(); got != "alpha\nbravo\ncharlie\n" {
		t.Fatalf("one press did not undo: %q", got)
	}
	g := sf.Grid()
	if anyBG(g, rowOf(g, "alpha"), hl) || anyBG(g, rowOf(g, "charlie"), hl) {
		t.Fatalf("undone line delete highlighted a neighbouring line:\n%s", sf.Dump())
	}
	if !anyBG(g, rowOf(g, "bravo"), hl) {
		t.Fatalf("restored line not highlighted:\n%s", sf.Dump())
	}
}

func TestZZRevR110MoveLineUndoHighlight(t *testing.T) {
	doc, ed, sf, frame := onePressView(t, "alpha\nbravo\ncharlie\n")
	hl := ed.Theme.Tints.UndoTarget
	ed.SelectRange(sf, 8, 8)
	ed.Exec(sf, "edit.moveLineUp", Args{})
	frame()
	if got := doc.Buf.Snapshot().Text().String(); got != "bravo\nalpha\ncharlie\n" {
		t.Fatalf("setup: %q", got)
	}
	sf.Send(cmdZ(false))
	frame()
	if got := doc.Buf.Snapshot().Text().String(); got != "alpha\nbravo\ncharlie\n" {
		t.Fatalf("one press did not undo: %q", got)
	}
	g := sf.Grid()
	if anyBG(g, rowOf(g, "charlie"), hl) {
		t.Fatalf("highlight on the untouched line:\n%s", sf.Dump())
	}
	if n, _ := r110HLCells(g, hl); n == 0 && r110Bars(g, ed.Theme.Removed) == 0 {
		t.Fatalf("undone move shows nothing:\n%s", sf.Dump())
	}
}

func TestZZRevR110CRLFNewlineUndo(t *testing.T) {
	text := "alpha\r\nbravo\r\n"
	doc, ed, sf, frame := onePressView(t, text)
	hl := ed.Theme.Tints.UndoTarget
	ed.SelectRange(sf, 5, 5)
	sf.Send(port.Stroke{Key: port.KeyEnter})
	frame()
	sf.Send(cmdZ(false))
	frame()
	if got := doc.Buf.Snapshot().Text().String(); got != text {
		t.Fatalf("one press did not undo exactly: %q", got)
	}
	g := sf.Grid()
	if c := bgCols(g, rowOf(g, "alpha"), hl); len(c) > 1 {
		t.Fatalf("undone Enter in CRLF tinted %v on the line above:\n%s", c, sf.Dump())
	}
	if anyBG(g, rowOf(g, "bravo"), hl) {
		t.Fatalf("undone Enter tinted the line below:\n%s", sf.Dump())
	}
}

func TestZZRevR110EOFNoNewlineUndoMark(t *testing.T) {
	doc, ed, sf, frame := onePressView(t, "alpha\nbravo")
	ed.SelectRange(sf, 11, 11)
	sf.Type("XYZ")
	frame()
	sf.Send(cmdZ(false))
	frame()
	if got := doc.Buf.Snapshot().Text().String(); got != "alpha\nbravo" {
		t.Fatalf("one press did not undo: %q", got)
	}
	g := sf.Grid()
	r := rowOf(g, "bravo")
	if !anyBG(g, r, ed.Theme.Tints.UndoTarget) && len(barCols(g, r, ed.Theme.Removed)) == 0 {
		t.Fatalf("no mark where XYZ was taken out at end of file:\n%s", sf.Dump())
	}
}

func TestZZRevR110SecondUndoReplacesHighlight(t *testing.T) {
	doc, ed, sf, frame := onePressView(t, "one two three\n")
	hl := ed.Theme.Tints.UndoTarget
	ed.SelectRange(sf, 0, 0)
	ed.Exec(sf, "delete.wordRight", Args{})
	frame()
	ed.SelectRange(sf, 5, 5)
	ed.Exec(sf, "delete.wordRight", Args{})
	frame()
	sf.Send(cmdZ(false))
	frame()
	sf.Send(cmdZ(false))
	frame()
	if got := doc.Buf.Snapshot().Text().String(); got != "one two three\n" {
		t.Fatalf("two presses did not undo two groups: %q", got)
	}
	_, texts := r110HLCells(sf.Grid(), hl)
	if s := strings.Join(texts, ""); s != "one" {
		t.Fatalf("highlight %q, want only the second undo's \"one\":\n%s", s, sf.Dump())
	}
}
