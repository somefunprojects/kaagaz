package fyneembed

import "testing"

// The X11 host (native x11() true): the view's points are the window's
// pixels, so the pane hands it Fyne's scale; and Fyne's FocusLost, which on
// X11 also comes each time the view takes the keyboard (GLFW sees its
// window lose focus to the child), blurs the view only when Fyne's focus
// really moved.

func newX11Rig(t *testing.T) (*rig, *[]func()) {
	r := newRig(t, nil)
	r.nat.isX11 = true
	r.sync()
	return r, r.q
}

// settle runs what the pane queued for after the current event.
func settle(q *[]func()) {
	for len(*q) > 0 {
		f := (*q)[0]
		*q = (*q)[1:]
		f()
	}
}

func TestX11PaneGivesTheViewFynesScale(t *testing.T) {
	r, _ := newX11Rig(t)
	if len(r.ed.scales) != 1 || r.ed.scales[0] != 2 {
		t.Fatalf("scales %v, want [2] (content width / canvas width)", r.ed.scales)
	}
	r.sync()
	if len(r.ed.scales) != 1 {
		t.Fatalf("an unchanged scale was set again: %v", r.ed.scales)
	}
	r.nat.k = 1.5
	r.sync()
	if got := r.ed.scales[len(r.ed.scales)-1]; got != 1.5 {
		t.Fatalf("scale after change %v, want 1.5", got)
	}
	m := newRig(t, nil) // macOS: AppKit scales the view
	if len(m.ed.scales) != 0 {
		t.Fatalf("macOS pane set a scale: %v", m.ed.scales)
	}
}

func TestX11WindowFocusLossKeepsTheView(t *testing.T) {
	r, q := newX11Rig(t)
	r.win.Canvas().Focus(r.p)
	r.deliver()
	settle(q)
	if !r.ed.focused {
		t.Fatal("pane focused, view not")
	}
	n := len(r.ed.focusOps)
	// What Fyne does when GLFW reports the window's focus lost: the view
	// took the X focus. The pane stays Fyne's focus.
	r.p.FocusLost()
	settle(q)
	if !r.ed.focused || len(r.ed.focusOps) != n {
		t.Fatalf("window focus loss blurred the view: ops %v", r.ed.focusOps[n:])
	}
	// Fyne's focus moves to the entry: the view gives the keyboard back.
	r.win.Canvas().Focus(r.left)
	settle(q)
	if r.ed.focused {
		t.Fatalf("focus moved to the entry, view kept it: ops %v", r.ed.focusOps[n:])
	}
}
