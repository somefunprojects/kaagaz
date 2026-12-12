package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Review (d-rev-keymap, finding 1): the presets keep off every key the
// text view binds (TestPresetsAvoidHarnessAndViewKeys), but a host's Bind
// is not checked: Bind{comment.add: cmd-Z} or {batch.send: enter} is
// accepted, and since Workspace.key runs commands before the view, undo or
// typing a newline is silently gone. New should refuse such a key, as it
// refuses a reserved one.
func TestReviewBindRefusesTheTextViewsKeys(t *testing.T) {
	for _, spec := range []string{"cmd-Z", "cmd-C", "cmd-V", "cmd-A", "enter", "backspace", "A"} {
		_, err := HostKeymap(PresetVSCode, map[string][]port.Stroke{CmdComment: {key(t, spec)}}, nil)
		if err == nil {
			t.Errorf("Bind comment.add to %s: accepted; the text view's own key is shadowed", spec)
		}
	}
}
