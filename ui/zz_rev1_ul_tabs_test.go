package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/wire"
)

// The review tab showing when dt open names a line of the unsaved file:
// the file is shown at the buffer's line, with the sentence.
func TestZZRev1UlFromReviewTab(t *testing.T) {
	x := newControlled(t)
	ulUnsavedA(t, x)
	if _, err := x.show(t, wire.ShowRequest{Kind: wire.ShowReview}); err != nil {
		t.Fatal(err)
	}
	x.s.settle()
	v, err := ulOpenAt(t, x, "pkg/a.go:2")
	if err != nil {
		t.Fatalf("refused: %v", err)
	}
	if n, text := ulCaret(x); n != 2 || text != "new2" || x.l.W.Summary().File != "pkg/a.go" {
		t.Errorf("caret %d %q in %s", n, text, x.l.W.Summary().File)
	}
	if v.Note != ulSentence("pkg/a.go", 2) || x.l.W.Message() != ulSentence("pkg/a.go", 2) {
		t.Errorf("dt %q, strip %q", v.Note, x.l.W.Message())
	}
}
