package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// A held cmd-enter in the box: the first press adds and sends and closes
// the box; its repeats (no key-up between, macOS sends none for cmd chords)
// must not reach the file behind (as a held plain enter is eaten: enterHeld).
func TestZZRevBoxHeldCmdEnterLeavesFile(t *testing.T) {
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
			for i := 0; i < 3; i++ { // the repeats, before and after the next frame
				ks := key(t, "cmd-enter")
				w.Event(s.h, port.KeyEvent{Key: ks.Key, Mods: ks.Mods, Repeat: i > 0})
				s.frame()
			}
			s.settle()
			if got := w.cur.ed.Text(); got != text {
				t.Errorf("held cmd-enter changed the file:\n%q\nwas\n%q", got, text)
			}
			if sum := w.Summary(); sum.Sent > 1 {
				t.Errorf("sent %d times: %+v", sum.Sent, sum)
			}
		})
	}
}
