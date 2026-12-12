package giosurface

import (
	"testing"

	"gioui.org/io/key"

	"github.com/somefunprojects/kaagaz/port"
)

// Gio's ModShortcut is ModCtrl off Apple platforms; testing it as well as
// ModCtrl reported Linux's Ctrl as Ctrl+Cmd, so "cmd-z" never matched there.
// The table names physical keys only, so it means the same on any build OS.
func TestMapModsPerOS(t *testing.T) {
	const (
		shift = port.ModShift
		ctrl  = port.ModCtrl
		alt   = port.ModAlt
		cmd   = port.ModCmd
	)
	cases := []struct {
		goos string
		in   key.Modifiers
		want port.Mods
	}{
		{"darwin", 0, 0},
		{"darwin", key.ModCommand, cmd},
		{"darwin", key.ModCtrl, ctrl},
		{"darwin", key.ModCtrl | key.ModCommand, ctrl | cmd},
		{"darwin", key.ModShift | key.ModAlt, shift | alt},
		{"darwin", key.ModCommand | key.ModShift, cmd | shift},
		{"ios", key.ModCommand, cmd},
		{"ios", key.ModCtrl, ctrl},
		{"linux", 0, 0},
		{"linux", key.ModCtrl, cmd},
		{"linux", key.ModCtrl | key.ModShift, cmd | shift},
		{"linux", key.ModSuper, ctrl},
		{"linux", key.ModCtrl | key.ModSuper, cmd | ctrl},
		{"linux", key.ModShift | key.ModAlt, shift | alt},
		{"windows", key.ModCtrl, cmd},
		{"windows", key.ModSuper, ctrl},
		{"windows", key.ModAlt | key.ModCtrl, alt | cmd},
		{"freebsd", key.ModCtrl, cmd},
		{"js", key.ModCommand, cmd},
		{"js", key.ModCtrl, cmd},
	}
	for _, c := range cases {
		if got := mapModsFor(c.goos, c.in); got != c.want {
			t.Errorf("mapModsFor(%s, %v) = %b; want %b", c.goos, c.in, got, c.want)
		}
	}
}

// The build's own ModShortcut, whatever it aliases, is the port's primary
// modifier and nothing else: the Linux bug was exactly an extra ModCtrl.
func TestMapModsShortcutIsPrimaryOnly(t *testing.T) {
	if got := mapMods(key.ModShortcut); got != port.ModCmd {
		t.Errorf("mapMods(ModShortcut) = %b; want ModCmd only", got)
	}
}

// A host's shortcut names physical keys; HostMods gives the port's mods the
// view delivers for the same keys held (embed's Config.HostKeys).
func TestHostModsFollowTheViewsMapping(t *testing.T) {
	for _, c := range []struct {
		goos                   string
		shift, ctrl, alt, logo bool
		want                   port.Mods
	}{
		{"darwin", false, true, false, false, port.ModCtrl},
		{"darwin", false, false, false, true, port.ModCmd},
		{"darwin", true, false, true, true, port.ModShift | port.ModAlt | port.ModCmd},
		{"linux", false, true, false, false, port.ModCmd},
		{"linux", false, false, false, true, port.ModCtrl},
		{"windows", true, true, false, false, port.ModShift | port.ModCmd},
	} {
		if got := hostModsFor(c.goos, c.shift, c.ctrl, c.alt, c.logo); got != c.want {
			t.Errorf("hostModsFor(%s, shift=%v ctrl=%v alt=%v logo=%v) = %b; want %b", c.goos, c.shift, c.ctrl, c.alt, c.logo, got, c.want)
		}
	}
}
