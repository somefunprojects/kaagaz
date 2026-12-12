package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// The held key is never a lock: after cmd-enter closed the comment box, a
// different key, a press or typed text ends the hold, and enter then
// breaks the line; modifiers pressed and let go in any order keep it held.
func TestHeldKeyNeverLocksOut(t *testing.T) {
	for _, end := range []string{"other key", "click", "typed", "key-up"} {
		t.Run(end, func(t *testing.T) {
			w := keymapWorkspace(t, nil)
			s := newSurface(t, w)
			s.settle()
			if err := s.driver().GoTo("Point"); err != nil {
				t.Fatal(err)
			}
			w.Run(s.h, CmdComment)
			s.settle()
			s.driver().Type("say why")
			w.Event(s.h, port.KeyEvent{Key: port.KeyEnter, Mods: port.ModCmd})
			s.settle()
			if w.comp != nil {
				t.Fatal("premise: the box did not close")
			}
			text := w.cur.ed.Text()
			for _, m := range []port.Mods{port.ModCmd | port.ModShift, port.ModShift, 0} { // shift down, cmd let go, shift let go
				w.Event(s.h, port.KeyEvent{Key: port.KeyEnter, Mods: m, Repeat: true})
				s.frame()
			}
			if w.cur.ed.Text() != text {
				t.Fatal("a held enter, its modifiers let go one by one, edited the file")
			}
			switch end {
			case "other key":
				w.Event(s.h, port.KeyEvent{Key: port.KeyRight})
			case "click":
				w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: port.Point{X: 300, Y: 200}, Clicks: 1})
				w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: port.Point{X: 300, Y: 200}})
			case "typed":
				s.driver().Type("z")
			case "key-up":
				w.Event(s.h, port.KeyRelease{Key: port.KeyEnter})
			}
			s.settle()
			before := strings.Count(w.cur.ed.Text(), "\n")
			w.Event(s.h, port.KeyEvent{Key: port.KeyEnter})
			s.settle()
			if strings.Count(w.cur.ed.Text(), "\n") != before+1 {
				t.Errorf("after %s, enter did not break the line", end)
			}
		})
	}
}

// The physical-key rule's version of the superseded
// TestZZRev9CmdEnterClosingABoxEatsTheNextEnter: shift-enter closes go to
// line; a real keyboard sends enter's key-up (macOS drops key-ups only for
// cmd chords); the deliberate enter after it breaks the line.
func TestHeldShiftEnterThenKeyUpThenEnterTypes(t *testing.T) {
	w, s := newTabs(t, "a.go", "b.go")
	s.key("ctrl-G")
	s.typePrompt("2")
	s.press(port.KeyEnter, port.ModShift)
	s.settle()
	if w.inp != nil {
		t.Fatal("shift-enter did not go")
	}
	w.Event(s.h, port.KeyRelease{Key: port.KeyEnter})
	s.press(port.KeyEnter, 0)
	w.Event(s.h, port.KeyRelease{Key: port.KeyEnter})
	s.settle()
	if got := zzr9Text(w.cur); strings.Count(got, "\n") != 3 {
		t.Fatalf("the enter after shift-enter closed go to line (key-up between) typed nothing: %q", got)
	}
}
