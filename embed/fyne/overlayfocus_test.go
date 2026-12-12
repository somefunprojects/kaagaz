package fyneembed

import (
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/widget"
)

// A pop-up menu away from the editor: Fyne's focus goes to it and comes
// back without a word to the pane; the view follows it both ways.
func TestMenuAwayFromEditorGivesKeyboardBack(t *testing.T) {
	r := newRig(t, nil)
	c := r.win.Canvas()
	c.Focus(r.p)
	r.deliver()
	m := widget.NewPopUpMenu(fyne.NewMenu("", fyne.NewMenuItem("a", nil)), c)
	m.ShowAtPosition(fyne.NewPos(5, 5))
	r.sync()
	r.deliver()
	if r.ed.focused {
		t.Fatalf("menu up: view kept the keyboard (ops %v)", r.ed.focusOps)
	}
	m.Hide()
	r.sync()
	r.deliver()
	if c.Focused() != fyne.Focusable(r.p) || !r.ed.focused {
		t.Fatalf("menu gone: canvas %T view %v (ops %v)", c.Focused(), r.ed.focused, r.ed.focusOps)
	}
}

// A click into the view while such a menu is up: the menu goes, as on a
// click outside it in Fyne, and Fyne's focus comes to the pane.
func TestClickIntoViewDismissesMenu(t *testing.T) {
	r := newRig(t, nil)
	c := r.win.Canvas()
	c.Focus(r.left)
	r.deliver()
	m := widget.NewPopUpMenu(fyne.NewMenu("", fyne.NewMenuItem("a", nil)), c)
	m.ShowAtPosition(fyne.NewPos(5, 5))
	r.sync()
	r.ed.focused = true // the click made the view first responder
	r.deliver()
	r.sync()
	if c.Overlays().Top() != nil {
		t.Fatal("click into the view left the menu up")
	}
	if c.Focused() != fyne.Focusable(r.p) || !r.ed.focused {
		t.Fatalf("canvas %T view %v (ops %v)", c.Focused(), r.ed.focused, r.ed.focusOps)
	}
}

// A modal dialog is not dismissed by a click: the view under it is hidden,
// and a focus it reports is given back.
func TestClickIntoViewKeepsModalDialog(t *testing.T) {
	r := newRig(t, nil)
	c := r.win.Canvas()
	p := widget.NewModalPopUp(widget.NewLabel("modal"), c)
	p.Show()
	r.sync()
	r.ed.focused = true
	r.deliver()
	if c.Overlays().Top() == nil || r.ed.focused {
		t.Fatalf("modal: overlay %v view %v", c.Overlays().Top(), r.ed.focused)
	}
}
