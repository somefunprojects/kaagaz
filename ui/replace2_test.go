package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/port"
)

// The front's narrowest rule (keys-replace2): enter replaces a match once
// its start was painted in the last frame and its line is unchanged since;
// nothing is asked of its end. A match whose end is cut at the right edge
// is replaced by the first enter.
func TestReplaceStartPaintedIsEnough(t *testing.T) {
	w, s := newFind(t, map[string]string{"a.go": "x\n"})
	cols := int(w.fileRect().Dx()/8) - 8 // the test shaper's 8 px a character: the match ends past the right edge
	text := strings.Repeat("x", cols) + " needle end\n"
	w, s = newFind(t, map[string]string{"a.go": text})
	s.openRepl("needle", "pin")
	s.frame()
	s.press(port.KeyEnter, 0)
	if strings.Contains(w.Text(), "needle") {
		t.Fatalf("a match whose start was painted was not replaced (count %q)", w.FindCount())
	}
}

// The jump to a range wider than the view shows its start (find next on
// a long path): the range counts as seen after the frame.
func TestJumpToWideRangeShowsItsStart(t *testing.T) {
	q := strings.Repeat("abcdefghij", 30) // 300 characters
	text := strings.Repeat("y", 500) + " " + q + " z\n"
	w, s := newFind(t, map[string]string{"a.go": text})
	at := strings.Index(text, q)
	w.cur.ed.Jump(s.h, at, at+len(q))
	s.frame()
	s.frame()
	if !w.cur.ed.SeenRange(at, at+len(q)) {
		t.Fatal("after a jump the wide range's start is not shown")
	}
}

// The front's promise (2026-11-24): replace all and its undo answer in
// 200 ms for files whose lines are under 1 MB (TestReplaceAllBig, the undo
// reviewer test), and in 2 s for a file with a longer line: a 10 MB file
// of one line (minified JSON). Keys typed after it go to the box, and the
// text is the replaced one.
func TestReplaceOneLongLineWithinTwoSeconds(t *testing.T) {
	loadbudget.Watch(t)
	unit := `{"k":"needle","v":12},`
	text := "[" + strings.Repeat(unit, 10<<20/len(unit)) + "]\n"
	w, s := newFind(t, map[string]string{"a.go": text})
	s.openRepl("needle", "pin")
	for _, step := range []struct {
		what string
		do   func()
	}{
		{"replace all", s.replAll},
		{"frame", s.frame},
		{"esc", func() { s.press(port.KeyEscape, 0); s.frame() }},
		{"undo (shows)", func() { s.chord('z', 0) }},
		{"frame", s.frame},
		{"undo", func() { s.chord('z', 0) }},
		{"frame", s.frame},
	} {
		t0 := time.Now()
		step.do()
		if d := time.Since(t0); d > loadbudget.Budget(2*time.Second) {
			t.Errorf("%s took %v", step.what, d)
		}
	}
	if w.Text() != text {
		t.Fatal("undo did not bring the text back")
	}
}
