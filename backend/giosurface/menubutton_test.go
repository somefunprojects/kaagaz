package giosurface

import (
	"testing"

	"gioui.org/io/pointer"

	"github.com/somefunprojects/kaagaz/port"
)

// A ctrl-click on macOS is the secondary button's (the right-click menu,
// ui menu.go); elsewhere ctrl-click is the shortcut key's (cmd-click).
func TestPressButtonCtrlClickOnMac(t *testing.T) {
	for _, c := range []struct {
		goos string
		b    pointer.Buttons
		m    port.Mods
		want port.PointerButton
	}{
		{"darwin", pointer.ButtonPrimary, port.ModCtrl, port.ButtonSecondary},
		{"darwin", pointer.ButtonPrimary, port.ModCtrl | port.ModShift, port.ButtonPrimary},
		{"darwin", pointer.ButtonPrimary, port.ModCmd, port.ButtonPrimary},
		{"darwin", pointer.ButtonSecondary, 0, port.ButtonSecondary},
		{"linux", pointer.ButtonPrimary, port.ModCtrl, port.ButtonPrimary},
		{"linux", pointer.ButtonSecondary, 0, port.ButtonSecondary},
		{"windows", pointer.ButtonTertiary, 0, port.ButtonTertiary},
	} {
		if got := pressButton(c.goos, c.b, c.m); got != c.want {
			t.Errorf("%s %v %v: %v, want %v", c.goos, c.b, c.m, got, c.want)
		}
	}
}
