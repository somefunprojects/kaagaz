package view

// Reviewer (rev-r110): attacks on R110's promise "cmd-Z undoes on the first
// press; the view scrolls to the change and highlights what the undo
// changed (only that); redo the same". These FAIL on 3cfe4a24.

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/port"
)

func r110HLCells(g *textsurface.Grid, hl port.Color) (n int, texts []string) {
	for r := 0; r < g.Rows; r++ {
		for c := 0; c < g.Cols; c++ {
			if g.At(r, c).BG == hl {
				n++
				texts = append(texts, g.At(r, c).Text)
			}
		}
	}
	return n, texts
}

func r110Bars(g *textsurface.Grid, col port.Color) int {
	n := 0
	for r := 0; r < g.Rows; r++ {
		n += len(barCols(g, r, col))
	}
	return n
}

func TestZZRevR110SelectedDeleteUndoStillHighlighted(t *testing.T) {
	doc, ed, sf, frame := onePressView(t, "hello world\nsecond\n")
	hl := ed.Theme.Tints.UndoTarget
	ed.SelectRange(sf, 6, 11)
	frame()
	sf.Send(port.Stroke{Key: port.KeyBackspace})
	frame()
	if got := doc.Buf.Snapshot().Text().String(); got != "hello \nsecond\n" {
		t.Fatalf("setup: %q", got)
	}
	sf.Send(cmdZ(false))
	frame()
	if got := doc.Buf.Snapshot().Text().String(); got != "hello world\nsecond\n" {
		t.Fatalf("one press did not undo: %q", got)
	}
	if n, _ := r110HLCells(sf.Grid(), hl); n == 0 {
		t.Fatalf("the restored word shows no undo highlight (the restored selection paints over it):\n%s", sf.Dump())
	}
}

func TestZZRevR110AgentDeletesRestoredTextLeavesNoMark(t *testing.T) {
	doc, ed, sf, frame := onePressView(t, "hello world\nsecond\n")
	hl := ed.Theme.Tints.UndoTarget
	ed.SelectRange(sf, 6, 6)
	ed.Exec(sf, "delete.wordRight", Args{})
	frame()
	sf.Send(cmdZ(false))
	frame()
	if n, _ := r110HLCells(sf.Grid(), hl); n != 5 {
		t.Fatalf("setup: highlight %d cells", n)
	}
	rev3Agent(t, doc, 6, 11, "")
	frame()
	g := sf.Grid()
	if n, _ := r110HLCells(g, hl); n != 0 {
		t.Fatalf("highlight left after the agent took the text out:\n%s", sf.Dump())
	}
	if n := r110Bars(g, ed.Theme.Removed); n != 0 {
		t.Fatalf("a join mark appeared where the agent (not the undo) removed text:\n%s", sf.Dump())
	}
}

func TestZZRevR110AgentInsertInsideRestoredTextNotHighlighted(t *testing.T) {
	doc, ed, sf, frame := onePressView(t, "hello world\nsecond\n")
	hl := ed.Theme.Tints.UndoTarget
	ed.SelectRange(sf, 6, 6)
	ed.Exec(sf, "delete.wordRight", Args{})
	frame()
	sf.Send(cmdZ(false))
	frame()
	rev3Agent(t, doc, 8, 8, "QQ")
	frame()
	_, texts := r110HLCells(sf.Grid(), hl)
	if s := strings.Join(texts, ""); strings.Contains(s, "Q") {
		t.Fatalf("the agent's QQ carries the undo highlight (%q):\n%s", s, sf.Dump())
	}
}
