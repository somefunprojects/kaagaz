package host

import (
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type fg struct {
	pg    atomic.Int64
	shell atomic.Bool
}

func (f *fg) get() (int, bool, bool) { return int(f.pg.Load()), f.shell.Load(), true }

// -submit with the shell at its prompt (it turns 2004 on too): the batch
// is typed, never entered as a command.
func TestSubmitNeverEntersIntoTheShell(t *testing.T) {
	term := &fakeTerm{}
	f := &fg{}
	f.pg.Store(100)
	f.shell.Store(true)
	h := &Terminal{Submit: true}
	h.SetTerminal(term)
	h.SetForeground(f.get)
	h.Output([]byte("$ \x1b[?2004h"))
	if err := h.Type("x"); err != nil {
		t.Fatal(err)
	}
	if got := term.String(); got != pasteStart+"x"+pasteEnd || !h.Waiting() {
		t.Fatalf("typed %q, waiting %v: want the paste, no enter", got, h.Waiting())
	}
	// Without a way to tell the foreground, no enter either.
	term2 := &fakeTerm{}
	h2 := &Terminal{Submit: true}
	h2.SetTerminal(term2)
	h2.Output([]byte("\x1b[?2004h"))
	h2.Type("x")
	if term2.String() != pasteStart+"x"+pasteEnd {
		t.Fatalf("typed %q with the foreground unknown", term2.String())
	}
}

// A program that turned 2004 on and died without turning it off: the
// shell in its place has not, so the batch is not typed as a paste.
func TestPasteModeOfAProgramGoneIsOff(t *testing.T) {
	f := &fg{}
	f.pg.Store(200) // the agent
	var clip []string
	h := &Terminal{Clipboard: func(s string) { clip = append(clip, s) }}
	h.SetTerminal(&fakeTerm{})
	h.SetForeground(f.get)
	h.Output([]byte("\x1b[?2004h"))
	if !h.PasteMode() {
		t.Fatal("paste mode not seen")
	}
	f.pg.Store(100) // the agent died; the shell (no 2004) is back
	f.shell.Store(true)
	if h.PasteMode() {
		t.Fatal("the dead program's paste mode is still taken as on")
	}
	h.Type("x")
	if len(clip) != 1 {
		t.Fatal("not on the clipboard")
	}
}

// The clipboard batch is taken only by Confirm (the Taken button): not by
// its own paste and enter, which may have gone anywhere, nor by another
// command.
func TestClipboardBatchTakenOnlyByConfirm(t *testing.T) {
	taken := make(chan struct{}, 4)
	h := &Terminal{Clipboard: func(string) {}, Taken: func() { taken <- struct{}{} }}
	h.SetTerminal(&fakeTerm{})
	h.Type("a.go:3 \"why?\"\n")
	h.UserInput([]byte("ls\r"))
	h.UserInput([]byte("a.go:3 \"why?\"\r"))
	if !h.Waiting() {
		t.Fatal("an enter took the clipboard batch")
	}
	h.Confirm()
	select {
	case <-taken:
	case <-time.After(5 * time.Second):
		t.Fatal("Confirm did not take it")
	}
	h.Confirm() // nothing waiting: no take
	select {
	case <-taken:
		t.Fatal("Confirm with nothing waiting was a take")
	case <-time.After(20 * time.Millisecond):
	}
}

// -submit enters only into a known agent, by name; Agents overrides the
// list.
func TestSubmitOnlyIntoAKnownAgent(t *testing.T) {
	for _, c := range []struct {
		program string
		agents  []string
		enter   bool
	}{
		{"claude", nil, true},
		{"goose", nil, true},
		{"bash", nil, false},
		{"ssh", nil, false},
		{"tmux", nil, false},
		{"docker", nil, false},
		{"", nil, false}, // unknown
		{"myagent", []string{"myagent"}, true},
		{"claude", []string{"myagent"}, false},
	} {
		term := &fakeTerm{}
		h := &Terminal{Submit: true, Agents: c.agents, Program: func(int) string { return c.program }}
		h.SetTerminal(term)
		h.SetForeground(func() (int, bool, bool) { return 200, false, true })
		h.Output([]byte("\x1b[?2004h"))
		h.Type("x")
		if got := strings.HasSuffix(term.String(), "\r"); got != c.enter {
			t.Errorf("%q (agents %v): enter %v, want %v", c.program, c.agents, got, c.enter)
		}
	}
}

func TestProgramName(t *testing.T) {
	for args, want := range map[string]string{
		"/usr/local/bin/claude\n":                      "claude",
		"claude --resume":                              "claude",
		"node /usr/local/lib/node_modules/.bin/gemini": "gemini",
		"node --no-warnings /opt/bin/codex":            "codex",
		"/usr/bin/python3.12 /home/u/.local/bin/aider": "aider",
		"-bash":      "-bash",
		"/bin/sh -i": "sh",
		"ssh claude": "ssh",
		"":           "",
	} {
		if got := programName(args); got != want {
			t.Errorf("programName(%q) = %q, want %q", args, got, want)
		}
	}
}

// A typed batch cleared from the line (ctrl-U) is not taken by the next
// enter.
func TestClearedLineIsNotTaken(t *testing.T) {
	h := &Terminal{}
	h.SetTerminal(&fakeTerm{})
	h.Type("one")
	h.UserInput([]byte{0x15})
	h.UserInput([]byte("ls\r"))
	if !h.Waiting() {
		t.Fatal("an enter after ctrl-U took the cleared batch")
	}
}
