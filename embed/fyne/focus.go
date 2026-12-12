package fyneembed

import "github.com/somefunprojects/kaagaz/embed"

// Two focus systems meet here. AppKit's: the native view has the keyboard
// when it is first responder of the key window (embed's OnFocus says so).
// Fyne's: the canvas's focused object, which gets the keys GLFW delivers.
// The pane is a fyne.Focusable that stands for the view in Fyne's chain,
// and the rules below keep the two in step:
//
//   - the view has the keyboard  => Fyne's focus is the pane;
//   - Fyne's focus moves to the pane (Tab, canvas.Focus) => the view gets
//     the keyboard;
//   - Fyne's focus leaves the pane (a click on a Fyne entry, FocusNext,
//     canvas.Focus elsewhere) => the view gives it back, whether or not the
//     window is active (a view left "first" in an inactive window takes the
//     keyboard, and Fyne's focus, back when the window is activated);
//   - Fyne's focus moves without telling the pane (a pop-up or menu takes
//     it in its overlay's focus manager, and gives it back when it goes:
//     Fyne calls neither FocusLost nor FocusGained) => the pane sees the
//     move at its next sync and acts as if it had been told;
//   - the view takes the keyboard by a click while a pop-up or menu holds
//     Fyne's focus => the pop-up is dismissed, as Fyne dismisses one on a
//     click outside it, and the pane claims Fyne's focus;
//   - ctrl-tab / ctrl-shift-tab in the view => Fyne's next / previous
//     focusable;
//   - the window losing key status changes nothing on either side (AppKit
//     and Fyne both keep their focus for when it comes back);
//   - Fyne's focus let go because the view lost the keyboard (the release
//     above) => nothing more for the view: it gave the keyboard up itself,
//     and a blur sent now arrives after whatever the view did since (on X11
//     with a window manager that focuses on click, a click into the focused
//     view first moves the X focus to the host's window, then the view takes
//     it back: a blur echoing the first half undid the second);
//   - while the view is hidden (an overlay, the pane hidden) it has no
//     keyboard; when it shows again and Fyne's focus is still the pane, it
//     takes the keyboard back.
//
// Why the view took the keyboard decides whether it keeps it (viewWins).
//
// The functions are pure: they map an event and the state around it to the
// actions the pane carries out, so the rules are tested without a display.

// act is one thing the pane does.
type act uint8

const (
	actFocusView   act = iota + 1 // embed.Editor.Focus
	actBlurView                   // embed.Editor.Blur
	actClaim                      // canvas.Focus(pane)
	actRelease                    // canvas.Unfocus()
	actNext                       // canvas.FocusNext()
	actPrev                       // canvas.FocusPrevious()
	actDismiss                    // tap the non-modal overlays away (Fyne's click outside)
	actRestoreView                // embed.Editor.Restore: the window's return, not a host act
)

func (a act) String() string {
	return [...]string{"none", "focus-view", "blur-view", "claim", "release", "next", "prev", "dismiss", "restore-view"}[a]
}

// focusEnv is the state an event meets, read when it happens.
type focusEnv struct {
	windowKey bool // the host window is the key window
	paneFocus bool // the canvas's focused object is the pane
	shown     bool // the view is on screen (not hidden, not under an overlay)
	viewHas   bool // the view has the keyboard (the last OnFocus)
	viewAsked bool // the view has the keyboard or was last asked to take it (Focus; Blur and hiding ask the opposite)
	overlay   bool // a pop-up, menu or dialog is up: Fyne's focus is in its overlay's focus manager
	// paneKept: Fyne's focus stayed on the pane through its last FocusLost
	// (the window's, not a move): a FocusGained now is the window coming
	// back, Fyne restoring its own focus, not a Tab or a host's Focus.
	paneKept bool
	// hostGain: Fyne's focus came to the pane by the host's code or a key
	// (canvas.Focus, Tab), not by the pane's own claim (actClaim, which
	// follows the view's take) nor the window's return (paneKept).
	hostGain bool
}

// viewWins decides a report that the view took the keyboard, by its cause
// (R46) and whether the person pressed on the host side of the window
// since it last went away and since the view's keyboard last won
// (hostTook: the native layer's report of the press, embed's OnHostPress,
// heard in order with the view's reports; never Fyne's focus moving, which
// a press on the focused widget does not do and the host's code does):
//
//	cause        hostTook=false  hostTook=true
//	press        wins            wins
//	host         wins            wins
//	keyboard     wins            wins
//	reactivate   wins            loses
//
// hostTook is ended by a host act after the press (the pane's Focus for
// a host's gain of Fyne's focus): the newest host-side act is then the
// host's call, which wins. The pane's Blur in the key window sets it: the
// newest act took Fyne's focus off the pane, and a retake heard after it
// answers an older Restore.
//
// A loss of the keyboard (FocusLost) is not decided here. A cause this
// table does not know wins, as a host call would.
func viewWins(c embed.FocusCause, hostTook bool) bool {
	return c != embed.FocusReactivate || !hostTook
}

// endsHeldPress: a win for this cause ends a press Fyne holds a Tapped for
// (R45): the person's press in the view, or a host call or key that moved
// the keyboard after it. The view's retake never does: the press that
// brought the window back is the person's, and its Tapped is theirs.
func endsHeldPress(c embed.FocusCause) bool {
	return c != embed.FocusReactivate
}

// onViewFocus: the view gained or lost the keyboard (a click into or out of
// it, Focus, Blur, the window's key status).
func onViewFocus(has bool, e focusEnv) []act {
	switch {
	case has && !e.shown:
		return []act{actBlurView} // never type into a view no one sees
	case has && e.overlay:
		// A click into the view while a pop-up or menu away from it is up
		// (a modal one hides the view): Fyne would dismiss it on a click
		// outside it. Until it goes, Fyne's focus stays in it.
		return []act{actDismiss, actClaim}
	case has && !e.paneFocus:
		return []act{actClaim} // a click into the view: Fyne's widget lets go
	case !has && e.shown && e.windowKey && e.paneFocus:
		// A click on Fyne, outside any focusable: nothing in Fyne has the
		// keys now. (A window that is no longer key keeps its focus.)
		return []act{actRelease}
	}
	return nil
}

// onPaneGained: Fyne's focus came to the pane (Tab into it, canvas.Focus,
// the window or an overlay giving the content its focus back). When it
// never left (paneKept: the window came back), the view's take is the
// window's activation, not the host's act (R46): Restore, which the view
// reports as a retake, so a press the person made on the host side to come
// back (a click on the terminal) wins over it.
//
// A host's gain is passed on even when the view last said it has the
// keyboard (hostGain): that report can be a turn behind. A click on a host
// widget that takes Fyne's focus for a moment (a check box, whose OnChanged
// then focuses the pane again) takes the keyboard from the view on the
// press, and the view's report of that loss reaches the pane after the
// gain. The view orders the Focus after its own loss and reports the take
// (a host call, which wins): the late loss releases Fyne's focus, the take
// claims it back, and the keyboard is never left with no one (R46: order
// of the view's own reports, no clock). Focus on a view that has the
// keyboard changes nothing.
func onPaneGained(e focusEnv) []act {
	switch {
	case e.shown && !e.viewHas && e.paneKept:
		return []act{actRestoreView}
	case e.shown && !e.viewHas, e.shown && e.hostGain && !e.paneKept:
		return []act{actFocusView}
	}
	return nil
}

// onPaneLost: Fyne said FocusLost, and its focus has settled since (the
// pane reads it after the event: Fyne calls FocusLost before it changes its
// focused object, and also when the window loses focus, which keeps it).
// Focus moved off the pane: the view gives up the keyboard, active window
// or not, whatever it last reported (a view that lost the keyboard with
// its window still means to take it back with the window). Unless the pane
// released Fyne's focus since the FocusLost (released), mirroring the
// view's loss: the view is already where the move says, and only a later
// take of its own could be undone. That includes a FocusLost raised before
// the release (on X11 the window's, as the view took the keyboard) and
// decided after it.
func onPaneLost(e focusEnv, released bool) []act {
	if !e.paneFocus && !released {
		return []act{actBlurView}
	}
	return nil
}

// onFyneFocusMoved: at a sync, Fyne's focused object is not what it was at
// the last one. Fyne moves it without telling the pane when an overlay
// comes or goes; for moves it did tell, the view is already where it
// should be and this asks nothing.
func onFyneFocusMoved(e focusEnv) []act {
	switch {
	case !e.paneFocus && e.viewAsked:
		return []act{actBlurView}
	case e.paneFocus && e.shown && e.windowKey && !e.viewAsked:
		return []act{actFocusView}
	}
	return nil
}

// onFocusOut: ctrl-tab (backward: ctrl-shift-tab) in the view. The view has
// already given the keyboard to the window's content view.
func onFocusOut(backward bool) []act {
	if backward {
		return []act{actPrev}
	}
	return []act{actNext}
}

// afterFocusOut: the chain moved. If it came back to the pane (the only
// focusable in the window), the view takes the keyboard again.
func afterFocusOut(e focusEnv) []act {
	if e.paneFocus && e.shown {
		return []act{actFocusView}
	}
	return nil
}

// onShown: the view was shown or hidden.
func onShown(shown bool, e focusEnv) []act {
	if shown && e.windowKey && e.paneFocus && !e.viewHas {
		return []act{actFocusView}
	}
	return nil
}
