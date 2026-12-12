package fyneembed

import (
	"testing"

	"fyne.io/fyne/v2"

	"github.com/somefunprojects/kaagaz/embed"
)

// A click on a host widget that takes Fyne's focus for a moment and whose
// handler focuses the pane again (miniharness's "Editor keys" check:
// Check.Tapped focuses the check, OnChanged calls SetCapture and
// canvas.Focus(pane)). The press took the keyboard from the view, but the
// view's report of that loss reaches the pane after Fyne's FocusLost and
// FocusGained: the pane must still pass the host's gain on, so the late
// loss never leaves nobody with the keyboard. Seen in the macOS guest
// selftest: "check click: capture on" with the editor not focused, then
// Cmd-K to the host's palette.
func TestCheckClickRefocusKeepsKeyboardDespiteLateLoss(t *testing.T) {
	r := newRig(t, nil)
	c := r.win.Canvas()
	c.Focus(r.p)
	r.deliver()
	if !r.ed.focused || c.Focused() != fyne.Focusable(r.p) {
		t.Fatalf("start: view %v canvas %T", r.ed.focused, c.Focused())
	}
	ops := len(r.ed.focusOps)

	// The press: AppKit takes the keyboard from the view now; its report
	// is still on its way.
	r.ed.focused = false
	// Tapped: the check takes Fyne's focus; OnChanged gives it back.
	c.Focus(r.left)
	c.Focus(r.p)
	settle(r.q)
	got := r.ed.focusOps[ops:]
	if len(got) == 0 || got[len(got)-1] != "focus" {
		t.Fatalf("after the host's canvas.Focus(pane) the pane asked the view %v; want it to end with focus", got)
	}
	// The view applies Focus after its own loss, so it reports the loss
	// first, then the host's take.
	r.p.hostPress()
	r.p.viewFocus(false, embed.FocusLost)
	settle(r.q)
	r.p.viewFocus(true, embed.FocusHost)
	settle(r.q)
	if !r.ed.focused || c.Focused() != fyne.Focusable(r.p) {
		t.Fatalf("after the late loss: view %v canvas %T, want the view with the keyboard and Fyne's focus on the pane", r.ed.focused, c.Focused())
	}
	// The pane's FocusLost/FocusGained pair was no window loss: Tab out and
	// back in is a Focus, not the window's Restore.
	c.Focus(r.left)
	settle(r.q)
	r.ed.focusOps = nil
	c.Focus(r.p)
	settle(r.q)
	if len(r.ed.focusOps) != 1 || r.ed.focusOps[0] != "focus" {
		t.Fatalf("Tab back into the pane asked %v, want [focus]", r.ed.focusOps)
	}
}

// The pane's own claim after the view's take never echoes a Focus back.
func TestPaneClaimAsksViewNothing(t *testing.T) {
	r := newRig(t, nil)
	c := r.win.Canvas()
	c.Focus(r.left)
	settle(r.q)
	r.ed.focused = true
	r.ed.focusOps = nil
	r.p.viewFocus(true, embed.FocusPress)
	settle(r.q)
	if c.Focused() != fyne.Focusable(r.p) || len(r.ed.focusOps) != 0 {
		t.Fatalf("canvas %T ops %v, want the pane focused and no ops", c.Focused(), r.ed.focusOps)
	}
}

// Two check clicks in a row, the view never reporting the loss (it took
// the Focus before reporting anything): Fyne's focus left the pane and came
// back before the first FocusLost settled, which is no window loss, so the
// second click's gain is a host act too, not the window's Restore. Seen in
// the macOS guest selftest: "check click: capture off" left the editor
// without the keyboard.
func TestSecondCheckClickStillFocuses(t *testing.T) {
	r := newRig(t, nil)
	c := r.win.Canvas()
	c.Focus(r.p)
	r.deliver()
	for i := 1; i <= 2; i++ {
		r.ed.focusOps = nil
		c.Focus(r.left)
		c.Focus(r.p)
		settle(r.q)
		if len(r.ed.focusOps) != 1 || r.ed.focusOps[0] != "focus" {
			t.Fatalf("click %d: the pane asked the view %v, want [focus]", i, r.ed.focusOps)
		}
	}
}
