package gitlist

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A git that dies part way through an entry (SIGBUS on a file truncated
// under its mmap, or die() on a file removed) failed: Kind Failed with its
// exit, never BadOutput "its output ended part way through an entry". A
// git that exits 0 part way through an entry still gave a bad answer
// (BadOutput), and so did a git we stopped ourselves after its output
// made no sense (our kill is not its death).
func TestZZGitDeathMidEntry(t *testing.T) {
	isolate(t)
	tmp := t.TempDir()
	z := strings.Repeat("1", 40)
	cut := `printf ':100644 100644 ` + z + ` ` + z + ` M\0first\0:100644 1006'; `
	for _, c := range []struct {
		name, body string
		kind       Kind
		sig        syscall.Signal
		exit       int
		output     string
	}{
		{"SIGBUS in a raw header", cut + `kill -BUS $$`, Failed, syscall.SIGBUS, -1, ""},
		{"SIGBUS in a path", `printf ':100644 100644 ` + z + ` ` + z + ` M\0fir'; kill -BUS $$`, Failed, syscall.SIGBUS, -1, ""},
		{"SIGBUS at an entry's edge", `printf ':100644 100644 ` + z + ` ` + z + ` M\0'; kill -BUS $$`, Failed, syscall.SIGBUS, -1, ""},
		{"die on a removed file", cut + `echo "fatal: stat 'b.txt': No such file or directory" >&2; exit 128`, Failed, 0, 128, "fatal: stat 'b.txt': No such file or directory"},
		{"exit 0 in a raw header", cut + `exit 0`, BadOutput, 0, 0, ""},
		// Output that makes no sense while git goes on writing: we stop
		// git (SIGKILL), and that death is ours.
		{"nonsense, then still writing", `printf 'nonsense\0'; while :; do printf 'x\0' || exit 1; done`, BadOutput, 0, 0, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			l, err := New(context.Background(), tmp, Options{Git: revFake(t, tmp, c.body), Timeout: 10 * time.Second})
			if err != nil {
				t.Fatal(err)
			}
			res, err := l.List(context.Background(), "")
			var e *Error
			if !errors.As(err, &e) {
				t.Fatalf("List: %v (rows %d); want a *gitlist.Error", err, len(res.Rows))
			}
			if e.Kind != c.kind {
				t.Fatalf("Kind %v (%v), want %v", e.Kind, err, c.kind)
			}
			if c.kind != Failed {
				return
			}
			if c.output != "" && !strings.Contains(e.Output, c.output) {
				t.Errorf("Output %q, want it to hold %q", e.Output, c.output)
			}
			var ee *exec.ExitError
			if !errors.As(err, &ee) {
				t.Fatalf("%v: no exec.ExitError under it", err)
			}
			ws, _ := ee.Sys().(syscall.WaitStatus)
			if c.sig != 0 && !(ws.Signaled() && ws.Signal() == c.sig) {
				t.Errorf("wait status %v, want killed by %v", ws, c.sig)
			}
			if c.sig == 0 && ee.ExitCode() != c.exit {
				t.Errorf("exit %d, want %d", ee.ExitCode(), c.exit)
			}
		})
	}
}
