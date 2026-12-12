package embed

import (
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// A host that keeps F12 (and the jetbrains preset's F4, its jump to
// source: mb.enterFile) keeps them: Bind on F12 is refused, the preset's
// F4 is dropped; Bind's F-keys reach their commands, spelled as the key
// strip spells them. Capture on: F12 is the editor's (the definition key
// of dt's VS Code keys: on no name it does nothing, the pane stays).
func TestFKeysHostKeepsItsOwn(t *testing.T) {
	root := localRoot(t)
	sc := append(harnessShortcuts(), Shortcut{Key: "F12"}, Shortcut{Key: "F4"})
	if _, err := newEditor(Options{Root: root, Shortcuts: sc, Keymap: Keymap{Bind: map[string][]string{CmdFind: {"F12"}}}},
		(&fakeMaker{}).make); err == nil || !strings.Contains(err.Error(), "host keeps") {
		t.Fatalf("Bind on the host's F12: %v", err)
	}
	var took atomic.Int32
	hostKey := func(k KeyPress) bool { // F12 is key code 111, F4 118; no modifiers
		if !k.Capturing && k.Mods == 0 && (k.Code == 111 || k.Code == 118) {
			took.Add(1)
			return true
		}
		return false
	}
	r := newRig(t, Options{Root: root, Shortcuts: sc, HostKey: hostKey, Keymap: Keymap{Preset: PresetJetBrains,
		Bind: map[string][]string{CmdQuickOpen: {"shift-F12", "cmd-alt-F7"}}}})
	r.open("a.go", Lines{From: 3, To: 3})
	cs := r.ed.Commands()
	if k := keysOf(cs, CmdQuickOpen); !slices.Equal(k, []string{"shift-F12", "cmd-alt-F7"}) {
		t.Errorf("quick open on %v", k)
	}
	if k := keysOf(cs, CmdMbEnter); len(k) != 0 {
		t.Errorf("mb.enterFile on %v: the host keeps F4", k)
	}
	if k := keysOf(cs, CmdCommentNext); !slices.Equal(k, []string{"ctrl-alt-J"}) {
		t.Errorf("comment.next on %v", k)
	}
	r.press(KeyPress{Code: 111}, port.Stroke{Key: port.KeyF12})
	if took.Load() != 1 {
		t.Fatal("F12 did not reach the host")
	}
	r.press(KeyPress{Code: 111, Mods: ModShift}, port.Stroke{Key: port.KeyF12, Mods: port.ModShift})
	r.state("shift-F12 opens quick open", func(s State) bool { return s.Pane == "open" })
	r.sf.key(port.KeyEscape, 0)
	r.state("closed", func(s State) bool { return s.Pane == "file" })

	r.ed.SetCapture(true)
	r.press(KeyPress{Code: 111}, port.Stroke{Key: port.KeyF12})
	r.settle()
	if took.Load() != 1 || r.ed.State().Pane != "file" {
		t.Fatalf("capture: F12 took %d, pane %s", took.Load(), r.ed.State().Pane)
	}
	r.ed.SetCapture(false)
	r.press(KeyPress{Code: 111}, port.Stroke{Key: port.KeyF12})
	if took.Load() != 2 {
		t.Fatal("capture off: F12 is not the host's again")
	}
}
