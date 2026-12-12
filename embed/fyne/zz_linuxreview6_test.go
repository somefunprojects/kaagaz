package fyneembed

// Linux review 6 (2026-11-20, d-rev6 at f40dd85): the cause table of R46
// (viewWins) and the flag it reads, hostTook. The table is sound for the
// rows it has; the flag is not "the person pressed a host widget during
// this activation" (R46's words) but "Fyne's focused object changed to a
// host widget, as some later look of the pane found it, since a look found
// the window inactive". Each test is a case where the two differ. All FAIL
// at f40dd85; same pane code on macOS and Linux.
//
//	cd embed/fyne && go test -run TestZZLinuxReview6 .
//
// Fixed in d-fix6: hostTook is set only by the native layer's report of a
// press on the host side (Pane.hostPress, embed.Options.OnHostPress),
// ordered with the view's focus reports. The first test's rig now emits
// that report with the person's press, as the platform does; the other two
// make no press and are unchanged.

import (
	"testing"

	"fyne.io/fyne/v2"

	"github.com/somefunprojects/kaagaz/embed"
)

// MEDIUM (hosts with an Entry; a 300 ms slip with fyne-io/terminal, whose
// held Tapped focuses it again). The press that brings the window back
// lands on the host widget that already has Fyne's focus: Fyne's focus
// does not move (Canvas.Focus of the focused object does nothing), so
// hostTook stays false and the view's retake wins. The view is first
// responder there only after a host call made while the window was away,
// the agent's ordinary case (linux review 5's zz5a): the host opens a file
// while the person is in another application, and the person comes back by
// clicking the entry they were typing in. R46: "a re-activation retake
// loses to a press the person made on a host widget during that
// activation". The pane claims Fyne's focus from the entry instead, and
// what the person types goes to the editor. (On X11 this is the order
// "Fyne handled the press before the view's report", both come within a
// millisecond of the activation; on macOS the press is handled in the
// same event turn as the window becoming key, before the report.)
func TestZZLinuxReview6BackByPressOnTheFocusedHostWidget(t *testing.T) {
	r, hw, q := zz5TerminalHasKeyboard(t)
	r.nat.key = false // the person is in another application
	r.sync()
	// The host opens a file: the view is first responder of an inactive
	// window, nothing reported. The person clicks the entry to come back.
	r.p.hostPress() // the native layer reports the person's press first (OnHostPress, R46)
	hw.mousePressed, hw.mouseClickCount = r.left, 1
	r.win.Canvas().Focus(r.left) // already focused: nothing moves
	settle(q)
	r.nat.key = true
	r.ed.focused = true // the view takes the keyboard with its window
	r.p.viewFocus(true, embed.FocusReactivate)
	settle(q)
	if !r.ed.focused {
		r.deliver() // the blur the pane asked for
	}
	wantEntry(t, r, hw, "Open while away, back by a press on the entry that had Fyne's focus")
}

// LOW-MEDIUM. hostTook counts a move of Fyne's focus made by the host's
// code, and one made while the window is inactive is never forgotten (the
// reset is the first look that finds the window inactive; later looks
// while it stays inactive keep the flag). A host that focuses its terminal
// and then opens a file, both before its window is up or while the person
// is elsewhere (start-up with a file argument; an agent's "run, then show
// the file"), loses the Open: the view's keyboard arrives as a
// reactivation and the pane gives it back. With the window active the same
// two calls leave the editor with the keyboard (cause host). No press was
// made by anyone. causetable_test's TestCauseFirstOpenAtStart is this
// without the host's Focus.
func TestZZLinuxReview6HostFocusWhileAwayThenOpen(t *testing.T) {
	r, hw, q := refocusRig(t)
	r.nat.key = false // the person is in another application
	r.p.FocusLost()
	r.ed.focused = false
	r.p.viewFocus(false, embed.FocusLost)
	r.sync()
	r.win.Canvas().Focus(r.left) // the host's code, not the person
	r.sync()
	r.deliver() // the view was blurred for it
	// Then the host opens a file (Editor.Open: the view is first responder
	// again), and the person alt-tabs back.
	r.nat.key = true
	r.sync()
	r.ed.focusOps = nil
	r.ed.focused = true
	r.p.viewFocus(true, embed.FocusReactivate)
	settle(q)
	wantView(t, r, hw, "host Focus(entry) then Open, both while the window was away; back by alt-tab", true)
}

// LOW. The two notes are taken in the wrong order in one look: noteWindow
// (resets hostTook when it finds the window inactive) runs before
// noteHostFocus (sets it for a move seen now). A move of Fyne's focus made
// before the window left, and not yet seen, is counted as made after it.
// Between two host widgets no FocusLost of the pane runs, so the next look
// is the 50 ms sync: a click on a host widget that also takes the window
// away (a button or list row that opens another window or a native dialog
// from its MouseDown, a shortcut handled by a host widget), then zz5a
// (Open while away, back without a press): the Open is undone.
func TestZZLinuxReview6FocusMovedJustBeforeTheWindowLeft(t *testing.T) {
	r := newRig(t, nil)
	r.nat.isX11 = true
	hw := &zzHeldWin{Window: r.win}
	r.p.win = hw
	r.sync() // nothing focused, the window active
	r.win.Canvas().Focus(r.left)
	r.nat.key = false // before the pane's next look
	r.sync()
	r.sync()
	// Open while away; back by alt-tab.
	r.nat.key = true
	r.sync()
	r.ed.focused = true
	r.p.viewFocus(true, embed.FocusReactivate)
	settle(r.q)
	if !r.ed.focused || r.win.Canvas().Focused() != fyne.Focusable(r.p) {
		t.Errorf("a host widget focused just before the window left, Open while away, back by alt-tab: view %v (asked %v), Fyne's focus %T; want the view and the pane",
			r.ed.focused, r.ed.focusOps, r.win.Canvas().Focused())
	}
}
