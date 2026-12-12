package fyneembed

import (
	"testing"

	"fyne.io/fyne/v2"

	"github.com/somefunprojects/kaagaz/embed"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
)

// macOS key codes of F1..F12.
var fCodes = [12]uint16{122, 120, 99, 118, 96, 97, 98, 100, 101, 109, 103, 111}

// An F-key the host keeps is the host's, with its modifiers only; every
// other F-key goes to the editor; the shortcut reads as the editor's key
// strip names it (so the strip and the keymap leave it out).
func TestFKeysHostOrEditor(t *testing.T) {
	names := [12]fyne.KeyName{fyne.KeyF1, fyne.KeyF2, fyne.KeyF3, fyne.KeyF4, fyne.KeyF5, fyne.KeyF6,
		fyne.KeyF7, fyne.KeyF8, fyne.KeyF9, fyne.KeyF10, fyne.KeyF11, fyne.KeyF12}
	for i, code := range fCodes {
		if n := keyName(embed.KeyPress{Code: code}); n != names[i] {
			t.Errorf("code %d: %q, want %q", code, n, names[i])
		}
	}
	f12 := &customShortcut{fyne.KeyF12, 0}
	altF7 := &customShortcut{fyne.KeyF7, fyne.KeyModifierAlt}
	keep := shortcuts{f12, altF7}
	for _, c := range []struct {
		k    embed.KeyPress
		want bool
	}{
		{embed.KeyPress{Code: 111}, true},
		{embed.KeyPress{Code: 111, Mods: embed.ModFn}, true},
		{embed.KeyPress{Code: 111, Mods: embed.ModShift}, false}, // shift-F12: the editor's
		{embed.KeyPress{Code: 111, Mods: embed.ModCmd}, false},
		{embed.KeyPress{Code: 98, Mods: embed.ModOption}, true},
		{embed.KeyPress{Code: 98}, false},
		{embed.KeyPress{Code: 103}, false}, // F11 is not F1 or F12
		{embed.KeyPress{Code: 122}, false},
	} {
		if got := keep.match(c.k); got != c.want {
			t.Errorf("%+v: host keeps %v, want %v", c.k, got, c.want)
		}
	}
	for _, code := range fCodes {
		for _, m := range []embed.Mods{0, embed.ModShift, embed.ModCmd, embed.ModOption} {
			if (shortcuts{}).match(embed.KeyPress{Code: code, Mods: m}) {
				t.Errorf("no shortcuts: code %d %v matched", code, m)
			}
		}
	}
	for i, sc := range embedShortcuts([]fyne.KeyboardShortcut{f12, altF7, &customShortcut{fyne.KeyF12, fyne.KeyModifierShift}}) {
		want := []port.Stroke{{Key: port.KeyF12}, {Key: port.KeyF7, Mods: port.ModAlt}, {Key: port.KeyF12, Mods: port.ModShift}}[i]
		st, ok := ui.ParseKey(sc.Key)
		if !ok || st.Key != want.Key {
			t.Errorf("shortcut %+v reads %+v %v", sc, st, ok)
		}
	}
}
