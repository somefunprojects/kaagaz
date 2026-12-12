package host

// Adversarial review (d-rev-embed).

import (
	"strings"
	"testing"
)

// Type wraps every batch in bracketed-paste markers and turns its newlines
// into carriage returns whether or not the program reading the terminal
// asked for bracketed paste (CSI ?2004h). A real terminal sends the
// markers only in that mode, and fyne-io/terminal's own paste honours it
// (its bracketedPasteMode); this host does not know the mode. To a program
// without it (sh/dash, an old bash, a REPL, a remote shell over ssh) the
// markers are junk keys and each \r is Enter: every line of the batch,
// including code quoted from the file under review, runs as a command,
// although without Submit "the text waits in the terminal's line".
func TestZZReviewUnsubmittedBatchRunsLinesWithoutPasteMode(t *testing.T) {
	term := &fakeTerm{}
	h := &Terminal{} // no Submit: nothing may be entered
	h.SetTerminal(term)
	batch := "a.go:3-5 \"why delete it?\"\n> rm -rf build\n"
	if err := h.Type(batch); err != nil {
		t.Fatal(err)
	}
	// A reader not in bracketed-paste mode: every CR submits a line.
	if n := strings.Count(term.String(), "\r"); n > 0 {
		t.Fatalf("typed %q: %d line(s) would be run by a program that did not enable bracketed paste; Terminal has no way to know the mode", term.String(), n)
	}
}
