package main

// Linux review 3 (2026-11-20, d-rev3-pane at f275167). On X11 the view
// takes the keyboard back by itself when the window manager gives the
// window the focus again. A person who comes back to the window by
// clicking the terminal got the editor: the view's retake claimed Fyne's
// focus and ended the terminal's press, so its held Tapped never came
// (R45: the person's press decides). With a window manager only (without
// one no click gives a window the keyboard; not under XWayland, where
// XTest's click never reaches the compositor).
//
//	cmd/miniharness/selftest-linux.sh wm

import (
	"fmt"
	"os"
	"time"

	"fyne.io/fyne/v2"

	"github.com/somefunprojects/kaagaz/cmd/miniharness/internal/synth"
)

func (s *selfTest) zzLinuxReview3BackByTerminal() {
	if view, _ := s.focus(); !view {
		s.check("zz3 back by a click on the terminal: precondition, editor has the keyboard", false, "it does not")
		return
	}
	if os.Getenv("WAYLAND_DISPLAY") != "" {
		// XTest's click goes to the X clients only: the compositor never
		// sees it, so it gives the window no keyboard (a real click does).
		fmt.Println("NOTE zz3 back by a click on the terminal: skipped (XWayland: the compositor does not see XTest's click)")
		return
	}
	var closeIt func()
	var ok bool
	main0(func() { closeIt, ok = synth.Elsewhere() })
	defer main0(func() { closeIt() })
	if !ok {
		fmt.Println("NOTE zz3 back by a click on the terminal: skipped (no window manager to give another window the keyboard)")
		return
	}
	waitFor(2*time.Second, func() bool { var k bool; main0(func() { k, _ = synth.KeyInfo(s.ns) }); return !k })
	s.clickNow(s.term)
	probe := []rune("qwer")
	ok, detail := s.keysTo(false, s.term, &probe)
	s.check("zz3 back by a click on the terminal: keys go to the terminal", ok, "%s; %s", detail, s.keyInfo())
	time.Sleep(fyne.CurrentApp().Driver().DoubleTapDelay() + 300*time.Millisecond)
	ok, detail = s.keysTo(false, s.term, &probe)
	s.check("zz3 back by a click on the terminal: still the terminal after the double-tap delay", ok, "%s; %s", detail, s.keyInfo())
	main0(func() { s.win.Canvas().Focus(s.pane) }) // the checks after start from the editor
	waitFor(2*time.Second, func() bool { view, _ := s.focus(); return view })
}
