package view

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/selection"
)

// Review r2 (mdtable-grid, 2026-12-10), BIG. A cell of many words each wider
// than its column (hashes, URLs) is cut word by word in cutRows, and every
// cut calls wrapInfo.resume, which breaks the whole rest of the cell again
// (and walks the clusters from the cell's start): quadratic in the cell. On
// 9aa3c7860 one frame of this 82 KB one-row table took about 2.1 s (41 KB:
// 0.86 s); the same table with 16-character words (no cuts) takes under
// 10 ms. On editor this table had no grid (its words did not fit), so the
// frame cost only the shaping. Load-sensitive in principle; the bound is
// several times the linear cost and a fraction of the measured one.
func TestZZMdgridR2LongCutCellFrame(t *testing.T) {
	var sb strings.Builder
	for i := range 2000 {
		fmt.Fprintf(&sb, "%040x ", i*7919) // 320 px words in a column of about 280
	}
	src := "| A | B |\n|---|---|\n| " + sb.String() + " | " + strings.Repeat("y", 60) + " |\n\nafter\n"
	r := newProse1bRig(t, src, 600, 800)
	r.ed.setSel(0, selection.Caret(r.ed.text.Len()))
	t0 := time.Now()
	r.frame()
	d := time.Since(t0)
	gb := gridOf(r, 0)
	if gb == nil || !gb.boxed || len(gb.rows) < 2 || gb.rows[1][0].cut == nil {
		t.Fatalf("premise: a boxed grid with column 0 cut, got %+v", gb)
	}
	if d > 400*time.Millisecond {
		t.Fatalf("one frame laid out an 82 KB table cell of over-wide words in %v (quadratic cutRows/resume)", d)
	}
}
