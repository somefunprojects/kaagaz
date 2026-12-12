//go:build darwin && !ios

package giosurface

import "testing"

// Every Cmd chord reaches Gio as a key press, without a display
// (cmdchord_darwin.m): the probe view answers like AppKit's text input
// system does for Gio's view, silent for a Cmd-Option chord.
func TestCmdChordGetsOneCommand(t *testing.T) {
	const (
		shift  = 1 << 17
		option = 1 << 19
		cmd    = 1 << 20
	)
	// Without the fix: the rig reproduces the loss (the guest's trace).
	if c, _, _ := chordProbe(false, 8, "ç", cmd|option, false); c != 0 {
		t.Fatalf("rig: a Cmd-Option chord got %d doCommandBySelector: without the fix, want 0 (the text input system's silence)", c)
	}
	for _, k := range []struct {
		name          string
		code          uint16
		chars         string
		mods          uint64
		marked        bool
		cmds, inserts int
	}{
		{"cmd-alt-C: silent, gets one", 8, "ç", cmd | option, false, 1, 0},
		{"cmd-alt-shift-C: silent, gets one", 8, "Ç", cmd | option | shift, false, 1, 0},
		{"cmd-S: answered, no second", 1, "s", cmd, false, 1, 0},
		{"plain c: text, no command", 8, "c", 0, false, 0, 1},
		{"option-c: text, no command", 8, "ç", option, false, 0, 1},
		{"cmd-alt-C while composing: the input method's", 8, "ç", cmd | option, true, 0, 0},
	} {
		c, ins, ok := chordProbe(true, k.code, k.chars, k.mods, k.marked)
		if !ok {
			t.Fatalf("%s: the fix did not install on the probe class", k.name)
		}
		if c != k.cmds || ins != k.inserts {
			t.Errorf("%s: doCommandBySelector: %d, insertText: %d; want %d, %d", k.name, c, ins, k.cmds, k.inserts)
		}
	}
}
