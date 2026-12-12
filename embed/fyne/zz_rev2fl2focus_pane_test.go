package fyneembed

// Reviewer (rev2-fl2-focus, 2026-11-21): attacks on 29844b9 (only a gain
// in the key window consumes "kept"; a FocusLost raised while away keeps
// it even if a gain came between).

import (
	"testing"

	"fyne.io/fyne/v2"

	"github.com/somefunprojects/kaagaz/embed"
)

// The window goes away and comes back within one main-loop turn (a quick
// Cmd-Tab there and back, a panel that takes key status for a moment):
// Fyne's FocusLost (raised while away) and its FocusGained (key) both run
// before the FocusLost settles. The view says nothing: giosurface's
// settle reads AppKit once per turn and reports only a change, and the
// view owns the keyboard before and after. The settle then sets kept
// (away at the raise) although the window's return has already been
// seen, and that stale mark lives on while the pane keeps Fyne's focus.
//
// Minutes later the person clicks the "Editor keys" check box (press,
// Tapped takes Fyne's focus, OnChanged focuses the pane; the press took
// the keyboard from the view, which reports the loss after the gain). The
// gain is taken for the window's return: the host's Focus is never passed
// on, the late loss releases Fyne's focus, and nobody has the keys.
func TestZZRev2fl2FocusQuickAwayBackThenCheckClickKeepsKeys(t *testing.T) {
	r := newRig(t, nil)
	c := r.win.Canvas()
	c.Focus(r.p)
	r.deliver()
	if !r.ed.focused || c.Focused() != fyne.Focusable(r.p) {
		t.Fatalf("start: view %v canvas %T", r.ed.focused, c.Focused())
	}

	// Away and back in one turn; no view report (no change seen).
	r.nat.key = false
	r.p.FocusLost()
	r.nat.key = true
	r.p.FocusGained()
	settle(r.q)
	revfl2Replay(r, 0)

	// Later: the check box click.
	ops := len(r.ed.focusOps)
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
