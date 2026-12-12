package view

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/selection"
)

// Review (keys-select): findAll advances by len(needle) even when add()
// rejects a match for not landing on grapheme boundaries. In "🇧🇦🇦🇦 x 🇦🇦"
// (two flags 🇧🇦 + 🇦🇦, then 🇦🇦), searching for 🇦🇦 hits the misaligned bytes
// inside 🇧🇦🇦🇦 at offset 4..12, rejects it, and jumps to offset 12 — missing
// the valid 🇦🇦 flag at offset 8..16.
func TestNeonSelectAllOccurrencesSkipsValidAfterRejectedOverlap(t *testing.T) {
	flagBA := "\U0001f1e7\U0001f1e6" // 🇧🇦 (8 bytes)
	flagAA := "\U0001f1e6\U0001f1e6" // 🇦🇦 (8 bytes)
	text := flagBA + flagAA + " x " + flagAA + "\n"
	mainStart := len(flagBA) + len(flagAA) + len(" x ")
	mainEnd := mainStart + len(flagAA)

	x := newHarness(t, text)
	x.setSel(0, selection.Range{Anchor: mainStart, Head: mainEnd})
	x.do("select.allOccurrences")

	rs := x.ed.Selections().Ranges()
	if len(rs) != 2 {
		t.Fatalf("got %d selections (%s), want 2 (missed valid %q at %d..%d)",
			len(rs), x.sel(), flagAA, len(flagBA), len(flagBA)+len(flagAA))
	}
}

// Review (keys-select): add() checks len(rs) == maxOccurrences instead of >=.
// When exactly maxOccurrences (100,000) matches precede main, appending main
// makes len(rs) == 100,001, so the second findAll never hits == 100,000 and
// selects every remaining match in the file without cap.
func TestNeonSelectAllOccurrencesBypassesMaxCap(t *testing.T) {
	// 100,000 occurrences before main, main, then 5,000 after main.
	text := strings.Repeat("a ", maxOccurrences+5001) + "\n"
	mainOff := maxOccurrences * 2 // the 100,001st "a"
	x := newHarness(t, text)
	x.setSel(0, selection.Caret(mainOff))
	if res := x.doArgs("select.allOccurrences", Args{}); res == Done {
		t.Fatalf("select.allOccurrences succeeded with %d selections (cap is %d)",
			len(x.ed.Selections().Ranges()), maxOccurrences)
	}
}
