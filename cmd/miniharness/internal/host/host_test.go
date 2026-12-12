package host

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeTerm is the terminal's input.
type fakeTerm struct {
	mu sync.Mutex
	b  strings.Builder
}

func (f *fakeTerm) Write(p []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.b.Write(p)
}

func (f *fakeTerm) String() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.b.String()
}

func TestBatchIsTypedAndSubmitted(t *testing.T) {
	term := &fakeTerm{}
	h := &Terminal{Submit: true, Taken: func() { t.Error("Taken after a submitted batch") },
		Program: func(int) string { return "claude" }}
	h.SetTerminal(term)
	h.SetForeground(func() (int, bool, bool) { return 200, false, true }) // an agent, not the shell
	h.Output([]byte("$ \x1b[?2004h"))                                     // the program reading the terminal asks for pastes
	if err := h.Type("line one\nline two"); err != nil {
		t.Fatal(err)
	}
	if got, want := term.String(), pasteStart+"line one\rline two"+pasteEnd+"\r"; got != want {
		t.Fatalf("typed %q, want %q", got, want)
	}
	h.UserInput([]byte("\r"))
	time.Sleep(10 * time.Millisecond)
}

func TestUnsubmittedBatchIsTakenByEnter(t *testing.T) {
	term := &fakeTerm{}
	taken := make(chan struct{}, 2)
	h := &Terminal{Taken: func() { taken <- struct{}{} }}
	h.SetTerminal(term)
	h.UserInput([]byte("ls\r")) // no batch waiting: not a take
	if err := h.Type("one"); err != nil {
		t.Fatal(err)
	}
	if strings.HasSuffix(term.String(), "\r") {
		t.Fatal("enter was pressed without Submit")
	}
	h.UserInput([]byte("x"))
	h.UserInput([]byte("\r")) // the person presses enter
	select {
	case <-taken:
	case <-time.After(5 * time.Second):
		t.Fatal("enter after the batch was not a take")
	}
	h.UserInput([]byte("\r"))
	select {
	case <-taken:
		t.Fatal("a second enter was a second take")
	case <-time.After(20 * time.Millisecond):
	}
	if !strings.HasSuffix(term.String(), "x\r\r") {
		t.Fatalf("the person's keys did not reach the terminal: %q", term.String())
	}
}

func TestTerminalNotRunningIsNotTyped(t *testing.T) {
	h := &Terminal{}
	if err := h.Type("x"); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("%v", err)
	}
}

func TestSanitizeCannotEndThePaste(t *testing.T) {
	got := Sanitize("a\x1b[201~rm -rf /\x1b]0;x\x07\tb\r\nc\u009b")
	if strings.ContainsAny(got, "\x1b\x07\n\u009b") {
		t.Fatalf("%q", got)
	}
	if got != "a[201~rm -rf /]0;x\tb\rc" {
		t.Fatalf("%q", got)
	}
}

func TestPasteModeIsFollowedInOutput(t *testing.T) {
	h := &Terminal{}
	h.SetTerminal(&fakeTerm{})
	for _, c := range []struct {
		out  string
		want bool
	}{
		{"hello", false},
		{"\x1b[?1;2004h", true},
		{"\x1b[?20", true}, // split across writes
		{"04l", false},
		{"\x1b[?2004", false},
		{"h", true},
		{"\x1bc", false},                // full reset
		{"\x1b[?2004h\x1b[2004l", true}, // not the private mode
	} {
		h.Output([]byte(c.out))
		if got := h.PasteMode(); got != c.want {
			t.Errorf("after %q: paste mode %v, want %v", c.out, got, c.want)
		}
	}
	h.SetTerminal(&fakeTerm{}) // a new program
	if h.PasteMode() {
		t.Error("paste mode outlived the terminal")
	}
}

func TestWithoutPasteModeNothingCanRun(t *testing.T) {
	term := &fakeTerm{}
	h := &Terminal{Submit: true}
	h.SetTerminal(term)
	if err := h.Type("a\n> rm -rf x\n\tb"); err != nil {
		t.Fatal(err)
	}
	if got := term.String(); got != "a > rm -rf x  b" || !h.Waiting() {
		t.Fatalf("typed %q (waiting %v): want one line, no enter", got, h.Waiting())
	}
	var clip string
	term2 := &fakeTerm{}
	h2 := &Terminal{Submit: true, Clipboard: func(s string) { clip = s }}
	h2.SetTerminal(term2)
	if err := h2.Type("a\nb"); err != nil {
		t.Fatal(err)
	}
	if term2.String() != "" || clip != "a\nb" || !h2.Waiting() {
		t.Fatalf("typed %q, clipboard %q: want the clipboard only", term2.String(), clip)
	}
}
