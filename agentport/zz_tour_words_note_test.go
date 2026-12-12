package agentport

import (
	"strings"
	"testing"
)

// A comment on a tour quotes its stop's sentence whole at the new limit
// (80 words): nothing of it is cut.
func TestTourWordsNoteQuotesLongSentence(t *testing.T) {
	sentence := strings.TrimSpace(strings.Repeat("tourMarks hashes p.stops ", 27))
	if n := len(strings.Fields(sentence)); n != 81 {
		t.Fatal(n)
	}
	sentence = strings.TrimSuffix(sentence, " p.stops") // 80 words
	out := RenderTourNote(TourNote{Title: "T", Stop: 1, Stops: 1, Path: "ui/tour.go", Sentence: sentence, Body: "why"})
	if !strings.Contains(out, ": "+sentence+"]") {
		t.Fatalf("the sentence is not quoted whole:\n%s", out)
	}
}
