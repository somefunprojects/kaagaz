package fyneembed

// Linux review 4 (2026-11-20, d-rev4 at 5aa792d): the review-3 pane fix
// (05365d9). viewFocus now decides from two things read when the view's
// report arrives: where the pointer is, and whether Fyne's window holds a
// press (mousePressed) while Fyne's focus is off the pane. Neither says why
// the view has the keyboard. Both tests FAIL at 5aa792d; they run on macOS
// and Linux alike (the pane's code is the same, and macOS's native.pointer
// answers too).
//
//	cd embed/fyne && go test -run TestZZLinuxReview4 .

import (
	"testing"

	"fyne.io/fyne/v2"

	"github.com/somefunprojects/kaagaz/embed"
)

// MEDIUM. "Fyne holds a press" is read as "the person's newest act is a
// press on a Fyne widget". Fyne's mousePressed is not that:
//
//   - after a drag it is never cleared. Fyne's GLFW window (v2.8.2,
//     window.go processMouseClicked) sets mousePressed on the press and
//     clears it only in mouseClickedHandleTapDoubleTap, which a release that
//     ends a drag skips (!mouseDragStarted). Fyne's terminal and its Entry
//     are Tappable and Draggable: once the person has selected text in the
//     terminal with the mouse, mousePressed is the terminal until the next
//     click on a Fyne widget, minutes later or never;
//   - it is set for the whole double-tap wait after any click on the
//     terminal, and while a button is down.
//
// In that state every OnFocus(true) that is not a press in the view is
// taken for the view's own retake on window activation and undone: the
// pane blurs the view and does not claim Fyne's focus. But the view also
// reports the keyboard when the host asks for it without Fyne's focus:
// embed.Editor.Open (show(path, lines, focus=true) -> Focus), Editor.Focus.
// So after a mouse selection in the terminal, a file the host opens in the
// editor (the agent names a file, the person types a command that opens
// one) no longer gets the keyboard: it stays in the terminal, and what the
// person types for the editor goes to the shell. Before 05365d9 the pane
// claimed Fyne's focus for the view (onViewFocus: actClaim). macOS too.
func TestZZLinuxReview4OpenAfterTerminalSelectionLosesTheKeyboard(t *testing.T) {
	r, hw, q := refocusRig(t)
	// The person selects text in the entry (the terminal) with the mouse:
	// the press focuses it and stays in mousePressed after the drag's
	// release; the click count is not touched.
	r.pointerAt(false)
	r.p.hostPress() // the native layer reports the person's press first (OnHostPress, R46)
	hw.mousePressed = r.left
	r.win.Canvas().Focus(r.left)
	settle(q)
	r.deliver() // the blur the pane asked for
	if r.ed.focused {
		t.Fatal("precondition: the entry has the keyboard")
	}
	// Later, the window active all along and no press since, the host
	// opens a file: Editor.Open gives the view the keyboard, and the view
	// reports it. The pointer is where the person left it, over the entry.
	r.ed.focusOps = nil
	r.ed.focused = true
	r.p.viewFocus(true, embed.FocusHost)
	settle(q)
	if !r.ed.focused || r.win.Canvas().Focused() != fyne.Focusable(r.p) {
		t.Errorf("the host opened a file in the editor after a mouse selection in the terminal: view has the keyboard %v (asked %v), Fyne's focus %T; want the view with the keyboard and Fyne's focus on the pane (a press that ended with the drag is not the person's newest act)",
			r.ed.focused, r.ed.focusOps, r.win.Canvas().Focused())
	}
}

// LOW. The pointer is asked when the report arrives, not when the press
// happened. On X11 the report of a press in the view comes after the view's
// goroutine, giosurface's queue, a server grab and several round trips, a
// FocusIn read by Gio, and Fyne's main loop taking the queued call: a
// pointer that has left the view by then (a click near the pane's edge and
// a move on, a main loop busy drawing terminal output) makes the press
// "not in the view". With a press Fyne still holds for the terminal (R45's
// own case: the terminal clicked within the double-tap delay) the person's
// click into the editor is then undone, and their keys go to the shell,
// which is what R45 forbids.
func TestZZLinuxReview4PressInViewThenPointerLeaves(t *testing.T) {
	r, hw, q := refocusRig(t)
	r.pointerAt(false)
	r.p.hostPress() // the native layer reports the person's press first (OnHostPress, R46)
	hw.mousePressed, hw.mouseClickCount = r.left, 1
	r.win.Canvas().Focus(r.left)
	settle(q)
	r.deliver()
	if r.ed.focused {
		t.Fatal("precondition: the entry has the keyboard")
	}
	// The person presses the view (the view takes the keyboard on the
	// press) and the pointer has moved off it when the report is handled.
	r.ed.focused = true
	r.pointerAt(false)
	r.p.viewFocus(true, embed.FocusPress)
	settle(q)
	if !r.ed.focused || r.win.Canvas().Focused() != fyne.Focusable(r.p) {
		t.Errorf("a press in the view whose report found the pointer outside it: view has the keyboard %v, Fyne's focus %T; want the view (the person's newest press was in it)",
			r.ed.focused, r.win.Canvas().Focused())
	}
	if hw.mousePressed != nil {
		t.Errorf("the terminal's held press was not ended: its late Tapped still comes (mousePressed %T)", hw.mousePressed)
	}
}
