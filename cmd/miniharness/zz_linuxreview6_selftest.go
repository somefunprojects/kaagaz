package main

// Linux review 6 (2026-11-20, d-rev6 at f40dd85). The pane's hostTook is
// "Fyne's focus moved to a host widget", not "the person pressed a host
// widget" (R46). zz6: the host opens a file while the person is in another
// application (zz5a), and the person comes back by clicking the terminal,
// which already has Fyne's focus: nothing moves, the view's retake wins and
// the pane claims Fyne's focus from the terminal the person just clicked.
// fyne-io/terminal focuses itself again from its Tapped, which Fyne holds
// for the double-tap delay: until then the keys go to the editor (a widget
// that focuses on the press only, an Entry, never gets them back:
// embed/fyne TestZZLinuxReview6BackByPressOnTheFocusedHostWidget). It
// happens when Fyne handles the press before the pane handles the view's
// report; both follow the activation within milliseconds, so not in every
// run. With a window manager only (as zz3).
//
//	testrig/vm/embed.sh -c wm

import (
	"fmt"
	"os"
	"time"

	"fyne.io/fyne/v2"

	"github.com/somefunprojects/kaagaz/embed"
)

func (s *selfTest) zzLinuxReview6OpenAwayBackByTerminal() {
	if os.Getenv("WAYLAND_DISPLAY") != "" {
		fmt.Println("NOTE zz6 open while away, back by a click on the terminal: skipped (XWayland, as zz3)")
		return
	}
	const name = "zz6 open while the window is inactive, back by a click on the terminal"
	probe := []rune("uiop")
	defer func() { // the checks after start from the editor
		s.clickOn(s.pane)
		main0(func() { s.win.Canvas().Focus(s.pane) })
		waitFor(2*time.Second, func() bool { view, _ := s.focus(); return view })
	}()
	closeIt, ok := s.zz5Away(name, &probe)
	if !ok {
		return
	}
	defer closeIt()
	if err := s.pane.Editor().Open(s.file, embed.Lines{}); err != nil {
		s.check(name+": Open", false, "%v", err)
		return
	}
	time.Sleep(500 * time.Millisecond)
	s.clickNow(s.term)
	if !s.zz5Back() {
		fmt.Printf("NOTE %s: skipped (the click did not give the window the keyboard: %s)\n", name, s.keyInfo())
		return
	}
	// Well after the activation and the view's report, well before the
	// terminal's held Tapped (the double-tap delay, 300 ms).
	time.Sleep(120 * time.Millisecond)
	view, fy := s.focus()
	s.check(name+": the terminal has the keyboard 120 ms after the click", !view && fy == fyne.Focusable(s.term),
		"view %v, Fyne's focus %T; %s", view, fy, s.keyInfo())
	time.Sleep(fyne.CurrentApp().Driver().DoubleTapDelay() + 300*time.Millisecond)
	view, fy = s.focus()
	fmt.Printf("NOTE %s: after the double-tap delay view %v, Fyne's focus %T\n", name, view, fy)
}
