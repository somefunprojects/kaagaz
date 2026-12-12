package view

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/text/selection"
)

// Review r3 (mdtable-grid, 2026-12-10), small. When a cell starts with a
// single grapheme cluster longer than gridCellMax (2048 bytes) whose leading
// rune is multi-byte UTF-8 (or combining marks immediately after '|'),
// clusterAround(s, r[1]+gridCellMax) returns a <= r[1], and max(z, r[1]+1)
// slices right inside the multi-byte UTF-8 sequence, leaving invalid UTF-8 in
// cl.text.
func TestZZMdgridR3CapPreservesUTF8(t *testing.T) {
	cell := "א" + strings.Repeat("\u0301", 1030)
	src := "| A | B |\n|---|---|\n| " + cell + " | ok |\n\nafter\n"
	r := newProse1bRig(t, src, 500, 800)
	r.ed.setSel(0, selection.Caret(r.ed.text.Len()))
	r.settle()
	gb := gridOf(r, 0)
	if gb == nil {
		t.Fatal("premise: grid built")
	}
	cl := gb.rows[1][0]
	if !utf8.ValidString(cl.text) {
		t.Fatalf("2 KB cell cap produced invalid UTF-8 in cl.text: %x", []byte(cl.text))
	}
}
