package fyneembed

// Linux embed review 1 (2026-11-20): Fyne's focus and the view's keyboard
// disagreeing. Both fail at b92b43b.
//
//	cd embed/fyne && go test -run TestZZLinuxReview1 .

import (
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/widget"

	"github.com/somefunprojects/kaagaz/embed"
)

// Fyne's focus moves off the pane while the host window is inactive (a
// host focusing its entry from a timer, a terminal callback, while the
// person is in another application). The view lost the X focus with the
// window (OnFocus(false)), so onPaneLost (windowKey false, viewHas false)
// asks nothing of it, and the view keeps its "first responder" flag
// (giosurface linuxView.first). When the window manager gives the window
// back, hostEvent's FocusIn re-takes the X focus for the view, OnFocus(true)
// claims Fyne's focus (onViewFocus: actClaim): the entry the host focused
// loses it. The pane must Blur the view whenever Fyne's focus leaves it.
func TestZZLinuxReview1FocusMovedWhileWindowInactiveBlursView(t *testing.T) {
	r, q := newX11Rig(t)
	c := r.win.Canvas()
	c.Focus(r.p)
	r.deliver()
	settle(q)
	if !r.ed.focused {
		t.Fatal("precondition: pane focused, view not")
	}
	// The person switches to another application: X focus leaves the
	// window and the view, which reports it.
	r.nat.key = false
	r.p.FocusLost() // GLFW: window focus lost
	r.p.viewFocus(false, embed.FocusLost)
	settle(q)
	n := len(r.ed.focusOps)
	// The host focuses its entry meanwhile.
	c.Focus(r.left)
	settle(q)
	if c.Focused() != fyne.Focusable(r.left) {
		t.Fatalf("precondition: canvas focus %v", c.Focused())
	}
	blurred := false
	for _, op := range r.ed.focusOps[n:] {
		blurred = blurred || op == "blur"
	}
	if !blurred {
		t.Fatalf("Fyne's focus left the pane while the window was inactive and the view was never told (ops since: %v): it takes the keyboard back, and Fyne's focus, when the window is activated", r.ed.focusOps[n:])
	}
}

// A pop-up menu that does not cover the editor (a host's shortcut opening a
// menu over the terminal side) takes Fyne's focus in the overlay's focus
// manager. The content's manager never calls the pane's FocusLost, the
// view stays shown, so nothing blurs it: the menu's arrows, Return and
// Escape go to the editor (X keys go to the view, which has the X focus;
// on macOS the first responder), and the menu cannot be driven from the
// keyboard while the editor types under it.
func TestZZLinuxReview1MenuAwayFromEditorTakesKeyboard(t *testing.T) {
	r, q := newX11Rig(t)
	c := r.win.Canvas()
	c.Focus(r.p)
	r.deliver()
	settle(q)
	if !r.ed.focused {
		t.Fatal("precondition: pane focused, view not")
	}
	m := widget.NewPopUpMenu(fyne.NewMenu("", fyne.NewMenuItem("a", nil), fyne.NewMenuItem("b", nil)), c)
	m.ShowAtPosition(fyne.NewPos(5, 5)) // over the entry, left of the editor
	r.sync()
	r.deliver()
	settle(q)
	if r.ed.hidden {
		t.Fatal("precondition: the menu is away from the editor, yet the view was hidden")
	}
	if c.Focused() != fyne.Focusable(m) {
		t.Fatalf("precondition: Fyne's focus %T, want the menu", c.Focused())
	}
	if r.ed.focused {
		t.Fatalf("Fyne's focus is the menu, the view still has the keyboard (ops %v)", r.ed.focusOps)
	}
}
