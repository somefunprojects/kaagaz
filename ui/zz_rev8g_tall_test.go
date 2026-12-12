package ui

// rev8-fl12-g (eighth fresh reviewer of job G, R84): the comment key acts
// only when every line of the selection was painted in the latest frame. A
// selection taller than the pane (a whole function, cmd-A "this file")
// never is: the key says "press again", which can never work (pressing
// the key again then says "press a code line first", and a press on code
// drops the selection). A refusal must say what to do (R84); here what it
// says leads nowhere, and a comment on a range taller than the pane cannot
// be made at all.

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

func TestZZRev8gSelectionTallerThanThePane(t *testing.T) {
	for name, sel := range map[string]func(w *Workspace, s *surface){
		"cmd-A": func(w *Workspace, s *surface) { s.driver().Chord('A', 0) },
		"shift-down past the bottom": func(w *Workspace, s *surface) {
			s.driver().Keys(port.KeyDown, port.ModShift, 120)
		},
	} {
		t.Run(name, func(t *testing.T) {
			w, _, s := gatedWorkspace(t, rev3gFiles())
			w.Event(s.h, port.FocusEvent{Focused: true})
			s.settle()
			w.cur.ed.SelectRange(s.h, 0, 0)
			s.settle()
			sel(w, s)
			s.settle()
			if m := w.cur.ed.Selections().Main(); m.To()-m.From() < 1000 {
				t.Fatalf("no tall selection: %v", m)
			}
			var said []string
			for range 3 {
				s.driver().Chord('K', 0)
				s.settle()
				if w.comp != nil {
					return // the box: fine
				}
				said = append(said, w.Message())
			}
			if strings.Contains(said[0], "press again") {
				t.Errorf("BIG: %s, then cmd-K three times: no box, and the refusal says to press again: %q", name, said)
			}
		})
	}
}
