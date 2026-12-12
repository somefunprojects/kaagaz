package ui

import (
	"testing"
)

// The send key (and retry) with Go to line open: the slot takes any enter,
// whatever the modifiers, as "go", so ctrl-alt-enter goes to the line and
// sends nothing, where find's slot closes and sends (find.go inputKey).
func TestZZRevFixSendKeyWithGotoSlotOpen(t *testing.T) {
	for _, tc := range []struct {
		name, gotoKey string
		km            *Keymap
	}{{"standalone", "ctrl-G", nil}, {"jetbrains", "cmd-L", ptr(PresetKeymap(PresetJetBrains))}} {
		t.Run(tc.name, func(t *testing.T) {
			w := keymapWorkspace(t, tc.km)
			s := newSurface(t, w)
			s.settle()
			if err := s.driver().GoTo("Point"); err != nil {
				t.Fatal(err)
			}
			press(t, w, s.h, "ctrl-alt-C")
			s.settle()
			s.driver().Type("a draft")
			press(t, w, s.h, "enter")
			s.settle()
			if w.Summary().Drafts != 1 {
				t.Fatalf("premise: %+v", w.Summary())
			}
			press(t, w, s.h, tc.gotoKey)
			s.settle()
			if w.inp == nil {
				t.Fatal("no Go to line")
			}
			press(t, w, s.h, "ctrl-alt-enter")
			s.settle()
			if sum := w.Summary(); sum.Sent != 1 {
				t.Errorf("ctrl-alt-enter with Go to line open sent nothing: %+v", sum)
			}
		})
	}
}
