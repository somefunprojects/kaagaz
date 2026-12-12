//go:build unix

package host

// Adversarial review 3 (d-rev3-embed) of 38d8e74. Each test fails only
// because of a defect; see the comment on each.

import (
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"
)

// PtyForeground says "not the shell" for any program the login shell runs
// as a job. A shell started from it is such a job: `bash`, `ssh host`,
// `tmux`, `docker exec -it c bash`, `nix-shell`. At its prompt that shell
// turns 2004 on (bash >= 5.1 by default), -submit sees "paste on, not the
// shell" and presses enter: the batch's lines run as commands, which is
// exactly what -submit was fixed to never do (and R25 moves agents to
// remote machines, i.e. ssh). Here: a nested /bin/sh -i at its prompt.
func TestZZReview3SubmitEntersIntoANestedShell(t *testing.T) {
	c := exec.Command("/bin/sh", "-c", "set -m; /bin/sh -i")
	f, err := pty.Start(c)
	if err != nil {
		t.Skip("no pty:", err)
	}
	defer func() { c.Process.Kill(); c.Wait(); f.Close() }()
	go func() { // drain the pty so the shells never block on output
		b := make([]byte, 4096)
		for {
			if _, err := f.Read(b); err != nil {
				return
			}
		}
	}()
	fg := PtyForeground(f)
	deadline := time.Now().Add(3 * time.Second)
	for {
		if pg, shell, ok := fg(); ok && !shell && pg != c.Process.Pid {
			break // the nested shell is the foreground job, at its prompt
		}
		if time.Now().After(deadline) {
			t.Skip("the nested shell never became the foreground job")
		}
		time.Sleep(10 * time.Millisecond)
	}
	term := &fakeTerm{} // what would be typed; nothing reaches the shell
	h := &Terminal{Submit: true}
	h.SetTerminal(term)
	h.SetForeground(fg)
	h.Output([]byte("$ \x1b[?2004h")) // the nested (or remote) shell's prompt
	if err := h.Type("rm -rf build\nmake"); err != nil {
		t.Fatal(err)
	}
	if strings.HasSuffix(term.String(), "\r") {
		t.Fatalf("-submit pressed enter into a shell at its prompt (nested/ssh/tmux): typed %q", term.String())
	}
}

// A batch waits in the agent's input line (Submit off). The person adds a
// multi-line snippet by pasting it after the batch: the terminal sends it
// as a bracketed paste whose line breaks are CRs. takes counts the first
// CR inside the paste as their enter: Taken fires, the host calls Ready,
// and the next batch is typed into the same, unsent line. Alt-enter
// (ESC CR, a newline in Claude Code's input) does the same.
func TestZZReview3CRInsideAPasteIsNotEnter(t *testing.T) {
	for name, in := range map[string]string{
		"bracketed paste": "\x1b[200~see also:\rfoo.go:12\x1b[201~",
		"alt-enter":       "\x1b\r",
	} {
		h := &Terminal{}
		h.SetTerminal(&fakeTerm{})
		h.Output([]byte("\x1b[?2004h")) // the agent's input box
		if err := h.Type("a.go:3 why?"); err != nil {
			t.Fatal(err)
		}
		h.UserInput([]byte(in))
		if !h.Waiting() {
			t.Errorf("%s: a line break that is not enter took the batch still in the line", name)
		}
	}
}
