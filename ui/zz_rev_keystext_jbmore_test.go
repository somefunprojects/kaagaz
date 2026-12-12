package ui

import "testing"

// R86 beyond the keys table: JetBrains' macOS defaults give cmd-shift-up /
// cmd-shift-down to Move Statement Up / Down, cmd-up to Jump to
// Navigation Bar and cmd-down to Jump to Source. The JetBrains preset keeps
// MacKeymap's meanings (select to the document's start / end, go to it):
// a JetBrains user moving a statement selects half the file instead, and
// the next character typed replaces it. Not in the keys table nor the
// builder's brief: the front rules on the table first.
func TestZZRevKeysTextJetBrainsMoveStatementKeys(t *testing.T) {
	jb := PresetKeymap(PresetJetBrains).Text()
	for _, spec := range []string{"cmd-shift-up", "cmd-shift-down", "cmd-up", "cmd-down"} {
		if what, ok := textBound(jb, key(t, spec)); ok {
			t.Errorf("jetbrains %s is %s (JetBrains: move statement / navigation bar / jump to source)", spec, what)
		}
	}
}
