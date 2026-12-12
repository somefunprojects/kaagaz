package fyneembed

// Reviewer (rev-fl2-focus, 2026-11-21): attacks on aa37bd3 (a host's gain
// reaches the view even when its last report says it has the keys) with
// the view's reports replayed in the order the view would send them.

import (
	"testing"

	"fyne.io/fyne/v2"

	"github.com/somefunprojects/kaagaz/embed"
)

// revfl2Replay plays the view's side: each op the pane asked of the view
// from index i on is applied in order, and the report the view sends for
// it is delivered (restore: a retake; focus: a host call; blur: a loss).
// The view's real state is the last op applied. Ops the pane asks while
// handling a report are replayed too.
func revfl2Replay(r *rig, i int) (viewHas bool) {
	viewHas = r.ed.focused
	for ; i < len(r.ed.focusOps); i++ {
		switch r.ed.focusOps[i] {
		case "restore":
			viewHas = true
			r.p.viewFocus(true, embed.FocusReactivate)
		case "focus":
			viewHas = true
			r.p.viewFocus(true, embed.FocusHost)
		case "blur":
			viewHas = false
			r.p.viewFocus(false, embed.FocusLost)
		}
		settle(r.q)
	}
	return viewHas
}

// The window comes back by a click on the "Editor keys" check box (the
// check whose OnChanged focuses the pane, the case aa37bd3 fixes). Fyne
// gives the pane its focus back as the window becomes key (Restore), then
// the press takes Fyne's focus for the check and OnChanged gives it back
// (Focus, a host act after the press). The view's retake for the Restore
// is heard after the press, so it loses and the pane asks a Blur, which
// the view applies after the host's Focus: the host asked for the editor
// last, yet the view ends without the keyboard and its loss then releases
// Fyne's focus: nobody has the keys.
func TestZZRevfl2FocusCheckClickThatReactivatesWindowKeepsKeys(t *testing.T) {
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

	ops := len(r.ed.focusOps)
	// The window comes back: Fyne's FocusGained on its kept focus.
	r.nat.key = true
	r.p.FocusGained()
	settle(r.q)
	// The press on the check (reported by the native layer), Tapped and
	// OnChanged.
	r.p.hostPress()
	c.Focus(r.left)
	c.Focus(r.p)
	settle(r.q)

	viewHas := revfl2Replay(r, ops)
	if !viewHas || c.Focused() != fyne.Focusable(r.p) {
		t.Fatalf("the check's OnChanged focused the pane last, yet the view has the keyboard %v and Fyne's focus is %T (ops %v): want the editor with the keys",
			viewHas, c.Focused(), r.ed.focusOps[ops:])
	}
}

// While the window is away, the host's code moves Fyne's focus off the
// pane and back (canvas.Focus(entry), canvas.Focus(pane): a palette closing,
// a timer). That gain consumes the "kept" mark of the window's loss, so the
// window's real return a moment later is taken for a host gain: Focus (a
// host call, which wins and ends Fyne's held press) instead of Restore.
// The person came back by a press on the entry: R46 says that press beats
// the window's retake, but here the editor takes the keyboard.
func TestZZRevfl2FocusHostGainWhileAwayDoesNotTurnReturnIntoHostCall(t *testing.T) {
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

	// The host's code, window still away.
	c.Focus(r.left)
	c.Focus(r.p)
	settle(r.q)
	revfl2Replay(r, 0)
	r.ed.focused = false // an inactive window: no one has the keyboard yet
	r.p.viewFocus(false, embed.FocusLost)
	settle(r.q)

	// The window comes back by the person's press on the entry: AppKit
	// makes it key (Fyne's FocusGained on its kept focus), the native layer
	// reports the press.
	ops := len(r.ed.focusOps)
	r.nat.key = true
	r.p.FocusGained()
	settle(r.q)
	r.p.hostPress()
	for _, op := range r.ed.focusOps[ops:] {
		if op == "focus" {
			t.Fatalf("the window's return was taken for a host call: ops %v, want restore (the window's retake, which the person's press beats)", r.ed.focusOps[ops:])
		}
	}
}
