package view

import (
	"testing"

	"github.com/somefunprojects/kaagaz/text/selection"
)

// Review (keys-select): select all occurrences keeps the main range where
// it was. In "aaaa" with "aa" selected at 1..3, the search finds 0..2 and
// 2..4, the main range is added beside them, and the three merge into
// 0..4: the person's selection grows to text that is no occurrence, and
// typing replaces all four letters.
func TestRevSelectAllOccurrencesOverlappingMainKept(t *testing.T) {
	x := newHarness(t, "aaaa\n")
	x.setSel(0, selection.Range{Anchor: 1, Head: 3})
	x.do("select.allOccurrences")
	if m := x.ed.Selections().Main(); m.From() != 1 || m.To() != 3 {
		t.Fatalf("main range %s after select all occurrences, want 1>3 kept (the promise: main stays where it was)", x.sel())
	}
	for _, r := range x.ed.Selections().Ranges() {
		if r.To()-r.From() != 2 {
			t.Fatalf("selection %s is no occurrence of \"aa\"", x.sel())
		}
	}
}

// Review (keys-select): a backward main selection (made with shift-left)
// comes back forward: its head jumps to the other end, so the next
// shift-arrow grows the wrong side.
func TestRevSelectAllOccurrencesKeepsMainDirection(t *testing.T) {
	x := newHarness(t, "foo x foo\n")
	x.setSel(0, selection.Range{Anchor: 9, Head: 6})
	x.do("select.allOccurrences")
	if m := x.ed.Selections().Main(); m.Anchor != 9 || m.Head != 6 {
		t.Fatalf("selections %s, want the main one still 9<6", x.sel())
	}
}
