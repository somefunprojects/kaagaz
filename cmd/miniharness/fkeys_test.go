package main

import (
	"strings"
	"testing"

	"fyne.io/fyne/v2"
)

// The harness keeps no F-key: F1..F12 with any modifiers (F12, shift-F12)
// go to the editor (embed/fyne's TestFKeysHostOrEditor: a pane's host
// shortcut on an F-key is the host's, every other F-key the editor's).
func TestHarnessKeepsNoFKey(t *testing.T) {
	toTerm, toEditor, palette, others := reservedShortcuts()
	for _, s := range append([]fyne.KeyboardShortcut{toTerm, toEditor, palette}, others...) {
		if k := string(s.Key()); strings.HasPrefix(k, "F") && len(k) > 1 {
			t.Errorf("the harness keeps %s", s.ShortcutName())
		}
	}
}
