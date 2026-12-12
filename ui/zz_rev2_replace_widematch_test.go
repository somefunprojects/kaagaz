package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// BIG. Enter in the replace line never loops: a match wider than the file
// pane (a long import path or URL, 90 characters in a half-window pane) can
// never have both its ends painted, so every enter only shows it again and
// the person can never replace it one by one, however many frames pass.
func TestZZRev2ReplaceWiderThanPaneLoops(t *testing.T) {
	q := "github.com/someorg/somerepo/internal/platform/storage/backends/objectstore/v2/client/retry"
	text := "import \"" + q + "\"\nnext\n"
	w, s := newFind(t, map[string]string{"a.go": text})
	s.openRepl(q, "x/retry")
	if w.fileRect().Dx() > float32(8*len(q)) {
		t.Fatalf("setup: the pane (%v px) is wider than the match", w.fileRect().Dx())
	}
	for range 4 {
		s.press(port.KeyEnter, 0)
		s.frame()
		s.frame()
	}
	if strings.Contains(w.Text(), q) {
		t.Fatalf("after 4 enters, each followed by frames, the match is still there (count %q)", w.FindCount())
	}
}
