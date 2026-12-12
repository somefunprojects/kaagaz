//go:build unix

package display

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"
)

const closingChildEnv = "DISPLAY_TEST_CLOSING_CHILD"

// A close path logs before its saves too (a comment it could not keep, a
// lookup that did not shut down) and after them (the save that failed):
// none of those lines may hold it up, however many there are. In a process
// of its own: a stuck write keeps the logger's lock for good.
func TestAClosingProgramDoesNotWaitToBeRead(t *testing.T) {
	if os.Getenv(closingChildEnv) == "lines" {
		LogWithoutWaiting()
		for i := range 20 {
			Logf("closing: line %d", i)
		}
		os.Exit(0)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	for _, size := range []int{4096, 1} {
		if err := w.SetWriteDeadline(time.Now().Add(200 * time.Millisecond)); err != nil {
			t.Fatal(err)
		}
		for {
			if _, err := w.Write(make([]byte, size)); err != nil {
				if !errors.Is(err, os.ErrDeadlineExceeded) {
					t.Fatal(err)
				}
				break
			}
		}
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestAClosingProgramDoesNotWaitToBeRead$")
	cmd.Env = append(os.Environ(), closingChildEnv+"=lines")
	cmd.Stderr = w
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill() // ours
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	select {
	case err := <-ended:
		if err != nil {
			t.Fatalf("ended with %v", err)
		}
	case <-time.After(6 * time.Second): // a race build sleeps a second at exit
		t.Fatal("twenty lines nobody read held the close path")
	}
}

// SIGPIPE ends nothing in the closing program, and is untouched in what it
// starts: an agent's `yes | head` still ends by it.
func TestWhatAClosingProgramStartsKeepsItsSIGPIPE(t *testing.T) {
	if os.Getenv(closingChildEnv) == "sigpipe" {
		LogWithoutWaiting()
		err := exec.Command("/bin/sh", "-c", "kill -PIPE $$; exit 0").Run()
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			os.Exit(7)
		}
		if st, ok := exit.Sys().(syscall.WaitStatus); !ok || !st.Signaled() || st.Signal() != syscall.SIGPIPE {
			os.Exit(8)
		}
		os.Exit(0)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestWhatAClosingProgramStartsKeepsItsSIGPIPE$")
	cmd.Env = append(os.Environ(), closingChildEnv+"=sigpipe")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("a child of the closing program does not die of SIGPIPE: %v %s", err, out)
	}
}
