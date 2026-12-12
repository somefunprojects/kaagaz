package view

import (
	"fmt"
	"strings"
	"testing"
)

// Review 3, long lines: where a long line is cut.
//
// The written promise (view/DECISIONS.md, "Review 2" C, and cuts.go):
//
//	"A piece of a long line is shaped and laid out on its own, so a cut has
//	to be a place where that changes nothing: a grapheme cluster boundary"
//	"after every step the pieces equal those of the same text opened
//	afresh, every cut is a cluster boundary and a permitted place."

// zzr3LongCutFaults lists the cuts of line `line` that are not grapheme
// cluster boundaries of the line's text.
func zzr3LongCutFaults(e *Editor, line int) (faults []string, pieces int) {
	ls := e.text.LineStart(line)
	text := e.text.Slice(ls, e.text.LineEnd(line)).String()
	e.ln(line)
	got := piecesOf(e, line, e.long[line])
	stops := boundaries(text)
	col := 0
	for k := range got {
		if k > 0 && !stops[col] {
			faults = append(faults, fmt.Sprintf("piece %d starts at column %d inside a cluster (%q | %q)", k, col, text[max(0, col-8):col], text[col:min(len(text), col+8)]))
		}
		col += len(got[k])
	}
	return faults, len(got)
}

// A run of regional indicators pairs up from its start: whether a place
// between two of them is a boundary depends on how many stand before it,
// however far back. The arithmetic cut (snapCut, cuts.go:436-441: "failing
// any, the first character boundary") knows nothing of that: with an odd
// number of indicators before the run's 2,048th byte it cuts a flag in two.
// Each half is then shaped alone, so the flag is drawn as two letters, and
// the line has a piece boundary where no caret can stand.
func TestZZReview3LongFlagRunIsCutInsideAFlag(t *testing.T) {
	// "🇳x" then flags: the second run starts at byte 5
	line := "🇳x" + strings.Repeat("🇳🇱", 1500)
	x := newHarness(t, "first\n"+line+"\nlast\n")
	faults, n := zzr3LongCutFaults(x.ed, 1)
	if len(faults) > 0 {
		t.Errorf("a line of %d bytes of flags is in %d pieces, %d of them start inside a flag; the first: %s", len(line), n, len(faults), faults[0])
	}
}

// The same for conjoining Hangul jamo (Korean in NFD, as macOS file names
// and many pipelines produce it): L V T is one cluster of nine bytes, and
// an arithmetic cut falls on "the first character boundary".
func TestZZReview3LongJamoRunIsCutInsideASyllable(t *testing.T) {
	line := strings.Repeat("한글", 700) // 한글 decomposed
	x := newHarness(t, "first\n"+line+"\nlast\n")
	faults, n := zzr3LongCutFaults(x.ed, 1)
	if len(faults) > 0 {
		t.Errorf("a line of %d bytes of decomposed Hangul is in %d pieces, %d of them start inside a syllable; the first: %s", len(line), n, len(faults), faults[0])
	}
}

// One base letter and one combining mark repeated: one cluster. There is no
// cluster boundary to cut at, and the line is cut all the same (every 2 KB,
// at a rune boundary).
func TestZZReview3LongOneClusterIsCut(t *testing.T) {
	line := "a" + strings.Repeat("́", 20000)
	x := newHarness(t, "first\n"+line+"\nlast\n")
	faults, n := zzr3LongCutFaults(x.ed, 1)
	if len(faults) > 0 {
		t.Errorf("a line that is one cluster of %d bytes is in %d pieces, %d of them start inside the cluster", len(line), n, len(faults))
	}
}

// Caret stops. DECISIONS item 8: "Caret stops are grapheme clusters decided
// in the view [...] and setSel puts every end on a stop whatever computed
// it"; lines_test.go: "On a long line the caret stops, found in windows of
// the rope, are exactly the grapheme boundaries a segmenter finds in the
// whole line". lineText.window (lines.go:75-83) gives up after 2 KB without
// two characters that cannot join and starts "on a mere rune boundary",
// which its comment takes for "a single cluster of that size, in effect".
// A run of flags is not one cluster: from 2 KB
// into the run a caret is accepted in the middle of a flag (and backspace
// there deletes half of it).
func TestZZReview3LongCaretStopsInsideClusters(t *testing.T) {
	for name, line := range map[string]string{
		"flags": "🇳x" + strings.Repeat("🇳🇱", 1500),
	} {
		x := newHarness(t, "first\n"+line+"\nlast\n")
		e := x.ed
		ls := e.text.LineStart(1)
		stops := boundaries(line)
		bad, first, total := 0, -1, 0
		for col := range line {
			total++
			if got := e.snapOff(ls+col, false) - ls; (got == col) != stops[col] {
				if bad++; first < 0 {
					first = col
				}
			}
		}
		if bad > 0 {
			t.Errorf("%s: of %d character boundaries of a %d-byte line, %d are caret stops inside a cluster (or are refused though they are boundaries); the first at column %d", name, total, len(line), bad, first)
		}
	}
}
