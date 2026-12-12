// Package keyhook lets Go code see a key press before the platform input
// method does, with the physical key code, and decide whether the press goes
// on to the text system at all.
//
// Why it exists: Gio's macOS view hands every key-down to the text input
// system first (GioView keyDown: -> gio_onKeys -> interpretKeyEvents:) and
// only afterwards reports a key.Event, named after the character the layout
// produced, with no key code. A modal layer (vim normal mode) must instead
// take a press before any input method sees it.
//
// How: an AppKit local event monitor, installed from this package's own
// Objective-C file. AppKit runs local monitors when the application takes an
// event off its queue, before -[NSApplication sendEvent:], so before menu
// key equivalents, before the window, and before Gio's view. Gio itself is
// not patched and this package does not import it.
//
// Built as an experiment (see README.md for what is proven). giosurface's
// embedded views use it for ViewOptions.HostKey: the hook says which view a
// press is aimed at (Key.Responder) and can hand a press to the host window
// instead (ToHost).
package keyhook

// Mods is the set of modifier keys held during a press.
type Mods uint8

const (
	Shift Mods = 1 << iota
	Ctrl
	Option
	Cmd
	CapsLock
	Fn // set for function, arrow and navigation keys too, as AppKit does
)

func (m Mods) String() string {
	s := ""
	for i, n := range []string{"shift", "ctrl", "opt", "cmd", "caps", "fn"} {
		if m&(1<<i) != 0 {
			if s != "" {
				s += "+"
			}
			s += n
		}
	}
	if s == "" {
		return "none"
	}
	return s
}

// Key is one key-down as the hook sees it.
type Key struct {
	// Code is the physical key: the macOS virtual key code, which names a
	// position on the keyboard and does not change with the layout (0 is the
	// key labelled A on a US keyboard, 53 is Escape).
	Code uint16
	Mods Mods
	// Repeat is true for the presses the system generates while a key is held.
	Repeat bool
	// Chars is what the key types under the current layout with Shift
	// applied but Ctrl, Option and Cmd ignored (AppKit's
	// charactersIgnoringModifiers). On a non-Latin layout it is non-Latin.
	Chars string
	// Composing is true when the focused view has marked text: an input
	// method composition or a dead key is open. The hook then passes the
	// press through whatever the callback returns, so that the input method
	// keeps every key of its composition.
	Composing bool
	// Responder is the view the press is aimed at: the NSView pointer of the
	// first responder (always a GioView). It identifies the view only; it
	// must not be dereferenced after the callback returns.
	Responder uintptr
}

// Decision is what the callback wants done with a press.
type Decision uint8

const (
	// Pass lets the press continue: menu key equivalents, then the input
	// method, then Gio's key and edit events, exactly as without the hook.
	Pass Decision = iota
	// Consume ends the press here. Nothing else in the process sees it, and
	// the matching key-up is swallowed too.
	Consume
	// ToHost takes the press away from the Gio view and gives it to the
	// window the view sits in, as if the window's content view had the
	// keyboard: first as a key equivalent (the content view's hierarchy,
	// then the main menu), then as keyDown: on the content view. The
	// matching key-up goes to the content view too. The Gio view sees
	// neither. For a view embedded in a host's window (a GLFW window's
	// content view is where GLFW, and so Fyne, reads its keys).
	ToHost
)

// Func is called on the main (AppKit) thread, synchronously, for every
// key-down aimed at a Gio view. It must return quickly and must not wait on
// the goroutine that runs the Gio window loop: that goroutine can itself be
// waiting on the main thread.
type Func func(Key) Decision
