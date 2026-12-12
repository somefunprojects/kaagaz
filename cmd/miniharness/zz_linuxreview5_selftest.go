package main

// Linux review 5 (2026-11-20, d-rev5 at 17172a2). MEDIUM, both. The pane
// (8e75977, viewFocus / retake) takes every report of the view's keyboard
// within 1 s of the window coming back, pointer off the view, for the
// view's own retake, and undoes it when Fyne's focus is off the pane ("a
// press on Fyne came with the window"). No press is needed for either:
//
//   - zz5a: the host opens a file while the person is in another
//     application (the agent's ordinary case), and the person comes back
//     without a press (alt-tab; here the other window closes). Open made
//     the view first responder; it takes the keyboard with the window, and
//     the pane gives it back to the terminal;
//   - zz5b: the window comes back without a press and the host opens a
//     file right then (the file was picked in another window of the host;
//     an agent's open landing as the person alt-tabs back).
//
// Both FAIL 3 of 3 runs under openbox at 17172a2 and pass on the pane of
// 5aa792d (before 8e75977): regressions of that commit.
// embed/fyne's TestZZLinuxReview5* are the same without a display. With a
// window manager only (as zz3).
//
//	testrig/vm/embed.sh -c wm

import (
	"fmt"
	"os"
	"time"

	"fyne.io/fyne/v2"

	"github.com/somefunprojects/kaagaz/cmd/miniharness/internal/synth"
	"github.com/somefunprojects/kaagaz/embed"
)

// zz5Away: the terminal has the keyboard (pointer over it, no tap held),
// then another application has it. closeIt gives it back; ok false: skip.
func (s *selfTest) zz5Away(name string, probe *[]rune) (closeIt func(), ok bool) {
	s.clickOn(s.term)
	time.Sleep(fyne.CurrentApp().Driver().DoubleTapDelay() + 300*time.Millisecond)
	if ok, detail := s.keysTo(false, s.term, probe); !ok {
		s.check(name+": precondition, the terminal has the keyboard", false, "%s", detail)
		return nil, false
	}
	var other func()
	main0(func() { other, ok = synth.Elsewhere() })
	closeIt = func() { main0(other) }
	if !ok {
		closeIt()
		fmt.Printf("NOTE %s: skipped (no window manager to give another window the keyboard)\n", name)
		return nil, false
	}
	waitFor(2*time.Second, func() bool { var k bool; main0(func() { k, _ = synth.KeyInfo(s.ns) }); return !k })
	time.Sleep(300 * time.Millisecond) // the pane's sync has seen the window inactive
	return closeIt, true
}

// zz5Back: the window has the keyboard again.
func (s *selfTest) zz5Back() bool {
	return waitFor(3*time.Second, func() bool { var k bool; main0(func() { k, _ = synth.KeyInfo(s.ns) }); return k })
}

func (s *selfTest) zzLinuxReview5OpenAroundWindowReturn() {
	if os.Getenv("WAYLAND_DISPLAY") != "" {
		fmt.Println("NOTE zz5 open around the window's return: skipped (XWayland, as zz3)")
		return
	}
	probe := []rune("hjkl")
	defer func() { // the checks after start from the editor
		s.clickOn(s.pane)
		main0(func() { s.win.Canvas().Focus(s.pane) })
		waitFor(2*time.Second, func() bool { view, _ := s.focus(); return view })
	}()

	const a = "zz5a open while the window is inactive, back without a press"
	if closeIt, ok := s.zz5Away(a, &probe); ok {
		err := s.pane.Editor().Open(s.file, embed.Lines{})
		time.Sleep(500 * time.Millisecond)
		closeIt()
		switch {
		case err != nil:
			s.check(a+": Open", false, "%v", err)
		case !s.zz5Back():
			fmt.Printf("NOTE %s: skipped (the window manager did not give the window the keyboard back: %s)\n", a, s.keyInfo())
		default:
			ok, detail := s.keysTo(true, s.pane, &probe)
			s.check(a+": the editor has the keyboard", ok, "%s; %s", detail, s.keyInfo())
		}
	}

	const b = "zz5b open right after the window came back without a press"
	if closeIt, ok := s.zz5Away(b, &probe); ok {
		closeIt()
		if !s.zz5Back() {
			fmt.Printf("NOTE %s: skipped (the window manager did not give the window the keyboard back: %s)\n", b, s.keyInfo())
			return
		}
		time.Sleep(150 * time.Millisecond) // a few of the pane's syncs
		if err := s.pane.Editor().Open(s.file, embed.Lines{}); err != nil {
			s.check(b+": Open", false, "%v", err)
			return
		}
		ok, detail := s.keysTo(true, s.pane, &probe)
		s.check(b+": the editor has the keyboard", ok, "%s; %s", detail, s.keyInfo())
	}
}
