package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

// rcSignPainted reports whether the last frame painted the sign as a
// header's words: whole after the counts, alone, or its short form.
func rcSignPainted(s *surface) bool {
	for _, t := range s.c.texts {
		if strings.HasSuffix(t, " · "+rcSign) || t == rcSign || t == "changed" {
			return true
		}
	}
	return false
}

// The sign is seen at every width a search results tab is shown at, down
// to the narrowest pane: the counts give way to it, then the name; with no
// room for its words the key line says it, as a file's warning, down to
// the window whose key line has no room for "changed" whole.
func TestResultsChangedSeenAtEveryWidth(t *testing.T) {
	w, s := rcSearch(t)
	d := rcDoc(t, w, "b.go")
	was := rcHash(d)
	rcWrite(t, w, "b.go", "beta written by an agent\n")
	rcAsked(t, w, s, rcMoved(d, was))
	w.msgAt = time.Now().Add(-msgFor - time.Hour) // the search's passing note lapsed: the key line is its own
	shown := 0
	for x := 2400; x >= minPane; x -= 7 {
		s.size = port.Point{X: float32(x), Y: 900}
		s.frame()
		for p := paneLeft; p <= paneRight; p++ {
			sd := w.sideOf(p)
			if sd == nil || sd.cur == nil || sd.cur.kind != kindResults || !visible(w.lay.body[p]) {
				continue
			}
			if (float32(x)-2*w.th.Space.Side)*0.55 < w.width("changed") {
				continue // narrower than the key line's room for a carried word (paintHint): every warning is cut there
			}
			shown++
			if !rcSignPainted(s) {
				t.Fatalf("width %d: the results are shown and their header has no sign:\n%s", x, rcHead(s))
			}
		}
	}
	if shown == 0 {
		t.Fatal("premise: the results tab never shown")
	}
}
