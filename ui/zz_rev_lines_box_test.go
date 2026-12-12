package ui

import (
	"testing"
)

// The brief: the comment box never gets a line inserted by the line
// commands, and the file under it is never written by a key pressed in the
// box. JetBrains: cmd-alt-C opens the box, then cmd-alt-enter / cmd-D.
func TestZZRevLinesCommentBoxKeys(t *testing.T) {
	for _, k := range []string{"cmd-alt-enter", "cmd-d", "alt-shift-down", "cmd-backspace"} {
		t.Run(k, func(t *testing.T) {
			km := PresetKeymap(PresetJetBrains)
			w := keymapWorkspace(t, &km)
			s := newSurface(t, w)
			s.settle()
			file := w.Document().Buf.Snapshot().Text().String()
			press(t, w, s.h, "ctrl-alt-C")
			s.settle()
			if w.comp == nil {
				t.Fatalf("premise: no box: %q", w.Message())
			}
			s.driver().Type("hello")
			s.settle()
			press(t, w, s.h, k)
			s.settle()
			if w.comp == nil {
				t.Fatalf("%s closed the box", k)
			}
			if got := w.Document().Buf.Snapshot().Text().String(); got != file {
				t.Errorf("%s in the comment box changed the file", k)
			}
		})
	}
}
