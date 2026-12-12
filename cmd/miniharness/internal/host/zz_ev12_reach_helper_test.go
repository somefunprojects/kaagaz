package host

// The typing route for embed's zz_ev12_reach_miniharness_test.go: this
// Terminal, unchanged, over a fake terminal, in a process of its own (embed
// cannot import this module). It opens nothing: no pty, no window, and the
// clipboard is a string.

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"os"
	"testing"
)

type ev12Ask struct {
	Op   string // "mode", "type", "input"
	Mode string // paste, submit, clipboard, oneline, down
	Text string
}

type ev12Told struct {
	Typed, Clip        string
	Waiting, Took      bool
	NotRunning, Failed bool
}

func TestEv12TypingRouteHelper(t *testing.T) {
	if os.Getenv("EV12_TYPING_ROUTE") == "" {
		t.Skip("embed's miniharness reach test runs it")
	}
	in := bufio.NewReader(os.NewFile(3, "asks"))
	out := json.NewEncoder(os.NewFile(4, "told"))
	dec := json.NewDecoder(in)
	var term *fakeTerm
	var clip string
	var tty *Terminal
	taken := make(chan struct{}, 8)
	for {
		var a ev12Ask
		if err := dec.Decode(&a); err != nil {
			if errors.Is(err, io.EOF) {
				return
			}
			t.Fatal(err)
		}
		var told ev12Told
		switch a.Op {
		case "mode":
			term, clip = &fakeTerm{}, ""
			tty = &Terminal{Submit: a.Mode == "submit", Program: func(int) string { return "claude" }, Taken: func() { taken <- struct{}{} }}
			if a.Mode == "clipboard" {
				tty.Clipboard = func(s string) { clip = s }
			}
			if a.Mode != "down" {
				tty.SetTerminal(term)
			}
			tty.SetForeground(func() (int, bool, bool) { return 200, false, true })
			if a.Mode == "paste" || a.Mode == "submit" {
				tty.Output([]byte("\x1b[?2004h"))
			}
		case "type":
			err := tty.Type(a.Text)
			told.NotRunning = errors.Is(err, ErrNotRunning)
			told.Failed = err != nil
		case "input":
			was := tty.Waiting()
			if a.Text == "" {
				tty.Confirm()
			} else if _, err := tty.UserInput([]byte(a.Text)); err != nil {
				told.Failed = true
			}
			if was && !tty.Waiting() {
				<-taken
				told.Took = true
			}
		}
		told.Typed, told.Clip, told.Waiting = term.String(), clip, tty.Waiting()
		if err := out.Encode(told); err != nil {
			t.Fatal(err)
		}
	}
}
