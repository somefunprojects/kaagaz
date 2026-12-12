package view

import (
	"strings"
	"testing"
)

// A: a body row with 128 or more pipes (cells past the header's merge into
// the last column) gets no inline styles from Doc.Spans (maxTablePipes),
// so gridText finds no Marker bytes and the cell keeps its backticks. The
// promise: in both forms a cell shows no backticks.
func TestZZTablesR2ManyPipesRowKeepsBackticks(t *testing.T) {
	src := "| A | B |\n|---|---|\n| `code` | " + strings.Repeat("x|", 130) + " |\n\nafter\n"
	r := overRig(t, src)
	b := gridOf(r, 0)
	if b == nil || len(b.rows) < 2 {
		t.Fatal("premise: the table has a grid")
	}
	if got := cellsOf(t, b, 1)[0]; got != "code" {
		t.Fatalf("first cell of a row with 130 merged pipes shows %q, want %q", got, "code")
	}
}
