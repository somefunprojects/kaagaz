package wire

import (
	"strings"
	"testing"
)

// When a no-sentence stop precedes "# Title", parseParts keeps the stop in parts,
// so "# Title" hits the "the title must be the first line" branch without setting
// titled = true, and line 194 appends "no title: the first line must be \"# TITLE\""
// a second time even though CombineTourProblems tried to keep title problems to one.
func TestZZTourAll3LateTitleAfterNoSentenceStopReportedOnce(t *testing.T) {
	_, parts, ps := ParseTour("a.go:1-2\n\n# Title\n")
	if len(TourStops(parts)) != 1 {
		t.Fatalf("expected stop kept in parts, got %+v", parts)
	}
	titleProblems := 0
	for _, p := range ps {
		if strings.Contains(p, "no title") || strings.Contains(p, "the title must be the first line") || strings.Contains(p, "the title is empty") {
			titleProblems++
		}
	}
	if titleProblems != 1 {
		t.Fatalf("expected 1 title problem, got %d:\n%s", titleProblems, ps.Error())
	}
}
