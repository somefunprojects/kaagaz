package embed

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// A host's Bind spelt with a shifted symbol ("ctrl-alt-shift-+", "ctrl-+")
// and the stroke the view sends for that press (the base key with Shift,
// port.BaseKey) are one key: the command runs. A ctrl-alt chord of the
// JetBrains preset (agent.allow on ctrl-alt-Y) is listed as such.
func TestHostBindShiftedSymbolChord(t *testing.T) {
	root := localRoot(t)
	r := newRig(t, Options{Root: root, Keymap: Keymap{Preset: PresetJetBrains,
		Bind: map[string][]string{CmdQuickOpen: {"ctrl-alt-shift-+"}, CmdFind: {"ctrl-+"}}}})
	r.open("a.go", Lines{From: 3, To: 3})
	cs := r.ed.Commands()
	if k := keysOf(cs, CmdQuickOpen); len(k) != 1 || k[0] != "ctrl-alt-shift-=" {
		t.Errorf("quick open on %v", k)
	}
	if k := keysOf(cs, CmdAllow); len(k) != 1 || k[0] != "ctrl-alt-Y" {
		t.Errorf("jetbrains allow on %v", k)
	}
	r.press(KeyPress{Code: 24, Mods: ModCtrl | ModOption | ModShift}, port.Stroke{Key: port.KeyRune, Rune: '=', Mods: port.ModCtrl | port.ModAlt | port.ModShift})
	r.state("ctrl-alt-shift-= opens quick open", func(s State) bool { return s.Pane == "open" })
}

// A host Shortcut named by a shifted symbol ("+" with Cmd) is the key the
// view sends for that press: cmd-shift-=.
func TestShortcutShiftedSymbol(t *testing.T) {
	st, ok := Shortcut{Key: "+", Mods: ModCmd}.stroke()
	want := port.Stroke{Key: port.KeyRune, Rune: '=', Mods: hostMods(true, false, false, true)}
	if !ok || st.Key != want.Key || st.Rune != want.Rune || st.Mods != want.Mods {
		t.Errorf("Shortcut + cmd: %+v %v, want %+v", st, ok, want)
	}
	if _, ok := (Shortcut{Key: "cmd-K"}).stroke(); ok {
		t.Error("a Key with a modifier read")
	}
}
