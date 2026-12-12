package ui

// R86: references and implementations on their editors' own keys, in each
// keymap; a stroke of each runs its command, and nothing else has it.

import (
	"testing"
)

func TestNavFKeysRunTheirCommands(t *testing.T) {
	for _, c := range []struct {
		name string
		km   Keymap
		keys map[string]string
	}{
		{"standalone", StandaloneKeymap(), map[string]string{"shift-F12": CmdReferences, "cmd-alt-B": CmdImplementations}},
		{"vscode", PresetKeymap(PresetVSCode), map[string]string{"shift-F12": CmdReferences, "cmd-F12": CmdImplementations}},
		{"jetbrains", PresetKeymap(PresetJetBrains), map[string]string{"alt-F7": CmdReferences, "cmd-alt-B": CmdImplementations}},
	} {
		for k, id := range c.keys {
			s, ok := ParseKey(k)
			if !ok {
				t.Fatalf("%s: cannot read %s", c.name, k)
			}
			if got := c.km.Command(s); got != id {
				t.Errorf("%s: %s runs %q, want %q", c.name, k, got, id)
			}
			n := 0
			for _, cmd := range Commands() {
				for _, b := range c.km.Keys(cmd.ID) {
					if SameKey(b, s) {
						n++
					}
				}
			}
			if n != 1 {
				t.Errorf("%s: %s is bound %d times", c.name, k, n)
			}
		}
	}
	// and through a window: the stroke reaches the lookup with its kind
	for k, want := range map[string]LookKind{"shift-F12": LookRefs, "cmd-alt-B": LookImpl} {
		r := newRefsRig(t, landFiles())
		r.caret("Helper")
		s, _ := ParseKey(k)
		r.w.Event(r.h, s)
		a := r.ask()
		if q := r.last(); q.Kind != want || q.Name != "Helper" {
			t.Errorf("%s asked %+v", k, q)
		}
		a.answer <- goplsHits(useA)
		r.settle()
	}
}
