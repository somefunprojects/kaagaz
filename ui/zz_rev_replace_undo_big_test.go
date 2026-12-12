package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"

	"github.com/somefunprojects/kaagaz/port"
)

// BIG. Replace all in a 10 MB file (218k matches), then cmd-Z: the
// person's undo of the replace all (R52: the first press shows, the second
// undoes) and the redo each answer in a frame's time, as the replace all
// does (under 200 ms). Each press and the frame after it are timed.
func TestZZRevReplaceUndoBigInTime(t *testing.T) {
	loadbudget.Watch(t)
	line := "a quick fox, a lazy dog and a Needle sit by it.\n"
	text := strings.Repeat(line, 10<<20/len(line))
	w, s := newFind(t, map[string]string{"a.go": text})
	s.openRepl("needle", "pin")
	s.replAll()
	s.press(port.KeyEscape, 0)
	s.frame()
	s.frame()
	for _, step := range []struct {
		what string
		do   func()
	}{
		{"undo (shows)", func() { s.chord('z', 0) }},
		{"frame after it", s.frame},
		{"undo", func() { s.chord('z', 0) }},
		{"frame after it", s.frame},
		{"redo (shows)", func() { s.chord('z', port.ModShift) }},
		{"frame after it", s.frame},
		{"redo", func() { s.chord('z', port.ModShift) }},
		{"frame after it", s.frame},
	} {
		t0 := time.Now()
		step.do()
		if d := time.Since(t0); d > loadbudget.Budget(200*time.Millisecond) {
			t.Errorf("%s took %v", step.what, d)
		}
	}
	if strings.Contains(w.Text(), "Needle") {
		t.Fatal("redo did not bring the replace all back")
	}
}
