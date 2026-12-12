package giosurface

import (
	"runtime"
	"testing"

	"gioui.org/io/key"

	"github.com/somefunprojects/kaagaz/port"
)

// Second review of keys-text at 4d6597a1 (R86 presets).
//
// The presets put text commands on Control chords without Command: VS Code
// overwrite in place on ctrl-alt-S, both presets' save over a changed file
// on ctrl-alt-shift-S, JetBrains' agent.allow on ctrl-alt-Y, and dt -keys
// jetbrains' size keys on ctrl-alt-shift-= / minus / 0. On macOS the
// surface asks Gio only for chords that hold the shortcut key (Command),
// plus ctrl-G (gio.go drain: shortcutKeys Required ModShortcut). A
// Control-Option chord matches no filter: the press never reaches the
// client, and the key the strip and the keys list name does nothing.
//
// AppKit names a key with Shift held by its shifted character
// (charactersIgnoringModifiers keeps Shift: shift-= is "+", shift-minus
// "_", shift-0 ")"; see zz_rev3close_test.go's "}"), so the size keys
// would arrive as ctrl-alt-shift-"+" even if a filter took them, and the
// keymap's ctrl-alt-shift-= would still not match.
func TestZZRev2KeysTextCtrlAltChordsReachTheClient(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS chords")
	}
	q, err := newQuitSave(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rec := &zzRecorder{Client: q.s.client}
	q.s.client = rec
	for _, c := range []struct {
		what string
		gio  key.Event
		want port.Stroke
	}{
		// the rig can tell: these two do reach the client
		{"control: ctrl-G", key.Event{Name: "G", Modifiers: key.ModCtrl}, port.Stroke{Key: port.KeyRune, Rune: 'G', Mods: port.ModCtrl}},
		{"control: cmd-alt-S", key.Event{Name: "S", Modifiers: key.ModCommand | key.ModAlt}, port.Stroke{Key: port.KeyRune, Rune: 'S', Mods: port.ModCmd | port.ModAlt}},
		{"vscode overwrite in place ctrl-alt-S", key.Event{Name: "S", Modifiers: key.ModCtrl | key.ModAlt}, port.Stroke{Key: port.KeyRune, Rune: 'S', Mods: port.ModCtrl | port.ModAlt}},
		{"save over a changed file ctrl-alt-shift-S", key.Event{Name: "S", Modifiers: key.ModCtrl | key.ModAlt | key.ModShift}, port.Stroke{Key: port.KeyRune, Rune: 'S', Mods: port.ModCtrl | port.ModAlt | port.ModShift}},
		{"jetbrains agent.allow ctrl-alt-Y", key.Event{Name: "Y", Modifiers: key.ModCtrl | key.ModAlt}, port.Stroke{Key: port.KeyRune, Rune: 'Y', Mods: port.ModCtrl | port.ModAlt}},
		{"dt -keys jetbrains larger ctrl-alt-shift-=", key.Event{Name: "+", Modifiers: key.ModCtrl | key.ModAlt | key.ModShift}, port.Stroke{Key: port.KeyRune, Rune: '=', Mods: port.ModCtrl | port.ModAlt | port.ModShift}},
		{"dt -keys jetbrains smaller ctrl-alt-shift-minus", key.Event{Name: "_", Modifiers: key.ModCtrl | key.ModAlt | key.ModShift}, port.Stroke{Key: port.KeyRune, Rune: '-', Mods: port.ModCtrl | port.ModAlt | port.ModShift}},
		{"dt -keys jetbrains start size ctrl-alt-shift-0", key.Event{Name: ")", Modifiers: key.ModCtrl | key.ModAlt | key.ModShift}, port.Stroke{Key: port.KeyRune, Rune: '0', Mods: port.ModCtrl | port.ModAlt | port.ModShift}},
	} {
		rec.got = nil
		ev := c.gio
		ev.State = key.Press
		q.router.Queue(ev)
		q.frame()
		q.frame()
		found := false
		for _, s := range rec.got {
			found = found || s.Key == c.want.Key && s.Rune == c.want.Rune && s.Mods == c.want.Mods
		}
		if !found {
			t.Errorf("%s: pressed on macOS, the client got %+v (the key does nothing)", c.what, rec.got)
		}
	}
}
