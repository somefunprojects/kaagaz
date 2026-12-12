package fyneembed

import (
	"testing"

	"fyne.io/fyne/v2"

	"github.com/somefunprojects/kaagaz/embed"
)

// A click into the view that already has the keyboard, under a window
// manager that focuses on click (openbox): the WM first sets the X focus on
// the host's window (the view reports OnFocus(false)), then the view takes
// it back for the click (OnFocus(true), still queued when the pane handles
// the first). The pane mirrors the loss by releasing Fyne's focus; that
// release must not come back to the view as a blur, which would land after
// the view's take and leave nobody with the keyboard. Seen in the guest's
// selftest (wm, "Cmd-1 from editor" precondition, 6 of 24 runs at ba5d305):
// view false, Fyne focus nil.
func TestClickIntoFocusedViewThroughWMFocusKeepsKeyboard(t *testing.T) {
	r := newRig(t, nil)
	c := r.win.Canvas()
	c.Focus(r.p)
	r.deliver()
	if !r.ed.focused || c.Focused() != fyne.Focusable(r.p) {
		t.Fatalf("start: view %v canvas %T", r.ed.focused, c.Focused())
	}
	ops := len(r.ed.focusOps)

	// On X11 the view taking the keyboard makes GLFW, and so Fyne, see the
	// window lose focus: a FocusLost on the pane, decided later.
	r.p.FocusLost()
	// The WM's focus on the host's window: the view lost the keyboard.
	r.ed.focused = false
	r.p.viewFocus(false, embed.FocusLost)
	// Before the pane's queued work runs, the view takes the keyboard for
	// the click (its OnFocus(true) is behind the pane's queue).
	r.ed.focused = true
	settle(r.q)
	r.p.viewFocus(true, embed.FocusPress) // the click's take (a WM bounce back to it is a reactivation, which a press outranks)
	settle(r.q)

	if got := r.ed.focusOps[ops:]; len(got) != 0 {
		t.Errorf("the pane asked the view %v; it should ask nothing (the view moved by itself)", got)
	}
	if !r.ed.focused || c.Focused() != fyne.Focusable(r.p) {
		t.Fatalf("after the click: view %v canvas %T, want the view with the keyboard and Fyne's focus on the pane", r.ed.focused, c.Focused())
	}

	// The release alone (a click on Fyne outside any focusable) still
	// leaves Fyne's focus empty and the view without the keyboard.
	r.ed.focused = false
	r.deliver()
	if c.Focused() != nil || r.ed.focused {
		t.Fatalf("click outside: canvas %T view %v", c.Focused(), r.ed.focused)
	}
}
