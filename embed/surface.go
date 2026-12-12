package embed

import (
	"errors"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
)

// surface is the native view the Editor draws into: what embed needs of
// giosurface.View (notes/streams/D.md, layer 1). It is the seam that keeps
// embed testable without a display: tests put a fake behind newSurface.
//
// Every method must be safe from any goroutine and must not block.
type surface interface {
	SetFrame(x, y, w, h float32)
	SetHidden(hidden bool)
	SetScale(scale float32)
	Focus()
	Restore()
	Blur()
	Focused() bool
	Close()
	Done() <-chan struct{}
	Err() error
}

// surfaceOptions is giosurface.ViewOptions as embed passes it on.
type surfaceOptions struct {
	Parent      uintptr
	SystemFonts bool
	OnFocus     func(focused bool, cause FocusCause)
	OnFocusOut  func(backward bool)
	HostKey     func(KeyPress) bool
	OnHostPress func()
	OnPanic     func(what string, r any, stack []byte) // the view's code panicked: the editor stops (R100)
}

// surfaceMaker makes the view; client is what it draws and feeds input to.
// The view calls client's methods on one goroutine of its own (the UI
// goroutine) and calls SetWake once, before the first frame.
type surfaceMaker func(client port.Client, o surfaceOptions) (surface, error)

// ErrNoSurface is kept for callers that test for it: no build returns it
// any more. Where the platform has no native view, Attach returns
// giosurface.ErrUnsupported (see surface_gio.go).
var ErrNoSurface = errors.New("embed: this build has no native view")

// FocusCause is why the editor's view gained or lost the keyboard
// (Options.OnFocus); giosurface.FocusCause, value for value.
type FocusCause uint8

const (
	// FocusLost: the view lost the keyboard (to a host widget, Blur, the
	// window manager, another application, hidden, closed).
	FocusLost FocusCause = iota
	// FocusPress: a press in the view.
	FocusPress
	// FocusHost: the host's Focus or Open, applied while the window had
	// the keyboard.
	FocusHost
	// FocusKeyboard: the host's Focus asked in answer to a key (Tab, a
	// shortcut). Only macOS tells it apart; Linux reports FocusHost.
	FocusKeyboard
	// FocusReactivate: the view took the keyboard back as its window
	// became active again (alt-tab, the window manager, a click anywhere in
	// the window), including a Focus asked while the window was inactive.
	FocusReactivate
)

func (c FocusCause) String() string {
	switch c {
	case FocusLost:
		return "lost"
	case FocusPress:
		return "press"
	case FocusHost:
		return "host"
	case FocusKeyboard:
		return "keyboard"
	case FocusReactivate:
		return "reactivate"
	}
	return "unknown"
}

// Mods is the set of modifier keys held during a key press.
type Mods uint8

const (
	ModShift Mods = 1 << iota
	ModCtrl
	ModOption
	ModCmd
	ModCapsLock
	ModFn // set for function, arrow and navigation keys too, as AppKit does
)

// KeyPress is one key-down aimed at the editor's view, as Options.HostKey
// sees it before the input method and the editor do.
type KeyPress struct {
	// Code is the physical key (macOS virtual key code: 53 is Escape).
	Code uint16
	Mods Mods
	// Repeat is set for presses the system generates while a key is held.
	Repeat bool
	// Chars is what the key types under the current layout, Shift applied,
	// Ctrl, Option and Cmd ignored.
	Chars string
	// Composing: an input-method composition is open in the editor. The
	// view then passes the press on whatever HostKey answers.
	Composing bool
	// Capturing: the host turned capture on for this view
	// (Editor.SetCapture): the keys it listed in Options.Shortcuts are the
	// editor's now; HostKey takes only what it must.
	Capturing bool
}

// Shortcut is a key the host keeps (Options.Shortcuts): Mods (Shift, Ctrl,
// Option, Cmd; the others are ignored) and Key, the key's character ("2",
// "K"; letters in either case) or name ("Return" or "Enter", "Escape",
// "Tab", "Backspace", "Delete", "F1".."F12"; Fyne's key names are these).
type Shortcut struct {
	Mods Mods
	Key  string
}

// stroke is s as the workspace names keys; false for a key it never binds.
// Mods are physical keys; the port's are the editor keymap's, mapped by the
// view's own rule (giosurface.HostMods): off macOS physical Ctrl is
// port.ModCmd and the logo key (ModCmd here) port.ModCtrl.
func (s Shortcut) stroke() (port.Stroke, bool) {
	st, ok := ui.ParseKey(s.Key)
	// Key names one key, no modifiers; a shifted symbol ("+") reads as its
	// key with Shift (port.BaseKey), the form the view sends that press in
	if !ok || st.Mods != 0 && (st.Mods != port.ModShift || len([]rune(s.Key)) != 1) {
		return port.Stroke{}, false
	}
	st.Mods = st.Mods | hostMods(s.Mods&ModShift != 0, s.Mods&ModCtrl != 0, s.Mods&ModOption != 0, s.Mods&ModCmd != 0)
	return st, true
}

// hostKeys is the shortcuts as the workspace's Config.HostKeys.
func hostKeys(sc []Shortcut) []port.Stroke {
	var out []port.Stroke
	for _, s := range sc {
		if st, ok := s.stroke(); ok {
			out = append(out, st)
		}
	}
	return out
}
