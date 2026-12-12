//go:build unix

package host

import (
	"os/exec"
	"testing"
	"time"

	"github.com/creack/pty"
)

// The shell at its prompt is the foreground; a job it runs (job control
// on) is not.
func TestPtyForeground(t *testing.T) {
	c := exec.Command("/bin/sh", "-c", "set -m; sleep 0.6; sleep 5")
	f, err := pty.Start(c)
	if err != nil {
		t.Skip("no pty:", err)
	}
	defer func() { c.Process.Kill(); c.Wait(); f.Close() }()
	fg := PtyForeground(f)
	seenShell, seenJob := false, false
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end) && !(seenShell && seenJob); time.Sleep(10 * time.Millisecond) {
		pg, shell, ok := fg()
		if !ok {
			continue
		}
		if shell && pg == c.Process.Pid {
			seenShell = true
		}
		if !shell && pg != c.Process.Pid {
			seenJob = true
		}
	}
	if !seenJob {
		t.Fatalf("a job in the foreground was never seen as not the shell (shell seen: %v)", seenShell)
	}
}

// ProgramName reads a real process's command line.
func TestProgramName_RealProcess(t *testing.T) {
	c := exec.Command("sleep", "5")
	if err := c.Start(); err != nil {
		t.Skip(err)
	}
	defer func() { c.Process.Kill(); c.Wait() }()
	if got := ProgramName(c.Process.Pid); got != "sleep" {
		t.Fatalf("ProgramName = %q, want sleep", got)
	}
}
