package ui

import (
	"context"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

// TestNBQuickOpenPasteBreaksRestated restates TestNBQuickOpenPasteBreaks
// (skipped in zz_skips_test.go): the original waited at most 200 frames for
// the file list, and under check-fast load the list could take longer, so the
// box was still asking when the paste landed. This waits for the list by time
// (a bound on failure only); the paste and its asserts are unchanged.
func TestNBQuickOpenPasteBreaksRestated(t *testing.T) {
	for _, paste := range []string{"b.go\r\n", "b.go\r", "\nb.go", "\r\n\r\nb.go\nc.go", "b.go"} {
		w, s := newFind(t, map[string]string{"a.go": abc, "b.go": "hello\n"})
		w.SetPaths(func(context.Context, bool) ([]string, error) { return []string{"a.go", "b.go", "c.go"}, nil })
		s.chord('p', 0)
		for end := time.Now().Add(30 * time.Second); w.files.asking; {
			if time.Now().After(end) {
				t.Fatalf("paste %q: the file list never came", paste)
			}
			s.frame()
			time.Sleep(time.Millisecond)
		}
		w.inp.ed.SelectRange(s.h, 0, len(w.inp.ed.Text()))
		s.w.Event(s.h, port.PasteEvent{Text: paste})
		s.frame()
		if got := w.inp.ed.Text(); got != "b.go" {
			t.Fatalf("paste %q: box %q", paste, got)
		}
		if rows, _ := w.QuickRows(); len(rows) == 0 || rows[0] != "b.go" {
			t.Fatalf("paste %q: rows %v", paste, rows)
		}
	}
}
