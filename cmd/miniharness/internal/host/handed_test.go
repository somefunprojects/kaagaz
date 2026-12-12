package host

import (
	"errors"
	"testing"
)

// LastHanded says how Type gave each batch, for the window's status line.
func TestLastHanded(t *testing.T) {
	h := &Terminal{Program: func(int) string { return "claude" }}
	if err := h.Type("x"); !errors.Is(err, ErrNotRunning) || h.LastHanded() != HandedNot {
		t.Fatalf("not running: %v, %d", err, h.LastHanded())
	}
	h.SetTerminal(&fakeTerm{})
	if h.Type("x"); h.LastHanded() != HandedOneLine {
		t.Fatalf("no paste mode, no clipboard: %d", h.LastHanded())
	}
	h.Output([]byte("\x1b[?2004h"))
	if h.Type("x"); h.LastHanded() != HandedPasted {
		t.Fatalf("paste mode: %d", h.LastHanded())
	}
	h.Submit = true
	h.SetForeground(func() (int, bool, bool) { return 200, false, true })
	h.Output([]byte("\x1b[?2004h"))
	if h.Type("x"); h.LastHanded() != HandedSubmitted {
		t.Fatalf("agent in front with Submit: %d", h.LastHanded())
	}
	h.Clipboard = func(string) {}
	h.Output([]byte("\x1b[?2004l"))
	if h.Type("x"); h.LastHanded() != HandedClipboard {
		t.Fatalf("paste mode off, clipboard: %d", h.LastHanded())
	}
}

// WaitingOn says where the batch that still waits is, so a held batch's
// line names what takes it (linux review 3: Enter never takes a batch on
// the clipboard).
func TestWaitingOn(t *testing.T) {
	h := &Terminal{Clipboard: func(string) {}}
	h.SetTerminal(&fakeTerm{})
	if h.WaitingOn() != HandedNot {
		t.Fatal("nothing typed yet")
	}
	h.Type("x")
	if h.WaitingOn() != HandedClipboard {
		t.Fatalf("on the clipboard: %d", h.WaitingOn())
	}
	h.UserInput([]byte("x\r"))
	if h.WaitingOn() != HandedClipboard {
		t.Fatalf("Enter took a batch on the clipboard: %d", h.WaitingOn())
	}
	h.Confirm()
	if h.WaitingOn() != HandedNot {
		t.Fatal("Taken did not take it")
	}
	h.Output([]byte("\x1b[?2004h"))
	h.Type("y")
	if h.WaitingOn() != HandedPasted {
		t.Fatalf("pasted into the line: %d", h.WaitingOn())
	}
}
