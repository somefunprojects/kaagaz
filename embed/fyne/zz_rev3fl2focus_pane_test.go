package fyneembed

// Reviewer (rev3-fl2-focus, 2026-11-21): attacks on 68616b5 ("kept" is
// set by the window's loss and consumed only by a FocusGained on the pane
// in the key window).

import (
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/widget"

	"github.com/somefunprojects/kaagaz/embed"
)

// The window goes away with Fyne's focus on the pane (kept). While it is
// away the host shows a modal dialog (an error from a background job,
// fyne.Do): Fyne's focus moves into the overlay's focus manager without a
// word to the pane. The window comes back: Fyne's FocusGained goes to the
// overlay's focus manager, not to the pane, so "kept" is never consumed.
// The person clicks the dialog away; Fyne's focus is the pane again, and
// the pane gives the view the keyboard at its sync. "kept" is still set.
//
// Minutes later the person clicks the "Editor keys" check box (press,
// Tapped takes Fyne's focus, OnChanged focuses the pane; the press took
// the keyboard from the view, which reports the loss after the gain).
// The gain is taken for the window's return: the host's Focus is not
// passed on, the late loss releases Fyne's focus, and nobody has the keys
// (the rev2 failure, reached by another road: kept outlives the window's
// return whenever that return does not reach the pane).
func TestZZRev3fl2FocusReturnUnderModalLeavesNoStaleKept(t *testing.T) {
	r := newRig(t, nil)
	c := r.win.Canvas()
	c.Focus(r.p)
	r.deliver()
	if !r.ed.focused || c.Focused() != fyne.Focusable(r.p) {
		t.Fatalf("start: view %v canvas %T", r.ed.focused, c.Focused())
	}

	// The window goes away; Fyne keeps its focus on the pane.
	r.nat.key = false
	r.p.FocusLost()
	settle(r.q)
	r.ed.focused = false
	r.p.viewFocus(false, embed.FocusLost)
	settle(r.q)

	// While away: a modal dialog.
	d := widget.NewModalPopUp(widget.NewLabel("background job failed"), c)
	d.Show()
	r.sync()
	revfl2Replay(r, 0)

	// The window comes back: Fyne's FocusGained goes to the dialog's focus
	// manager (the pane hears nothing). The person clicks OK.
	r.nat.key = true
	r.sync()
	r.p.hostPress()
	d.Hide()
	ops := len(r.ed.focusOps)
	r.sync()
	revfl2Replay(r, ops)
	if !r.ed.focused || c.Focused() != fyne.Focusable(r.p) {
		t.Fatalf("dialog gone: view %v canvas %T (ops %v)", r.ed.focused, c.Focused(), r.ed.focusOps[ops:])
	}

	t.Logf("before the check click: kept %v", r.p.kept)

	// Later: the check box click.
	ops = len(r.ed.focusOps)
	r.p.hostPress()
	c.Focus(r.left)
	c.Focus(r.p)
	r.ed.focused = false // the press took the keyboard; its report is late
	r.p.viewFocus(false, embed.FocusLost)
	settle(r.q)
	viewHas := revfl2Replay(r, ops)
	if !viewHas || c.Focused() != fyne.Focusable(r.p) {
		t.Fatalf("the check's OnChanged focused the pane last, yet the view has the keyboard %v and Fyne's focus is %T (ops %v, kept %v): want the editor with the keys",
			viewHas, c.Focused(), r.ed.focusOps[ops:], r.p.kept)
	}
}
