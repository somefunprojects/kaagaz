package embed

import (
	"runtime"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// LOW (latent until the Linux view lands). Shortcut.Mods are the physical
// modifiers (a Fyne host's KeyModifierShortcutDefault is Control off macOS,
// and embedShortcuts maps it to ModCtrl), but the workspace names keys in
// the port's terms, where off darwin physical Ctrl is port.ModCmd
// (giosurface.mapModsFor, note 11). hostKeys maps ModCtrl to port.ModCtrl
// on every OS, so a Linux host's ctrl-1 never matches the strip's "cmd-1"
// (the same physical key) and the strip offers a key the host keeps; a
// Super shortcut (port.ModCtrl there) is missed the same way.
func TestZZA43ReviewHostKeysUseThePortsModsOffDarwin(t *testing.T) {
	if runtime.GOOS == "darwin" || runtime.GOOS == "ios" {
		t.Skip("darwin: physical Cmd is port.ModCmd, Ctrl is port.ModCtrl, as hostKeys assumes")
	}
	got := hostKeys([]Shortcut{{Mods: ModCtrl, Key: "1"}})
	want := port.Stroke{Key: port.KeyRune, Rune: '1', Mods: port.ModCmd}
	if len(got) != 1 || got[0] != want {
		t.Errorf("ctrl-1 from a %s host became %+v, want %+v (the stroke the view delivers for it)", runtime.GOOS, got, want)
	}
}
