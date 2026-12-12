package fyneembed

import (
	"testing"

	"fyne.io/fyne/v2"

	"github.com/somefunprojects/kaagaz/embed"
)

// The host's code moves Fyne's focus off the pane while the window is
// away, the move settles, and later focuses the pane again (still away):
// Fyne's focus is the pane through the window's absence, so its gain as
// the window comes back is the window's return (Restore), not a host call.
func TestHostRefocusWhileAwayAfterSettleStillRestores(t *testing.T) {
	r := newRig(t, nil)
	c := r.win.Canvas()
	c.Focus(r.p)
	r.deliver()
	r.nat.key = false
	r.p.FocusLost()
	settle(r.q)
	r.ed.focused = false
	r.p.viewFocus(false, embed.FocusLost)
	settle(r.q)

	c.Focus(r.left)
	settle(r.q)
	c.Focus(r.p)
	settle(r.q)
	revfl2Replay(r, 0)
	r.ed.focused = false
	r.p.viewFocus(false, embed.FocusLost)
	settle(r.q)

	ops := len(r.ed.focusOps)
	r.nat.key = true
	r.p.FocusGained()
	settle(r.q)
	if got := r.ed.focusOps[ops:]; len(got) != 1 || got[0] != "restore" {
		t.Fatalf("the window's return asked %v, want [restore]", got)
	}
}

// The Doubt of 29844b9: the window comes back (Restore), then the host's
// code focuses an entry, no press, before the view's retake is heard. The
// retake is for a request the pane has since overturned (Blur, asked in
// the key window): it loses, and the entry keeps Fyne's focus and the keys.
func TestRetakeHeardAfterBlurInKeyWindowLoses(t *testing.T) {
	r := newRig(t, nil)
	c := r.win.Canvas()
	c.Focus(r.p)
	r.deliver()
	r.nat.key = false
	r.p.FocusLost()
	settle(r.q)
	r.ed.focused = false
	r.p.viewFocus(false, embed.FocusLost)
	settle(r.q)

	ops := len(r.ed.focusOps)
	r.nat.key = true
	r.p.FocusGained() // the window's return: Restore
	settle(r.q)
	c.Focus(r.left) // the host's code: Blur
	settle(r.q)
	if got := r.ed.focusOps[ops:]; len(got) != 2 || got[0] != "restore" || got[1] != "blur" {
		t.Fatalf("ops %v, want [restore blur]", got)
	}
	revfl2Replay(r, ops)
	if r.ed.focused || c.Focused() != fyne.Focusable(r.left) {
		t.Fatalf("view has the keyboard %v, Fyne's focus %T (ops %v): want the entry with the keys",
			r.ed.focused, c.Focused(), r.ed.focusOps[ops:])
	}
}

// X11: the view holding the X focus is the Fyne window's loss (GLFW
// reports it), though the window stays key. A press on a host widget
// gives the Fyne window the X focus back first (Fyne's FocusGained on the
// pane, its focus never moved): the window's return, which asks the view
// nothing; a Focus would claim the keyboard as a host act and end the
// press Fyne holds the widget's Tapped for.
func TestX11ReturnFromTheViewIsNoHostFocus(t *testing.T) {
	r, q := newX11Rig(t)
	r.win.Canvas().Focus(r.p)
	r.deliver()
	settle(q)
	r.p.FocusLost() // GLFW: the view took the X focus
	settle(q)
	r.sync()
	ops := len(r.ed.focusOps)
	r.p.hostPress()
	r.p.FocusGained() // the Fyne window has the X focus again
	settle(q)
	if got := r.ed.focusOps[ops:]; len(got) != 0 {
		t.Fatalf("the window's return from the view asked %v, want nothing", got)
	}
}

// X11, then the "Editor keys" check box: the press gives the Fyne window
// the X focus (the return), Tapped takes Fyne's focus, OnChanged gives it
// back: a host gain, passed on, and the editor ends with the keys.
func TestX11CheckClickAfterReturnKeepsKeys(t *testing.T) {
	r, q := newX11Rig(t)
	c := r.win.Canvas()
	c.Focus(r.p)
	r.deliver()
	r.p.FocusLost() // GLFW: the view took the X focus
	settle(q)
	r.sync()
	ops := len(r.ed.focusOps)
	r.p.hostPress()
	r.p.FocusGained() // the Fyne window has the X focus again
	c.Focus(r.left)
	c.Focus(r.p)
	r.ed.focused = false // the press took the keyboard; its report is late
	r.p.viewFocus(false, embed.FocusLost)
	settle(q)
	if !revfl2Replay(r, ops) || c.Focused() != fyne.Focusable(r.p) {
		t.Fatalf("view %v, Fyne's focus %T (ops %v): want the editor with the keys", r.ed.focused, c.Focused(), r.ed.focusOps[ops:])
	}
}
