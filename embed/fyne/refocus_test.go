package fyneembed

import (
	"testing"

	"fyne.io/fyne/v2"

	"github.com/somefunprojects/kaagaz/embed"
)

// R45 with the view's own retake (linux review 3): only a press in the
// view ends a press Fyne holds a Tapped for, and a press on Fyne that
// brings the window back wins over the view's retake.

// refocusRig: an X11 rig whose window has Fyne's press fields, the view
// with the keyboard.
func refocusRig(t *testing.T) (*rig, *zzHeldWin, *[]func()) {
	r, q := newX11Rig(t)
	hw := &zzHeldWin{Window: r.win}
	r.p.win = hw
	r.win.Canvas().Focus(r.p)
	r.deliver()
	settle(q)
	if !r.ed.focused || r.win.Canvas().Focused() != fyne.Focusable(r.p) {
		t.Fatal("precondition: view has the keyboard")
	}
	r.nat.ptrOK = true
	return r, hw, q
}

func (r *rig) pointerAt(inView bool) {
	if inView {
		f := r.ed.frame
		r.nat.ptrX, r.nat.ptrY = f[0]+f[2]/2, f[1]+f[3]/2
	} else {
		r.nat.ptrX, r.nat.ptrY = 1, 1 // over the entry on the left
	}
}

// The person presses the entry (it focuses itself on the press, as Fyne's
// terminal does on MouseDown), then within the double-tap delay presses
// the view: the entry's held press ends, the view keeps the keyboard.
func TestPressInViewEndsHeldPress(t *testing.T) {
	r, hw, q := refocusRig(t)
	r.pointerAt(false)
	r.p.hostPress() // the native layer reports the person's press first (OnHostPress, R46)
	hw.mousePressed, hw.mouseClickCount = r.left, 1
	r.win.Canvas().Focus(r.left)
	settle(q)
	r.deliver() // the blur the pane asked for
	if r.ed.focused {
		t.Fatal("press on the entry: view kept the keyboard")
	}
	r.pointerAt(true)
	r.ed.focused = true
	r.p.viewFocus(true, embed.FocusPress)
	settle(q)
	if hw.mousePressed != nil || hw.mouseClickCount != 0 {
		t.Fatalf("press in the view left Fyne's press held: %v %d", hw.mousePressed, hw.mouseClickCount)
	}
	if !r.ed.focused || r.win.Canvas().Focused() != fyne.Focusable(r.p) {
		t.Fatalf("view %v fyne %T after the press in it", r.ed.focused, r.win.Canvas().Focused())
	}
}

// The window comes back by a press on the entry: the view's retake gives
// the keyboard up again, Fyne's focus and press stay the entry's.
func TestWindowBackByFynePressBeatsRetake(t *testing.T) {
	r, hw, q := refocusRig(t)
	r.nat.key = false
	r.p.FocusLost()
	r.ed.focused = false
	r.p.viewFocus(false, embed.FocusLost)
	settle(q)

	r.pointerAt(false)
	r.p.hostPress() // the native layer reports the person's press first (OnHostPress, R46)
	hw.mousePressed, hw.mouseClickCount = r.left, 1
	r.win.Canvas().Focus(r.left)
	settle(q)
	r.nat.key = true
	r.ed.focused = true // the view's retake
	r.p.viewFocus(true, embed.FocusReactivate)
	settle(q)
	r.deliver()
	if r.ed.focused {
		t.Fatal("the view's retake won over the person's press on the entry")
	}
	if f := r.win.Canvas().Focused(); f != fyne.Focusable(r.left) {
		t.Fatalf("Fyne's focus %T, want the entry", f)
	}
	if hw.mousePressed != fyne.CanvasObject(r.left) {
		t.Fatal("the person's press on the entry was ended")
	}
}

// The window comes back without a press on Fyne (title bar, alt-tab): the
// view takes the keyboard back, as before.
func TestWindowBackWithoutPressRetakes(t *testing.T) {
	r, hw, q := refocusRig(t)
	r.nat.key = false
	r.p.FocusLost()
	r.ed.focused = false
	r.p.viewFocus(false, embed.FocusLost)
	settle(q)

	r.pointerAt(false)
	r.nat.key = true
	r.ed.focused = true
	r.p.viewFocus(true, embed.FocusReactivate)
	settle(q)
	if !r.ed.focused || r.win.Canvas().Focused() != fyne.Focusable(r.p) {
		t.Fatalf("view %v fyne %T after the window came back", r.ed.focused, r.win.Canvas().Focused())
	}
	if hw.mousePressed != nil {
		t.Fatal("unexpected press")
	}
}

// windowBackByEntryPress: the window went away and came back by a press on
// the entry (it focuses itself on the press, as Fyne's terminal does); the
// view's retake gave the keyboard up again.
func windowBackByEntryPress(t *testing.T) (*rig, *zzHeldWin, *[]func()) {
	r, hw, q := refocusRig(t)
	r.nat.key = false
	r.p.FocusLost()
	r.ed.focused = false
	r.p.viewFocus(false, embed.FocusLost)
	settle(q)
	r.pointerAt(false)
	r.p.hostPress() // the native layer reports the person's press first (OnHostPress, R46)
	hw.mousePressed, hw.mouseClickCount = r.left, 1
	r.win.Canvas().Focus(r.left)
	settle(q)
	r.nat.key = true
	r.ed.focused = true
	r.p.viewFocus(true, embed.FocusReactivate)
	settle(q)
	r.deliver()
	if r.ed.focused || r.win.Canvas().Focused() != fyne.Focusable(r.left) {
		t.Fatal("precondition: the press on the entry beat the view's retake")
	}
	return r, hw, q
}

// A host call after the window's return is the newest act: it wins
// over the press that brought the window back (R45: host-requested focus is
// never undone by press state).
func TestHostFocusAfterRetakeWindowWins(t *testing.T) {
	r, hw, q := windowBackByEntryPress(t)
	r.ed.focused = true // Editor.Open
	r.p.viewFocus(true, embed.FocusHost)
	settle(q)
	if !r.ed.focused || r.win.Canvas().Focused() != fyne.Focusable(r.p) {
		t.Fatalf("Open after the window's return: view %v, Fyne's focus %T", r.ed.focused, r.win.Canvas().Focused())
	}
	if hw.mousePressed != nil {
		t.Fatal("Open left Fyne's press held: its late Tapped could take the keyboard back")
	}
}

// A press in the view right after the window came back by a press on the
// entry (within the double-tap delay) is the person's newest press: it wins.
func TestPressInViewRightAfterWindowBackWins(t *testing.T) {
	r, hw, q := windowBackByEntryPress(t)
	r.pointerAt(true)
	r.ed.focused = true
	r.p.viewFocus(true, embed.FocusPress)
	settle(q)
	if !r.ed.focused || r.win.Canvas().Focused() != fyne.Focusable(r.p) {
		t.Fatalf("press in the view: view %v, Fyne's focus %T", r.ed.focused, r.win.Canvas().Focused())
	}
	if hw.mousePressed != nil {
		t.Fatal("press in the view left the entry's press held")
	}
}
