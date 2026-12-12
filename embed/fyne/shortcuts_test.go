package fyneembed

import (
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/test"

	"github.com/somefunprojects/kaagaz/embed"
)

// The pane's Shortcuts reach embed.Options.Shortcuts, so the editor's key
// strip leaves them out (the mini harness keeps Cmd-1 and Cmd-2).
func TestShortcutsReachTheKeyStrip(t *testing.T) {
	got := embedShortcuts([]fyne.KeyboardShortcut{
		&desktop.CustomShortcut{KeyName: fyne.Key2, Modifier: fyne.KeyModifierSuper},
		&desktop.CustomShortcut{KeyName: fyne.KeyReturn, Modifier: fyne.KeyModifierSuper | fyne.KeyModifierShift},
		nil,
		&desktop.CustomShortcut{KeyName: fyne.KeyK, Modifier: fyne.KeyModifierControl | fyne.KeyModifierAlt},
	})
	want := []embed.Shortcut{
		{Mods: embed.ModCmd, Key: "2"},
		{Mods: embed.ModCmd | embed.ModShift, Key: "Return"},
		{Mods: embed.ModCtrl | embed.ModOption, Key: "K"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%d: got %+v, want %+v", i, got[i], want[i])
		}
	}
}

// Capture on (embed.Editor.SetCapture): the host's Shortcuts (Piyush's
// harness keeps Cmd-K, Cmd-1..9, Cmd-Option-1..9) go to the editor; the
// host's own HostKey is still asked, told capture is on. Off: the host's.
func TestCaptureLeavesShortcutsToTheEditor(t *testing.T) {
	test.NewTempApp(t)
	win := test.NewTempWindow(t, nil)
	var sc []fyne.KeyboardShortcut
	sc = append(sc, &desktop.CustomShortcut{KeyName: fyne.KeyK, Modifier: fyne.KeyModifierSuper})
	for d := fyne.Key1; d <= fyne.Key9; d = fyne.KeyName(string(rune(d[0] + 1))) {
		sc = append(sc, &desktop.CustomShortcut{KeyName: d, Modifier: fyne.KeyModifierSuper},
			&desktop.CustomShortcut{KeyName: d, Modifier: fyne.KeyModifierSuper | fyne.KeyModifierAlt})
	}
	var capturing []bool
	p := newPane(win, &fakeNative{win: win}, Options{Shortcuts: sc},
		func(k embed.KeyPress) bool { capturing = append(capturing, k.Capturing); return false }, nil, nil)
	p.ed = &fakeEditor{}
	cmdK := embed.KeyPress{Code: 40, Chars: "k", Mods: embed.ModCmd}
	cmdOpt3 := embed.KeyPress{Code: 20, Chars: "3", Mods: embed.ModCmd | embed.ModOption}
	for _, k := range []embed.KeyPress{cmdK, cmdOpt3} {
		if !p.onHostKey(k) {
			t.Errorf("%+v: not the host's with capture off", k)
		}
		k.Capturing = true
		if p.onHostKey(k) {
			t.Errorf("%+v: the host's with capture on", k)
		}
	}
	if len(capturing) != 2 || !capturing[0] || !capturing[1] {
		t.Errorf("the host's HostKey with capture on: asked %v", capturing)
	}
}
