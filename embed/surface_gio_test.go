package embed

import (
	"testing"

	"github.com/somefunprojects/kaagaz/backend/giosurface"
	"github.com/somefunprojects/kaagaz/backend/giosurface/keyhook"
)

// surface_gio.go converts keyhook's modifier set by a cast.
func TestModsMatchKeyhook(t *testing.T) {
	for _, p := range []struct {
		ours   Mods
		theirs keyhook.Mods
	}{{ModShift, keyhook.Shift}, {ModCtrl, keyhook.Ctrl}, {ModOption, keyhook.Option}, {ModCmd, keyhook.Cmd}, {ModCapsLock, keyhook.CapsLock}, {ModFn, keyhook.Fn}} {
		if Mods(p.theirs) != p.ours {
			t.Errorf("keyhook %v is %d, embed has %d", p.theirs, p.theirs, p.ours)
		}
	}
}

// embed's FocusCause is giosurface's, value for value (surface_gio.go
// converts by number).
func TestFocusCauseMatchesGiosurface(t *testing.T) {
	for _, p := range []struct {
		ours   FocusCause
		theirs giosurface.FocusCause
	}{{FocusLost, giosurface.FocusLost}, {FocusPress, giosurface.FocusPress}, {FocusHost, giosurface.FocusHost}, {FocusKeyboard, giosurface.FocusKeyboard}, {FocusReactivate, giosurface.FocusReactivate}} {
		if FocusCause(p.theirs) != p.ours || p.ours.String() != p.theirs.String() {
			t.Errorf("giosurface %v is %d, embed has %v %d", p.theirs, p.theirs, p.ours, p.ours)
		}
	}
}
