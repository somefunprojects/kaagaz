package main

// Linux embed review 1 (2026-11-20). The self-test clicks the terminal and,
// well within Fyne's double-tap delay (300 ms on Linux), goes on to click
// the editor and the checks after it. The terminal is DoubleTappable, so
// Fyne holds its Tapped back for the delay and then delivers it: the
// terminal focuses itself (Terminal.Tapped -> canvas.Focus) some checks
// later, whatever the test is doing then. In the guest at b92b43b
// (`testrig/vm/embed.sh -c nowm`, also `cmd/miniharness/selftest-linux.sh
// nowm`, 4/4 runs) it lands between "pane shown" and the dialog and makes
// "dialog gone: back, focused" FAIL (fyne *terminal.Terminal). With
// openbox it does not happen (the WM's click handling apparently lets Fyne
// see the second click and drop the held tap); without a WM the click on
// the editor goes only to Gio's child window, so Fyne still fires the
// terminal's tap: also a product quirk (a click into the editor within
// 300 ms of one on the terminal ends with the terminal focused). This check waits out the
// delay right after "click into editor" and fails when focus has moved:
// the self-test's checks after a click on the terminal do not observe
// what they name until it waits.
//
//	testrig/vm/embed.sh -c wm,nowm   (in the guest; FAIL zz late tap)

import (
	"time"

	"fyne.io/fyne/v2"
)

func (s *selfTest) zzLinuxReview1LateTap() {
	time.Sleep(fyne.CurrentApp().Driver().DoubleTapDelay() + 200*time.Millisecond)
	view, fy := s.focus()
	s.check("zz late tap", view && fy == fyne.Focusable(s.pane),
		"after the double-tap delay: view %v fyne %T (a held-back Tapped on the terminal took the focus)", view, fy)
}
