//go:build darwin

package main

import (
	"bytes"
	"context"
	"errors"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

const quitStderrEnv = "DT_TEST_QUIT_STDERR" // when/save/dir

// A quit never waits on stderr or on the logger's lock: stderr never read,
// its reader gone, or not writable; stuck before OnClose (a goroutine the
// close waits for is in the middle of saying something, or someone holds
// the logger's lock), during it and after it; with a failed save to say and
// without; and the quit asked twice.
func TestAQuitNeverWaitsOnStderr(t *testing.T) {
	if spec := os.Getenv(quitStderrEnv); spec != "" {
		part := strings.SplitN(spec, "|", 3)
		quitStderrChild(part[0], part[1] == "failed", part[2])
		return
	}
	if os.Geteuid() == 0 {
		t.Skip("root may write a read-only file")
	}
	for _, when := range []string{"before", "lock held before", "during", "after"} {
		for _, stderr := range []string{"read", "not read", "reader gone", "not writable"} {
			for _, save := range []string{"saved", "failed"} {
				t.Run(when+", "+stderr+", "+save, func(t *testing.T) {
					t.Parallel()
					dir := t.TempDir()
					ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
					defer cancel()
					cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestAQuitNeverWaitsOnStderr$")
					cmd.Env = withChildTmpDir(t, append(os.Environ(), quitStderrEnv+"="+when+"|"+save+"|"+dir))
					var said bytes.Buffer
					switch stderr {
					case "read":
						cmd.Stderr = &said
					case "not writable":
						f, err := os.Open(os.DevNull)
						if err != nil {
							t.Fatal(err)
						}
						defer f.Close()
						cmd.Stderr = f
					default:
						r, w, err := os.Pipe()
						if err != nil {
							t.Fatal(err)
						}
						defer r.Close()
						defer w.Close()
						if stderr == "reader gone" {
							r.Close()
						} else {
							fillPipe(t, w)
						}
						cmd.Stderr = w
					}
					if err := cmd.Start(); err != nil {
						t.Fatal(err)
					}
					defer cmd.Process.Kill() // ours
					for {
						if _, err := os.Stat(filepath.Join(dir, "ready")); err == nil {
							break
						}
						if ctx.Err() != nil {
							t.Fatal("the rig's child never became ready")
						}
						time.Sleep(10 * time.Millisecond)
					}
					ended := make(chan error, 1)
					go func() { ended <- cmd.Wait() }()
					for range 2 { // closing the terminal: one quit, asked twice
						if err := cmd.Process.Signal(syscall.SIGHUP); err != nil && !errors.Is(err, os.ErrProcessDone) {
							t.Fatal(err)
						}
						time.Sleep(time.Millisecond)
					}
					select {
					case err := <-ended:
						var exit *exec.ExitError
						if !errors.As(err, &exit) || exit.ExitCode() != 1 { // quitOnSignal's, with no window
							t.Fatalf("the quit ended with %v, want its own exit", err)
						}
					case <-time.After(8 * time.Second):
						t.Fatal("the quit waited on stderr")
					}
					want := "xold\n"
					if save == "failed" {
						want = "old\n"
					}
					if got, err := os.ReadFile(filepath.Join(dir, "f.txt")); err != nil || string(got) != want {
						t.Errorf("the file holds %q (%v), want %q", got, err, want)
					}
					if stderr == "read" && save == "failed" && !strings.Contains(said.String(), "not saved") {
						t.Errorf("stderr was read and the failed save was not said: %q", said.String())
					}
				})
			}
		}
	}
}

// withChildTmpDir isolates a subprocess's TMPDIR (including TestMain's lockdir)
// into a short temporary directory owned by the parent test.
func withChildTmpDir(t *testing.T, env []string) []string {
	t.Helper()
	tmp, err := os.MkdirTemp("", "c")
	if err != nil {
		t.Fatal(err)
	}
	// macOS Unix socket paths are limited to 103 bytes (wire/sock); TestMain's
	// h4 lockdir + /kaagaz/kgz-<pid>.sock adds ~38 bytes under TMPDIR.
	if len(tmp) > 65 {
		if short, err := os.MkdirTemp("/tmp", "c"); err == nil {
			_ = os.RemoveAll(tmp)
			tmp = short
		}
	}
	t.Cleanup(func() { _ = os.RemoveAll(tmp) })
	out := make([]string, 0, len(env)+1)
	for _, e := range env {
		if !strings.HasPrefix(e, "TMPDIR=") {
			out = append(out, e)
		}
	}
	return append(out, "TMPDIR="+tmp)
}

func fillPipe(t *testing.T, w *os.File) {
	t.Helper()
	for _, size := range []int{4096, 1} {
		if err := w.SetWriteDeadline(time.Now().Add(300 * time.Millisecond)); err != nil {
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
}

func quitStderrChild(when string, failed bool, dir string) {
	mode := os.FileMode(0o600)
	if failed {
		mode = 0o400
	}
	path := filepath.Join(dir, "f.txt")
	if os.WriteFile(path, []byte("old\n"), mode) != nil {
		os.Exit(4)
	}
	d, err := view.OpenDocument(context.Background(), filestore.Local{}, path, buffer.Options{})
	if err != nil {
		os.Exit(4)
	}
	ed := view.NewEditor(d, port.FontSpec{Family: "Go Mono", Weight: 400, Size: 14})
	ed.TextInput().ReplaceText(0, 0, "x")
	d.Save(false)

	closePath := bareOptions(ed, d, "test", false).OnClose
	onClose := closePath
	lines := func() {
		for range 20 {
			display.Logf("a line of the close path")
		}
	}
	worker := make(chan struct{})
	switch when {
	case "before":
		onClose = func() { <-worker; closePath() }
	case "during":
		onClose = func() { lines(); closePath() }
	case "after":
		onClose = func() { closePath(); lines() }
	}
	quitOnSignal(onClose) // as dt does, before it has anything to say
	switch when {
	case "before":
		go func() { // what the close waits for (the loop's background work)
			defer close(worker)
			display.Logf("control socket: something from before the quit")
		}()
	case "lock held before":
		go log.Print("not through display: it holds the logger's lock")
	}
	time.Sleep(200 * time.Millisecond) // the line from before is under way
	if os.WriteFile(filepath.Join(dir, "ready"), nil, 0o600) != nil {
		os.Exit(4)
	}
	time.Sleep(time.Minute)
	os.Exit(3)
}
