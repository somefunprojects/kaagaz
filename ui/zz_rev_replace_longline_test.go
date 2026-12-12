package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// BIG. Enter replaces only a match the last frame painted: on a long line
// (minified code, JSON) painted from its start, a match 40,000 columns to
// the right was not painted, though a row of its line was. The person
// scrolled back to the line's start and presses enter: the match must be
// shown first, not replaced.
func TestZZRevReplaceLongLineScrolledAway(t *testing.T) {
	text := "start " + strings.Repeat("x ", 20000) + "beta end\nnext\n"
	w, s := newFind(t, map[string]string{"a.go": text})
	s.openRepl("beta", "B")
	r := w.fileRect()
	w.Event(s.h, port.ScrollEvent{Pos: port.Point{X: (r.Min.X + r.Max.X) / 2, Y: (r.Min.Y + r.Max.Y) / 2}, Delta: port.Point{X: -1e6, Y: -1e6}})
	s.frame()
	s.frame()
	if !slicesHasPrefix(s.c.texts, "start x x") {
		t.Fatalf("the line's start is not what was painted: %q", s.c.texts)
	}
	s.press(port.KeyEnter, 0)
	if w.Text() != text {
		t.Fatal("enter replaced a match 40,000 columns right of what the frame painted")
	}
}

// BIG. A held enter never replaces unseen matches: two matches on one long
// line, the second 40,000 columns right. The first enter replaces the first
// and selects the second (off screen until the next frame); the repeat
// before that frame must only show it.
func TestZZRevReplaceLongLineHeldEnter(t *testing.T) {
	text := "beta " + strings.Repeat("x ", 20000) + "beta end\nnext\n"
	w, s := newFind(t, map[string]string{"a.go": text})
	s.openRepl("beta", "B")
	s.press(port.KeyEnter, 0)
	if strings.Count(w.Text(), "beta") != 1 {
		t.Fatalf("first enter: %d left", strings.Count(w.Text(), "beta"))
	}
	s.press(port.KeyEnter, 0) // key repeat, no frame
	if strings.Count(w.Text(), "beta") != 1 {
		t.Fatal("the repeat replaced the second match before any frame painted it")
	}
}

func slicesHasPrefix(ss []string, p string) bool {
	for _, s := range ss {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}
