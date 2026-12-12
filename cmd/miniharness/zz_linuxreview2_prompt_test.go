//go:build unix

package main

// Linux review 2 (2026-11-20, d-rev2-pane at ba5d305). Finding (low): -run
// "waits for the first prompt" by waiting for bracketed paste to turn on
// (main.go: waitFor(10s, tty.PasteMode)). A shell that never turns it on
// at its prompt (/bin/sh: dash on Debian/Ubuntu, bash 3.2 in sh mode on
// macOS; macOS's /bin/bash 3.2; zsh with zle_bracketed_paste unset) is at
// its prompt within milliseconds, yet -run types its command only after
// the full 10 s; the same shells send every batch to the clipboard. The
// first prompt must be seen within a few seconds whatever the shell.
//
//	cd cmd/miniharness && go test -run ZZLinuxReview2 .

import (
	"runtime"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/cmd/miniharness/internal/host"
)

func TestZZLinuxReview2RunSeesTheFirstPromptOfAPlainShell(t *testing.T) {
	home := t.TempDir()
	env := []string{"HOME=" + home, "PATH=/usr/bin:/bin", "SHELL=/bin/sh", "HISTFILE=/dev/null", "ENV=/dev/null"}
	sh := host.ShellFor(runtime.GOOS, env, "", home, host.Executable)
	f, cmd, err := host.StartShell(sh, 24, 80)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { f.Close(); cmd.Process.Kill(); cmd.Wait() }()
	tty := &host.Terminal{}
	tty.SetTerminal(f)
	tty.SetForeground(host.PtyForeground(f))
	seen := &lockedBuf{}
	go func() {
		b := make([]byte, 4096)
		for {
			n, err := f.Read(b)
			tty.Output(b[:n])
			seen.add(b[:n])
			if err != nil {
				return
			}
		}
	}()
	if !waitFor(3*time.Second, tty.AtPrompt) { // fixer: was PasteMode, which is the paste route's mode, not readiness (see the fix commit)
		t.Errorf("%s at its prompt is not seen there within 3 s (-run waits the full 10 s); output %q", sh.Path, seen.String())
	}
}
