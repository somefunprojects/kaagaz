package fyneembed

// Linux review 5 (2026-11-20, d-rev5 at 17172a2): the review-4 pane fix
// (8e75977). viewFocus now takes a report of the view's keyboard for the
// view's own retake when it comes within retakeWindow (1 s) of the pane
// seeing the window come back, with the pointer off the view; a retake that
// finds Fyne's focus off the pane is undone ("a press on Fyne came with the
// window"). Two things in that are guesses, and each test below is a case
// where the guess is wrong. All FAIL at 17172a2; they run on macOS and
// Linux alike (same pane code; on macOS the view reports the keyboard when
// its window becomes key while it is first responder, view_darwin.m
// becameKey, exactly as the X11 view does on the parent's FocusIn).
//
//	cd embed/fyne && go test -run TestZZLinuxReview5 .
//
// The cause is known where the report is made and lost on the way:
// giosurface takes the keyboard in three places (view_linux.go clicked:
// a press; focus: the host's call; focusIn: the window came back), and
// OnFocus(bool) carries none of it. A report that named its cause would
// need neither the clock nor the pointer; the pane alone cannot tell a
// host's Editor.Open from a retake (Open does not pass through it).

import (
	"testing"

	"fyne.io/fyne/v2"

	"github.com/somefunprojects/kaagaz/embed"
)

// zz5TerminalHasKeyboard: the entry (the terminal) has Fyne's focus and
// the view has given the keyboard up; the pointer rests over the entry.
func zz5TerminalHasKeyboard(t *testing.T) (*rig, *zzHeldWin, *[]func()) {
	r, hw, q := refocusRig(t)
	r.pointerAt(false)
	r.win.Canvas().Focus(r.left)
	settle(q)
	r.deliver()
	if r.ed.focused || r.win.Canvas().Focused() != fyne.Focusable(r.left) {
		t.Fatal("precondition: the entry has the keyboard")
	}
	return r, hw, q
}

// MEDIUM. "Fyne's focus is off the pane when the view retakes, so a press
// on Fyne came with the window" (pane.go: "the window losing key status
// moves neither side's focus, so only that press moved it"). Not so: a
// host call moves the view's side while the window is away. Editor.Open
// while the person is in another application makes the view first
// responder (view_linux.go focus: "X gives it now if the host's window is
// active, else when it becomes so"; AppKit the same) and reports nothing
// yet. That is the agent's ordinary case: it opens a file while the person
// reads something else. When the person comes back with alt-tab, no press
// anywhere, the view takes the keyboard as Open promised and the pane
// undoes it: the keyboard stays in the terminal, and what the person types
// for the file just shown goes to the shell. Before 8e75977 the pane
// claimed (no press held).
func TestZZLinuxReview5OpenWhileAwayIsUndoneOnReturn(t *testing.T) {
	r, hw, q := zz5TerminalHasKeyboard(t)
	// The person switches to another application.
	r.nat.key = false
	r.sync()
	// The host opens a file: the view is first responder of an inactive
	// window, no report. Then the person alt-tabs back: no press, Fyne
	// holds none, the pointer where it was.
	r.nat.key = true
	r.sync()
	r.ed.focusOps = nil
	r.ed.focused = true // the view takes the keyboard with its window
	r.p.viewFocus(true, embed.FocusReactivate)
	settle(q)
	if !r.ed.focused || r.win.Canvas().Focused() != fyne.Focusable(r.p) {
		t.Errorf("Open while the window was inactive, the person back by alt-tab: view has the keyboard %v (asked %v), Fyne's focus %T; want the view and the pane (no press came with the window: mousePressed %v)",
			r.ed.focused, r.ed.focusOps, r.win.Canvas().Focused(), hw.mousePressed)
	}
}

// MEDIUM. The 1 s after the window comes back are the view's, whether or
// not the view had anything to retake. The commit names the gap for "a
// Fyne press brought the window back"; it needs no press. With the
// terminal focused (the view not first responder: it will report nothing
// by itself) any host call in that second is undone:
//
//   - the person picks a file in another window of the host (a second
//     Fyne window, a native file dialog, a quick-open palette of its own)
//     and the host opens it as that window closes: the main window became
//     key a few milliseconds before Open, every time;
//   - the person alt-tabs back as the agent's `open` lands.
//
// Each time the keyboard stays in the terminal.
func TestZZLinuxReview5HostOpenAfterReturnWithoutAPress(t *testing.T) {
	r, hw, q := zz5TerminalHasKeyboard(t)
	r.nat.key = false
	r.sync()
	r.nat.key = true // the other window closed, or alt-tab: no press
	r.sync()
	r.sync() // several looks later, the view silent (it is not first responder)
	r.ed.focusOps = nil
	r.ed.focused = true // Editor.Open
	r.p.viewFocus(true, embed.FocusHost)
	settle(q)
	if !r.ed.focused || r.win.Canvas().Focused() != fyne.Focusable(r.p) {
		t.Errorf("Open just after the window came back without a press: view has the keyboard %v (asked %v), Fyne's focus %T; want the view and the pane (R45: a host's call is the newest act; mousePressed %v)",
			r.ed.focused, r.ed.focusOps, r.win.Canvas().Focused(), hw.mousePressed)
	}
}

// MEDIUM (plausible; not shown on a display). The same second at start-up.
// The pane's sync runs from New, before the window is shown or key: the
// first looks find isKey false (no handle yet on X11; on macOS the
// application not active yet), so the window "comes back" when it first
// appears. A host that does what the package's own example does,
// p.Editor().Open(...) after New with no canvas.Focus(pane), loses the
// keyboard its first Open asked for unless the pointer happens to be over
// the view: the report arrives within the second, Fyne's focus is nothing,
// and the pane blurs the view. (cmd/miniharness also calls
// Canvas().Focus(pane) in OnStarted, which hides it there.)
func TestZZLinuxReview5FirstOpenAtStartIsUndone(t *testing.T) {
	r := newRig(t, nil)
	r.nat.isX11, r.nat.ptrOK = true, true
	r.pointerAt(false)
	r.nat.key = false // the window is not up yet
	r.sync()
	r.nat.key = true // shown and active
	r.sync()
	r.ed.focused = true // the Open made before the window was up takes effect
	r.p.viewFocus(true, embed.FocusReactivate)
	settle(r.q)
	if !r.ed.focused || r.win.Canvas().Focused() != fyne.Focusable(r.p) {
		t.Errorf("the host's first Open as the window appears: view has the keyboard %v (asked %v), Fyne's focus %T; want the view and the pane",
			r.ed.focused, r.ed.focusOps, r.win.Canvas().Focused())
	}
}

// LOW. The other side of the clock: a retake handled more than 1 s after
// the pane first saw the window key is taken for the person's or the
// host's act. backAt is stamped by a sync on the main loop; the report is
// a later main-loop call. A main loop that stalls between the two (the
// terminal redrawing a burst of output as the window is exposed, a slow or
// loaded machine, the first frame after a long sleep) makes the view's own
// retake claim Fyne's focus from the terminal the person clicked to come
// back, and end that click's press: keys go to the editor (linux review
// 3's failure again, now load-dependent).
func TestZZLinuxReview5LateRetakeBeatsThePersonsPress(t *testing.T) {
	r, hw, q := refocusRig(t)
	r.nat.key = false
	r.p.FocusLost()
	r.ed.focused = false
	r.p.viewFocus(false, embed.FocusLost)
	settle(q)
	// Back by a press on the entry; a sync sees the window key.
	r.pointerAt(false)
	r.p.hostPress() // the native layer reports the person's press first (OnHostPress, R46)
	hw.mousePressed, hw.mouseClickCount = r.left, 1
	r.win.Canvas().Focus(r.left)
	settle(q)
	r.nat.key = true
	r.sync()
	// The main loop is busy for a while (formerly: longer than the 1 s
	// retake window) before it takes the view's report. R46: no clock.
	r.ed.focused = true // the view's retake
	r.p.viewFocus(true, embed.FocusReactivate)
	settle(q)
	r.deliver()
	if r.ed.focused || r.win.Canvas().Focused() != fyne.Focusable(r.left) {
		t.Errorf("a retake handled 1.5 s after the window came back by a press on the entry: view has the keyboard %v, Fyne's focus %T; want the entry (the person's press)",
			r.ed.focused, r.win.Canvas().Focused())
	}
	if hw.mousePressed != fyne.CanvasObject(r.left) {
		t.Errorf("the late retake ended the person's press on the entry (mousePressed %v): its Tapped never comes", hw.mousePressed)
	}
}
