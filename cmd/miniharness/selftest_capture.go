package main

import (
	"fmt"
	"os"
	"runtime"
	"time"

	"fyne.io/fyne/v2/widget"

	"github.com/somefunprojects/kaagaz/cmd/miniharness/internal/synth"
	"github.com/somefunprojects/kaagaz/embed"
)

// within runs f and returns whether it finished in d. A hang is a FAIL
// with every goroutine's stack, then the process exits: the main thread
// stuck means nothing after (main0, quit) can run either, and the run
// must end non-zero rather than wait for the watchdog.
func (s *selfTest) within(name string, d time.Duration, f func()) {
	done := make(chan struct{})
	go func() { f(); close(done) }()
	select {
	case <-done:
	case <-time.After(d):
		buf := make([]byte, 1<<20)
		buf = buf[:runtime.Stack(buf, true)]
		fmt.Printf("FAIL %-26s hung for %v (the host's UI thread blocked); goroutines:\n%s\nSELFTEST hung\n", name, d, buf)
		if s.tmp != "" {
			os.RemoveAll(s.tmp)
		}
		os.Exit(1)
	}
}

// captureByCheck ticks the harness's "Editor keys" check as a person does
// (a real click: Fyne calls OnChanged on its UI thread, which calls
// Editor.SetCapture there and focuses the pane), then by SetChecked from
// the UI thread, each under a deadline: on Piyush's Mac the tick hung the
// app. Capture on: Cmd-K (a key the host keeps) comments; off: the host's
// palette has it again.
func (s *selfTest) captureByCheck() {
	ed := s.pane.Editor()
	cmdK := func(name string, toEditor bool) {
		n := s.palette.Load()
		s.key("k", keyCodes['k'], synth.Command)
		var st embed.State
		comment := false
		if toEditor {
			st, comment = s.state(2*time.Second, func(st embed.State) bool { return st.Pane == "comment" })
		} else {
			time.Sleep(300 * time.Millisecond)
			st = ed.State()
			comment = st.Pane == "comment"
		}
		host := s.palette.Load() > n
		s.check(name, host != toEditor && comment == toEditor, "host's palette ran %v, comment box %v (pane %q)", host, comment, st.Pane)
		if comment {
			s.key("\x1b", 53, 0)
			s.state(2*time.Second, func(st embed.State) bool { return st.Pane != "comment" })
		}
	}
	focused := func() bool { return waitFor(2*time.Second, func() bool { v, _ := s.focus(); return v }) }

	// By a click on the check.
	var f bool
	s.within("check click: capture on", 5*time.Second, func() { s.clickOn(s.capture); f = focused() })
	s.check("check click: capture on", ed.Capturing() && f, "capturing %v, editor focused %v", ed.Capturing(), f)
	s.within("check click: Cmd-K comments", 5*time.Second, func() { cmdK("check click: Cmd-K comments", true) })
	s.within("check click: capture off", 5*time.Second, func() { s.clickOn(s.capture); f = focused() })
	s.check("check click: capture off", !ed.Capturing() && f, "capturing %v, editor focused %v", ed.Capturing(), f)
	s.within("check click: Cmd-K host", 5*time.Second, func() { cmdK("check click: Cmd-K host", false) })

	// By SetChecked on the UI thread (OnChanged runs there, synchronously).
	set := func(c *widget.Check, on bool) func() { return func() { main0(func() { c.SetChecked(on) }) } }
	s.within("UI thread: capture on", 5*time.Second, func() { set(s.capture, true)(); f = focused() })
	s.check("UI thread: capture on", ed.Capturing() && f, "capturing %v, editor focused %v", ed.Capturing(), f)
	s.within("UI thread: Cmd-K comments", 5*time.Second, func() { cmdK("UI thread: Cmd-K comments", true) })
	s.within("UI thread: capture off", 5*time.Second, set(s.capture, false))
	s.check("UI thread: capture off", !ed.Capturing(), "capturing %v", ed.Capturing())
	s.within("UI thread: Cmd-K host", 5*time.Second, func() { cmdK("UI thread: Cmd-K host", false) })
}
