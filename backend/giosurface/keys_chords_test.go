package giosurface

import (
	"runtime"
	"testing"

	"gioui.org/io/key"

	"github.com/somefunprojects/kaagaz/port"
)

// Every Control chord the keys table gives a command (R86: the presets'
// ctrl-alt-* and ctrl-alt-shift-*, JetBrains' ctrl-cmd-G and ctrl-M, VS
// Code's ctrl-minus) reaches the client on macOS, a shifted symbol as its
// base key with Shift (port.BaseKey); Option alone and Shift alone never
// make a chord (they type, through the input method).
func TestControlChordsReachTheClient(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS chords")
	}
	q, err := newQuitSave(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rec := &zzRecorder{Client: q.s.client}
	q.s.client = rec
	const C, A, S, M = key.ModCtrl, key.ModAlt, key.ModShift, key.ModCommand
	const c, a, s, m = port.ModCtrl, port.ModAlt, port.ModShift, port.ModCmd
	type want struct {
		k    port.Key
		r    rune
		mods port.Mods
	}
	w := func(k port.Key, x rune, mods port.Mods) want { return want{k, x, mods} }
	for _, tc := range []struct {
		name key.Name
		gm   key.Modifiers
		want want
	}{
		{"C", C | A, w(port.KeyRune, 'C', c|a)}, {"K", C | A, w(port.KeyRune, 'K', c|a)}, {"K", C | A | S, w(port.KeyRune, 'K', c|a|s)},
		{"J", C | A, w(port.KeyRune, 'J', c|a)}, {"J", C | A | S, w(port.KeyRune, 'J', c|a|s)},
		{key.NameDeleteBackward, C | A | S, w(port.KeyBackspace, 0, c|a|s)}, {key.NameReturn, C | A, w(port.KeyEnter, 0, c|a)},
		{key.NameReturn, C | A | S, w(port.KeyEnter, 0, c|a|s)}, {"L", C | A, w(port.KeyRune, 'L', c|a)}, {"E", C | A, w(port.KeyRune, 'E', c|a)},
		{key.NameDownArrow, C | A | S, w(port.KeyDown, 0, c|a|s)}, {key.NameUpArrow, C | A, w(port.KeyUp, 0, c|a)},
		{"O", C | A | S, w(port.KeyRune, 'O', c|a|s)}, {"Y", C | A, w(port.KeyRune, 'Y', c|a)}, {"N", C | A | S, w(port.KeyRune, 'N', c|a|s)},
		{"_", C | A | S, w(port.KeyRune, '-', c|a|s)}, {"+", C | A | S, w(port.KeyRune, '=', c|a|s)}, {")", C | A | S, w(port.KeyRune, '0', c|a|s)},
		{"S", C | A, w(port.KeyRune, 'S', c|a)}, {"S", C | A | S, w(port.KeyRune, 'S', c|a|s)}, {"R", C | A | S, w(port.KeyRune, 'R', c|a|s)},
		{"B", C | A, w(port.KeyRune, 'B', c|a)}, {"G", C | M, w(port.KeyRune, 'G', c|m)}, {"M", C, w(port.KeyRune, 'M', c)},
		{"-", C, w(port.KeyRune, '-', c)}, {"_", C | S, w(port.KeyRune, '-', c|s)}, {key.NameRightArrow, C | M | S, w(port.KeyRight, 0, c|m|s)},
		{"?", M | S, w(port.KeyRune, '/', m|s)}, {"?", M | A | S, w(port.KeyRune, '/', m|a|s)}, {"}", M | S, w(port.KeyRune, ']', m|s)},
	} {
		rec.got = nil
		q.router.Queue(key.Event{Name: tc.name, Modifiers: tc.gm, State: key.Press})
		q.frame()
		q.frame()
		ok := false
		for _, g := range rec.got {
			ok = ok || g.Key == tc.want.k && g.Rune == tc.want.r && g.Mods == tc.want.mods
		}
		if !ok {
			t.Errorf("%q %v: the client got %+v, want %+v", tc.name, tc.gm, rec.got, tc.want)
		}
	}
	// Option alone, Shift alone, nothing: typing, never a chord
	for _, tc := range []struct {
		name key.Name
		gm   key.Modifiers
	}{{"E", A}, {"E", A | S}, {"+", S}, {"A", 0}, {"=", A}} {
		rec.got = nil
		q.router.Queue(key.Event{Name: tc.name, Modifiers: tc.gm, State: key.Press})
		q.frame()
		q.frame()
		if len(rec.got) != 0 {
			t.Errorf("%q %v typed: the client got the chord %+v", tc.name, tc.gm, rec.got)
		}
	}
}

// One form for a chord: the stroke a backend sends for shift-= and the one
// a keymap spells match, whichever way each was named.
func TestBaseKeyNormalForm(t *testing.T) {
	for _, tc := range []struct{ in, want port.Stroke }{
		{port.Stroke{Key: port.KeyRune, Rune: '+', Mods: port.ModCtrl | port.ModShift}, port.Stroke{Key: port.KeyRune, Rune: '=', Mods: port.ModCtrl | port.ModShift}},
		{port.Stroke{Key: port.KeyRune, Rune: '+', Mods: port.ModCtrl}, port.Stroke{Key: port.KeyRune, Rune: '=', Mods: port.ModCtrl | port.ModShift}},
		{port.Stroke{Key: port.KeyRune, Rune: '"', Mods: port.ModCmd | port.ModShift}, port.Stroke{Key: port.KeyRune, Rune: '\'', Mods: port.ModCmd | port.ModShift}},
		{port.Stroke{Key: port.KeyRune, Rune: 'a', Mods: port.ModCmd}, port.Stroke{Key: port.KeyRune, Rune: 'A', Mods: port.ModCmd}},
		{port.Stroke{Key: port.KeyRune, Rune: 'é', Mods: port.ModCmd}, port.Stroke{Key: port.KeyRune, Rune: 'É', Mods: port.ModCmd}},
		{port.Stroke{Key: port.KeyEnter, Mods: port.ModShift}, port.Stroke{Key: port.KeyEnter, Mods: port.ModShift}},
	} {
		if got := port.BaseKey(tc.in); got != tc.want {
			t.Errorf("BaseKey(%+v) = %+v, want %+v", tc.in, got, tc.want)
		}
	}
	if k := chord(port.KeyRune, ')', port.ModCtrl|port.ModAlt|port.ModShift); k.Rune != '0' {
		t.Errorf("chord ctrl-alt-shift-): %+v", k)
	}
	if k := chord(port.KeyRune, ')', port.ModCtrl); k.Rune != ')' {
		t.Errorf("chord without Shift keeps its key (a layout's own): %+v", k)
	}
}
