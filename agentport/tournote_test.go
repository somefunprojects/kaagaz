package agentport

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
)

func TestRenderTourNoteUnsafeAndLong(t *testing.T) {
	long := strings.Repeat("t", 300)
	got := RenderTourNote(TourNote{Title: long, Stop: 2, Stops: 2, Path: "a.go", Lines: comments.Lines{First: 3, Last: 5},
		Sentence: "evil‮\x1b[31m", Body: "ok"})
	want := "[on the tour: " + long + "]\n[stop 2 of 2, a.go:3-5: \"evil\\u202e\\x1b[31m\"]\n| ok\n"
	if got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
	got = RenderTourNote(TourNote{Title: "a\nb⁦", Body: "x\x07"})
	if strings.ContainsAny(got, "⁦\x07") || strings.Count(got, "\n") != 3 {
		t.Fatalf("a control or bidi rune went out raw, or a value broke its line: %q", got)
	}
}
