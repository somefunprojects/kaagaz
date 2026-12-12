// This file wires embed to the real native view, giosurface.NewView.
package embed

import (
	"github.com/somefunprojects/kaagaz/backend/giosurface"
	"github.com/somefunprojects/kaagaz/internal/safego"
	"github.com/somefunprojects/kaagaz/port"
)

// hostMods maps a host's physical modifiers as the view does.
var hostMods = giosurface.HostMods

// onMainThread reports whether the caller is on the platform's UI main thread
// (macOS: [NSThread isMainThread]; false elsewhere).
var onMainThread = giosurface.OnMainThread

// WindowActive reports whether the host's X11 window parent is active, by
// the rule the view itself follows (giosurface.WindowActive): a host asks
// it rather than reading the X focus its own way. Linux only; false
// elsewhere.
func WindowActive(parent uintptr) bool { return giosurface.WindowActive(parent) }

func defaultSurface(client port.Client, o surfaceOptions) (surface, error) {
	vo := giosurface.ViewOptions{
		Parent:      o.Parent,
		SystemFonts: o.SystemFonts,
		OnFocusOut:  o.OnFocusOut,
		OnHostPress: o.OnHostPress,
		OnPanic:     o.OnPanic,
	}
	if o.OnFocus != nil {
		of := o.OnFocus
		vo.OnFocus = func(has bool, c giosurface.FocusCause) {
			safego.Host("OnFocus", o.OnPanic, func() { of(has, FocusCause(c)) }) // of is the editor's guarded wrapper: this only says so
		}
	}
	if o.HostKey != nil {
		hk := o.HostKey
		vo.HostKey = func(k giosurface.KeyPress) bool {
			// giosurface.KeyPress is keyhook.Key; Mods has the same bits in
			// the same order (a test pins that).
			taken := false
			safego.Host("HostKey", o.OnPanic, func() {
				taken = hk(KeyPress{Code: k.Code, Mods: Mods(k.Mods), Repeat: k.Repeat, Chars: k.Chars, Composing: k.Composing})
			}) // hk is the editor's guarded hostKey: this only says so
			return taken
		}
	}
	// NewView never fails by returning nothing: a view that cannot exist
	// (no parent, no display, a platform without embedded views) is
	// already done, with the reason in Err.
	v := giosurface.NewView(client, vo)
	select {
	case <-v.Done():
		if err := v.Err(); err != nil {
			return nil, err
		}
	default:
	}
	return v, nil
}
