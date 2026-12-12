package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Suspicion 4: search reads files on disk, so its hit lines are disk
// lines (R67, R74: a disk position never lands in an unsaved file). a.go
// is open with an unsaved line typed at the top; a search with one hit
// ("delta", disk line 3) jumps. The caret must be on the line that says
// delta, or the jump refused: never on another line of the buffer.
func TestZZNbSuspSearchOneHitIntoUnsavedBuffer(t *testing.T) {
	w, s, f := newSearch(t)
	w.cur.ed.SelectRange(s.h, 0, 0)
	s.typ("added\n") // unsaved: the buffer's lines are one below the disk's
	s.settle()
	if !strings.HasPrefix(w.cur.ed.Text(), "added\nalpha") {
		t.Fatalf("premise: text %q", w.cur.ed.Text())
	}
	f.res["delta"] = hits(false, false, "a.go:3")
	s.search()
	s.typ("delta")
	s.press(port.KeyEnter, 0)
	s.settle()
	ed := w.cur.ed
	txt := ed.Text()
	at := ed.Selections().Main().Head
	ls := strings.LastIndex(txt[:at], "\n") + 1
	le := strings.IndexByte(txt[at:], '\n')
	if le < 0 {
		le = len(txt) - at
	}
	line := txt[ls : at+le]
	if w.cur.path == "a.go" && !strings.Contains(line, "delta") && !strings.Contains(w.Message(), "unsaved") {
		t.Errorf("one hit for delta landed on %q (message %q)", line, w.Message())
	}
}
