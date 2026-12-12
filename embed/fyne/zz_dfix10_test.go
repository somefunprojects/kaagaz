package fyneembed

import (
	"testing"

	"github.com/somefunprojects/kaagaz/embed"
)

// D fix 10 (milestone review, wm finding). Fyne's focus that never left
// the pane (the window went away and comes back) gives the view the
// keyboard by Restore: the window's return, not a host act (R46), so the
// view's take loses to the person's press on the host side. A FocusGained
// after a real move (Tab, canvas.Focus) stays a Focus.
func TestDFix10PaneGainedKeptIsRestore(t *testing.T) {
	e := focusEnv{windowKey: true, paneFocus: true, shown: true}
	if got := onPaneGained(e); len(got) != 1 || got[0] != actFocusView {
		t.Errorf("moved to the pane: %v, want focus-view", got)
	}
	e.paneKept = true
	if got := onPaneGained(e); len(got) != 1 || got[0] != actRestoreView {
		t.Errorf("kept by the pane: %v, want restore-view", got)
	}
	e.viewHas = true
	if got := onPaneGained(e); len(got) != 0 {
		t.Errorf("view has it: %v, want nothing", got)
	}
}

func TestDFix10WindowReturnRestores(t *testing.T) {
	r := newRig(t, nil)
	c := r.win.Canvas()
	c.Focus(r.p)
	r.deliver()
	// The window goes away: Fyne's FocusLost, its focus stays the pane.
	r.nat.key = false
	r.p.FocusLost()
	r.ed.focused = false // the view lost the keyboard with the window
	r.p.viewFocus(false, embed.FocusLost)
	r.sync()
	r.ed.focusOps = nil
	// It comes back (a click on the terminal): Fyne's FocusGained.
	r.nat.key = true
	r.p.hostPress()
	r.p.FocusGained()
	if len(r.ed.focusOps) != 1 || r.ed.focusOps[0] != "restore" {
		t.Fatalf("window return: ops %v, want [restore]", r.ed.focusOps)
	}
	// The view's take is the activation's: it loses to the press.
	r.ed.focusOps = nil
	r.p.viewFocus(true, embed.FocusReactivate)
	if len(r.ed.focusOps) != 1 || r.ed.focusOps[0] != "blur" {
		t.Fatalf("retake after a host press: ops %v, want [blur]", r.ed.focusOps)
	}
	r.deliver() // the loss

	// Focus moved off the pane and back (Tab): a host act.
	c.Focus(r.left)
	settle(r.q)
	r.ed.focusOps = nil
	c.Focus(r.p)
	if len(r.ed.focusOps) == 0 || r.ed.focusOps[0] != "focus" {
		t.Fatalf("Tab back: ops %v, want focus", r.ed.focusOps)
	}
}
