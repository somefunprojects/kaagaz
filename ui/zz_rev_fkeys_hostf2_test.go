package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// In a host (embed: Config.Keys set, no Poke) F2 is the VS Code preset's
// "rename" key, pressed all day. No command here binds it, so by the
// promise it does nothing; it says "no stand-in agent here" in the strip
// instead (frame.go's demo poke, meant for dt's window only). With capture
// on, the jetbrains preset's own F2 (next comment) gives way to the
// standalone keys and does the same.
func TestZZRevHostUnboundF2SaysNothing(t *testing.T) {
	vs := PresetKeymap(PresetVSCode)
	jb := PresetKeymap(PresetJetBrains)
	for _, c := range []struct {
		name    string
		km      *Keymap
		capture bool
	}{{"vscode", &vs, false}, {"jetbrains capture", &jb, true}} {
		for _, m := range []port.Mods{0, port.ModShift, port.ModAlt, port.ModCmd} {
			t.Run(c.name+"/"+KeyString(port.Stroke{Key: port.KeyF2, Mods: m}), func(t *testing.T) {
				w := keymapWorkspace(t, c.km)
				w.SetCapture(c.capture)
				s := newSurface(t, w)
				s.settle()
				if w.keymap().Command(port.Stroke{Key: port.KeyF2, Mods: m}) != "" {
					t.Skip("bound")
				}
				w.msg = ""
				s.press(port.KeyF2, m)
				if w.msg != "" {
					t.Fatalf("an F-key no command binds, in a host: the strip says %q", w.msg)
				}
			})
		}
	}
}
