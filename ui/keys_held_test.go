package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Any key that closes a box is held a moment: its repeats do nothing
// outside the box until another key (or a press, or its key-up), whichever
// key it was: the send key, esc (a box with a selection in the file behind
// it), a slot's enter.
func TestKeyThatClosedABoxIsHeld(t *testing.T) {
	for _, spec := range []string{"ctrl-alt-enter", "cmd-enter", "esc"} {
		t.Run(spec, func(t *testing.T) {
			km, err := HostKeymap(PresetVSCode, map[string][]port.Stroke{"edit.indent": {key(t, "cmd-enter")}}, nil)
			if err != nil {
				t.Fatal(err)
			}
			w := keymapWorkspace(t, &km)
			s := newSurface(t, w)
			s.settle()
			if err := s.driver().GoTo("Point"); err != nil {
				t.Fatal(err)
			}
			text := w.cur.ed.Text()
			w.Run(s.h, CmdComment)
			s.settle()
			s.driver().Type("why")
			press(t, w, s.h, spec)
			for range 3 {
				ks := key(t, spec)
				w.Event(s.h, port.KeyEvent{Key: ks.Key, Rune: ks.Rune, Mods: ks.Mods, Repeat: true})
				s.frame()
			}
			if w.comp != nil {
				t.Fatal("the box is open again")
			}
			if w.cur.ed.Text() != text || w.Summary().Sent > 1 {
				t.Errorf("held %s: file changed %v, %+v", spec, w.cur.ed.Text() != text, w.Summary())
			}
			// another key ends it: the key acts again
			press(t, w, s.h, "right")
			press(t, w, s.h, "cmd-enter")
			s.settle()
			if w.cur.ed.Text() == text {
				t.Error("cmd-enter after another key did not reach the text (indent)")
			}
		})
	}
}

// A slot's enter (go to line) held: the repeats do not reach the file.
func TestSlotEnterHeld(t *testing.T) {
	w := keymapWorkspace(t, nil)
	s := newSurface(t, w)
	s.settle()
	text := w.cur.ed.Text()
	press(t, w, s.h, "ctrl-G")
	s.driver().Type("3")
	press(t, w, s.h, "enter")
	for range 3 {
		w.Event(s.h, port.KeyEvent{Key: port.KeyEnter, Repeat: true})
		s.frame()
	}
	if w.cur.ed.Text() != text {
		t.Error("held enter typed into the file after Go to line")
	}
}
