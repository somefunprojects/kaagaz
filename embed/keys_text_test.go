package embed

import (
	"strings"
	"testing"
)

// A host binds the text's own bindable commands by id, through the same
// Bind (embed passes them to ui.HostKeymap); an essential one, or a key the
// other kind holds, is refused; Lost is the JetBrains table's essentials.
func TestKeymapBindsTextCommands(t *testing.T) {
	root := localRoot(t)
	ok := Keymap{Preset: PresetJetBrains, Bind: map[string][]string{"select.addNextOccurrence": {"cmd-alt-shift-D"}, "edit.indent": {}}}
	ed, err := newEditor(Options{Root: root, Keymap: ok}, (&fakeMaker{}).make)
	if err != nil {
		t.Fatal(err)
	}
	closeOK(t, ed)
	<-ed.Done()
	for _, bind := range []map[string][]string{
		{"edit.undo": {"cmd-U"}},   // essential
		{"edit.indent": {"cmd-F"}}, // find's
		{CmdComment: {"ctrl-G"}},   // JetBrains' add next occurrence
		{"edit.indent": {"cmd-Z"}}, // undo
		{"no.such": {"cmd-U"}},
	} {
		if _, err := newEditor(Options{Root: root, Keymap: Keymap{Preset: PresetJetBrains, Bind: bind}}, (&fakeMaker{}).make); err == nil || !strings.Contains(err.Error(), "keymap") {
			t.Errorf("Bind %v: %v", bind, err)
		}
	}
}
