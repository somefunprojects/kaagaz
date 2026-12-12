package main

// Milestone review (2026-11-21, at 2c890c0). MEDIUM, Wayland
// sessions (XWayland). zz5a's case ("the host opens a file while the
// person is in another application, and the person comes back without a
// press": the editor has the keyboard) where "another application" is not
// an X window: a native Wayland window, or an empty workspace. wlroots'
// X window manager then sets the X focus to None, and embed/fyne's isKey
// (native_linux.go, fyneembed_active) reads None as "no window manager
// gave the keyboard out: the window is active". So the pane never sees the
// window go away, hostTook (the person's press on the terminal, made
// before they left) is never forgotten, and the retake of the view the
// host's Open made first responder loses to that old press: the keys stay
// with the terminal although the host's Open is the newest act (R41: a
// retake loses only to a press made during that activation). giosurface's
// own check (dtx_parent_active) does tell the two apart, by has_wm.
// zz3, zz5 and zz6 are all skipped under XWayland, so no test went away
// and came back there.
//
//	testrig/vm/embed.sh -c wayland

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/dialog"

	"github.com/somefunprojects/kaagaz/cmd/miniharness/internal/synth"
	"github.com/somefunprojects/kaagaz/embed"
)

func (s *selfTest) zzFableOpenAwayOnAnotherWorkspace() {
	const name = "zzfable open while on another workspace, back without a press"
	if os.Getenv("WAYLAND_DISPLAY") == "" {
		fmt.Printf("NOTE %s: skipped (not a Wayland session; zz5a is this case on X11)\n", name)
		return
	}
	socks, _ := filepath.Glob(filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), "sway-ipc.*.sock"))
	if len(socks) == 0 {
		fmt.Printf("NOTE %s: skipped (no sway socket: NOT run)\n", name)
		return
	}
	sway := func(args ...string) error {
		out, err := exec.Command("swaymsg", append([]string{"-s", socks[0]}, args...)...).CombinedOutput()
		if err != nil {
			return fmt.Errorf("swaymsg %v: %v: %s", args, err, out)
		}
		return nil
	}
	probe := []rune("bnmq")
	defer func() { // the checks after start from the editor
		sway("workspace", "1")
		time.Sleep(300 * time.Millisecond)
		s.clickOn(s.pane)
		main0(func() { s.win.Canvas().Focus(s.pane) })
		waitFor(2*time.Second, func() bool { view, _ := s.focus(); return view })
	}()
	// The person works in the terminal.
	s.clickOn(s.term)
	time.Sleep(fyne.CurrentApp().Driver().DoubleTapDelay() + 300*time.Millisecond)
	if ok, detail := s.keysTo(false, s.term, &probe); !ok {
		s.check(name+": precondition, the terminal has the keyboard", false, "%s", detail)
		return
	}
	// They go to another workspace (empty: no X window has the keyboard).
	if err := sway("workspace", "9"); err != nil {
		fmt.Printf("NOTE %s: skipped (%v: NOT run)\n", name, err)
		return
	}
	time.Sleep(500 * time.Millisecond)
	fmt.Printf("NOTE %s: away: %s\n", name, s.keyInfo())
	// The agent opens a file meanwhile.
	if err := s.pane.Editor().Open(s.file, embed.Lines{}); err != nil {
		s.check(name+": Open", false, "%v", err)
		return
	}
	time.Sleep(500 * time.Millisecond)
	// They come back (no press).
	if err := sway("workspace", "1"); err != nil {
		s.check(name+": back", false, "%v", err)
		return
	}
	back := waitFor(3*time.Second, func() bool {
		var resp string
		main0(func() { _, resp = synth.KeyInfo(s.ns) })
		return resp == "host window" || len(resp) > 5 && resp[:5] == "child"
	})
	if !back {
		fmt.Printf("NOTE %s: skipped (the compositor did not give the window the keyboard back: %s)\n", name, s.keyInfo())
		return
	}
	time.Sleep(300 * time.Millisecond)
	ok, detail := s.keysTo(true, s.pane, &probe)
	s.check(name+": the editor has the keyboard", ok, "%s; %s", detail, s.keyInfo())
}

// MEDIUM, with a window manager. The pane's own Focus, called from
// FocusGained when Fyne's window comes back with Fyne's focus on the pane
// (focus.go, onPaneGained), is a host call to giosurface. When the view is
// its window's first responder that is harmless: the view's own retake
// (FocusReactivate) has the keyboard first. When it is not (here: a
// dialog came and went while the person was in another application, so
// the view was hidden, which ends the first responder, and shown again in
// an inactive window), that Focus is the only take, and its cause depends
// on which thread is first: handled before the parent's FocusIn it is a
// FocusReactivate and loses to the person's press on the terminal;
// handled after it (activeSeen already true) it is a FocusHost, which
// always wins, ends the press Fyne holds (R40's clearing) and claims
// Fyne's focus: the person clicked the terminal and the keys go to the
// editor. Observed under openbox, 3 of 3 runs, round 1: FocusHost wins and
// claims, then the blur the pane had already asked (Fyne's focus had gone
// to the terminal on the press) lands, and the pane releases Fyne's focus:
// neither the terminal nor the editor has the keyboard, and the key typed
// is lost. Several rounds: the order is a race.
func (s *selfTest) zzFableDialogGoneWhileAwayBackByTerminal() {
	const name = "zzfable a dialog came and went while away, back by a click on the terminal"
	if os.Getenv("WAYLAND_DISPLAY") != "" {
		fmt.Printf("NOTE %s: skipped (XWayland, as zz3)\n", name)
		return
	}
	probe := []rune("tyui")
	defer func() { // the checks after start from the editor
		s.clickOn(s.pane)
		main0(func() { s.win.Canvas().Focus(s.pane) })
		waitFor(2*time.Second, func() bool { view, _ := s.focus(); return view })
	}()
	const rounds = 6
	for i := 1; i <= rounds; i++ {
		s.clickOn(s.pane)
		main0(func() { s.win.Canvas().Focus(s.pane) })
		if !waitFor(2*time.Second, func() bool { view, fy := s.focus(); return view && fy == fyne.Focusable(s.pane) }) {
			s.check(name+": precondition, the editor has the keyboard", false, "round %d: %s", i, s.keyInfo())
			return
		}
		var closeIt func()
		var ok bool
		main0(func() { closeIt, ok = synth.Elsewhere() })
		if !ok {
			main0(closeIt)
			fmt.Printf("NOTE %s: skipped (no window manager to give another window the keyboard)\n", name)
			return
		}
		waitFor(2*time.Second, func() bool { var k bool; main0(func() { k, _ = synth.KeyInfo(s.ns) }); return !k })
		time.Sleep(300 * time.Millisecond)
		var d dialog.Dialog
		main0(func() {
			d = dialog.NewInformation("self-test", "a dialog while the person is away", s.win)
			d.Show()
		})
		time.Sleep(400 * time.Millisecond)
		main0(func() { d.Hide() })
		time.Sleep(400 * time.Millisecond)
		_, fy := s.focus()
		s.clickNow(s.term)
		back := s.zz5Back()
		time.Sleep(fyne.CurrentApp().Driver().DoubleTapDelay() + 300*time.Millisecond)
		main0(closeIt)
		if !back {
			fmt.Printf("NOTE %s: skipped (the click did not give the window the keyboard: %s)\n", name, s.keyInfo())
			return
		}
		ok, detail := s.keysTo(false, s.term, &probe)
		if !ok || i == rounds {
			s.check(name+": the terminal has the keyboard", ok, "round %d of %d (Fyne's focus before the click %T): %s; %s", i, rounds, fy, detail, s.keyInfo())
			return
		}
	}
}
