package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// The comment box's send key is held past its repeat delay, and the person
// lets go of cmd (ctrl off macOS) a moment before enter: the physical key
// still held keeps repeating, now as a plain enter (X11, Windows and macOS
// repeat the held key with the modifiers now down; Gio sends no stroke for
// a modifier alone, and enter's key-up only comes when enter is let go).
// That is the same key held through the close, not another key: its
// repeats must not put blank lines into the file.
func TestZZRevHeldSendKeyThenCmdLetGoTypesNewlines(t *testing.T) {
	for _, tc := range boxKeymaps(t) {
		t.Run(tc.name, func(t *testing.T) {
			w := keymapWorkspace(t, tc.km)
			s := newSurface(t, w)
			s.settle()
			if err := s.driver().GoTo("Point"); err != nil {
				t.Fatal(err)
			}
			text := w.cur.ed.Text()
			w.Run(s.h, CmdComment)
			s.settle()
			s.driver().Type("say why")
			press(t, w, s.h, "cmd-enter")
			s.settle()
			if w.comp != nil {
				t.Fatal("premise: cmd-enter did not send and close the box")
			}
			w.Event(s.h, port.KeyEvent{Key: port.KeyEnter, Mods: port.ModCmd, Repeat: true})
			// cmd let go; enter still down and repeating
			for range 3 {
				w.Event(s.h, port.KeyEvent{Key: port.KeyEnter, Repeat: true})
				s.frame()
			}
			s.settle()
			if got := w.cur.ed.Text(); got != text {
				t.Errorf("held enter, cmd let go first, changed the file: %d bytes were %d", len(got), len(text))
			}
		})
	}
}
