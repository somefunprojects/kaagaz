package wire

import (
	"strings"
	"testing"
)

// Promise §6.3: never a tour shown in part; a bad stop refuses the whole tour.
// isStopLine delegates to RefAt, which drops stops whose ParseRef fails
// (backwards range, line 0), silently turning them into prose paragraphs so
// the remaining valid stops open as a partial tour.
func TestZZNeonToursBackwardsAndZeroStopRefusedNotProse(t *testing.T) {
	for _, c := range []struct {
		name string
		stop string
	}{
		{"backwards", "pkg/c.go:7-5"},
		{"zero_range", "pkg/c.go:0-2"},
		{"zero_line", "pkg/c.go:0"},
	} {
		t.Run(c.name, func(t *testing.T) {
			text := "# Tour\n\nAnswer.\n\nFirst stop.\npkg/c.go:2-3\n\nSecond stop.\n" + c.stop + "\n"
			_, parts, ps := ParseTour(text)
			if len(ps) == 0 {
				t.Fatalf("ParseTour accepted bad stop %q as prose instead of refusing (parts=%+v)", c.stop, parts)
			}
		})
	}
}

// CheckTour bounds words and bytes on strings.Join(p.Lines, " "), but does not
// bound the number of empty lines in TourPart.Lines: 24 paragraphs of 1500
// empty lines pass CheckTour and generate 36,000 HeadNotice items on the wire.
func TestZZNeonToursCheckTourEmptyLinesBound(t *testing.T) {
	parts := make([]TourPart, 0, TourMaxParagraphs+1)
	empty := make([]string, 1500)
	for range TourMaxParagraphs {
		parts = append(parts, TourPart{Lines: empty})
	}
	parts = append(parts, TourPart{
		Text: "stop",
		Stop: &Ref{Path: "a.go", Lines: &LineRange{From: 1, To: 1}},
	})
	ps := CheckTour("Title", parts)
	if len(ps) == 0 {
		t.Fatalf("CheckTour accepted %d empty paragraph lines (%s)", TourMaxParagraphs*len(empty), strings.Join(ps, "; "))
	}
}
