package ui

import (
	"strings"
	"testing"
)

// A host that keeps cmd-enter (Config.HostKeys): the press never reaches
// the box, so its hint line must not offer cmd-enter for add and send;
// it should name a key that works (the send key, ctrl-alt-enter).
func TestZZRevBoxHintWhenHostKeepsCmdEnter(t *testing.T) {
	for _, tc := range boxKeymaps(t) {
		if tc.km == nil {
			continue // standalone: no host
		}
		t.Run(tc.name, func(t *testing.T) {
			w := keymapWorkspace(t, tc.km, "cmd-enter")
			s := newSurface(t, w)
			s.settle()
			w.Run(s.h, CmdComment)
			s.settle()
			if w.comp == nil {
				t.Fatal("no comment box")
			}
			h := strings.Join(w.Hints(), "|")
			if strings.Contains(h, "cmd-enter add and send") {
				t.Errorf("the host keeps cmd-enter, yet the box offers it: %s", h)
			}
			if !strings.Contains(h, "ctrl-alt-enter add and send") {
				t.Errorf("the box names no working send key: %s", h)
			}
		})
	}
}
