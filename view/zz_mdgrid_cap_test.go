package view

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/selection"
)

// Review (mdtable-grid, 2026-12-10): the cap moved from cells to cells plus
// lines. A 4-column table of 220 rows (881 cells, under gridMaxRows) had a
// grid on editor (cells 884 <= 1024, laid out alone in its frame); here it
// gets "table too large for a grid". Any 4-column table of 204..255 rows,
// 3 columns of 255..256, 5 columns of 170..203 loses its grid the same way.
// No table in this repository's notes is in that band (largest: 119x4, cost
// 601). Fails until the manager either keeps the old cap or accepts the
// change (then delete this file and say so in the row).
func TestZZMdgridCapKeepsEditorGrids(t *testing.T) {
	var b strings.Builder
	b.WriteString("intro\n\n| a | b | c | d |\n|---|---|---|---|\n")
	for range 220 {
		b.WriteString("| 1 | 2 | 3 | 4 |\n")
	}
	b.WriteString("\nafter\n")
	r := newProse1bRig(t, b.String(), 900, 400)
	r.ed.setSel(0, selection.Caret(0))
	for range 4 {
		r.frame()
	}
	if r.ed.gridTabAt(2) == nil {
		note := ""
		for _, bx := range r.ed.boxes {
			if strings.HasPrefix(bx.Key, "mdnote:") {
				note = strings.Join(bx.Dump(), "")
			}
		}
		t.Fatalf("a 4x220 table (a grid on editor) has none: %q", note)
	}
}
