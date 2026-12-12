package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Find is open over the third of three tabs; the person presses cmd-W: the
// box goes as esc, then the tab closes, once. A letter typed into the box
// just before (rollover) is let go while cmd is still down, so its key-up
// arrives (KeyRelease of another rune). That is not cmd-W's key-up: cmd-W's
// repeats (no key-up for a cmd chord on macOS) must still do nothing, not
// close the next tabs.
func TestZZRevHeldOtherRuneKeyUpEndsHold(t *testing.T) {
	km := PresetKeymap(PresetVSCode)
	w := keymapWorkspace(t, &km)
	s := newSurface(t, w)
	s.settle()
	for _, p := range []string{"port/port.go", "README.md"} {
		_ = w.Open(s.h, p, nil)
		s.settle()
	}
	tabs := len(w.tabs)
	if tabs < 2 {
		t.Skipf("premise: %d tabs", tabs)
	}
	w.Run(s.h, CmdFind)
	s.settle()
	s.driver().Type("a")
	press(t, w, s.h, "cmd-W")
	s.settle()
	if w.inp != nil {
		t.Fatal("premise: cmd-W did not close find")
	}
	after := len(w.tabs)
	w.Event(s.h, port.KeyRelease{Key: port.KeyRune, Rune: 'A'}) // the 'a' typed before, let go now
	for range 3 {
		w.Event(s.h, port.KeyEvent{Key: port.KeyRune, Rune: 'W', Mods: port.ModCmd, Repeat: true})
		s.frame()
	}
	if got := len(w.tabs); got != after {
		t.Errorf("held cmd-W closed more tabs after another letter's key-up: %d tabs, %d after the press, %d before", got, after, tabs)
	}
}
