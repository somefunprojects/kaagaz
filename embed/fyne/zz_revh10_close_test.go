package fyneembed

import (
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/test"

	"github.com/somefunprojects/kaagaz/embed"
)

// rev-h10: Pane.Close with a key held (the view reports its repeats and its
// release after the close): a host Shortcut is not taken for the host (the
// native layer would hand it to Fyne, whose shortcut is the host's
// callback), HostKey is not asked, and the view's late focus reports reach
// neither the host's OnFocus nor its OnFocusOut.
func TestRevH10PaneCloseWithKeyHeld(t *testing.T) {
	test.NewTempApp(t)
	win := test.NewTempWindow(t, nil)
	sc := []fyne.KeyboardShortcut{&desktop.CustomShortcut{KeyName: fyne.KeyK, Modifier: fyne.KeyModifierSuper}}
	var asked, outs, focuses int
	p := newPane(win, &fakeNative{win: win}, Options{Shortcuts: sc},
		func(embed.KeyPress) bool { asked++; return true },
		func(bool) { outs++ },
		func(bool, embed.FocusCause) { focuses++ })
	p.ed = &fakeEditor{}
	cmdK := embed.KeyPress{Code: 40, Chars: "k", Mods: embed.ModCmd}
	if !p.onHostKey(cmdK) {
		t.Fatal("cmd-K is not the host's before Close")
	}
	p.Close()
	for _, k := range []embed.KeyPress{cmdK, {Code: 0, Chars: "a"}, {Code: 0, Chars: "a", Repeat: true}} {
		if p.onHostKey(k) {
			t.Errorf("%+v taken for the host after Close", k)
		}
	}
	p.viewFocus(false, embed.FocusLost)
	p.focusOut(false)
	p.hostPress()
	if asked != 0 || outs != 0 || focuses != 0 {
		t.Errorf("after Close: HostKey asked %d, OnFocusOut %d, OnFocus %d", asked, outs, focuses)
	}
}
