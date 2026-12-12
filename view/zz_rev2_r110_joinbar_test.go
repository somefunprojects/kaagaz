package view

import (
	"fmt"
	"strings"
	"testing"
)

// TestZZRev2R110JoinBarEdges: an undone insertion leaves exactly one join
// bar on screen at column 0, at end of file (with and without a final line
// break), and at every offset across a wrapped row's boundary.
func TestZZRev2R110JoinBarEdges(t *testing.T) {
	long := strings.Repeat("abcdefghij", 20) // 200 chars, wraps at 80 cols
	cases := []struct {
		name string
		text string
		at   int
		wrap bool
	}{
		{"column 0", "first\nsecond\n", 6, false},
		{"column 0 of file", "first\nsecond\n", 0, false},
		{"EOF no final newline", "first\nsecond", 12, false},
		{"EOF after final newline", "first\nsecond\n", 13, false},
		{"empty line", "first\n\nthird\n", 6, false},
	}
	for at := 60; at <= 90; at++ {
		cases = append(cases, struct {
			name string
			text string
			at   int
			wrap bool
		}{fmt.Sprint("wrapped at ", at), long + "\nnext\n", at, true})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc, ed, sf, frame := rev3View(t, tc.text, tc.wrap)
			ed.SelectRange(sf, tc.at, tc.at)
			sf.Type("XY")
			frame()
			sf.Send(cmdZ(false))
			frame()
			if got := doc.Buf.Snapshot().Text().String(); got != tc.text {
				t.Fatalf("undo: %q", got)
			}
			if n := r110Bars(sf.Grid(), ed.Theme.Removed); n != 1 {
				t.Fatalf("want exactly 1 join bar, got %d:\n%s", n, sf.Dump())
			}
		})
	}
}
