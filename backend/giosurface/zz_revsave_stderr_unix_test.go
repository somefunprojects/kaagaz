//go:build unix

package giosurface

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/view/filestore"
)

const revsaveStderrEnv = "DT_REVSAVE_STDERR_DIR"

type revsaveSlowDisk struct{ slowSaveStore }

func (s revsaveSlowDisk) Replace(ctx context.Context, name string, e filestore.Expect, h filestore.Hash, b []byte, o filestore.Options) (filestore.Result, error) {
	time.Sleep(quitWait + time.Second)
	return s.slowSaveStore.Replace(ctx, name, e, h, b, o)
}

// missInput writes to stderr before OnClose runs. A save is in flight and
// Quit's own exit takes the close (the main thread does not answer, or has
// no run loop). If stderr's reader has gone (dt started by a harness that
// died, or `dt f 2>&1 | tee log` and ctrl-C, which ends tee too), that
// write raises SIGPIPE and the process dies in the middle of the save,
// OnClose never begun. If the reader is there and does not read, the write
// waits for ever: OnClose never begins and the quit hangs. e443827 ran
// OnClose first and finished the save in both cases.
func TestZZRevSaveSayingAMissDoesNotStopTheClosePath(t *testing.T) {
	if dir := os.Getenv(revsaveStderrEnv); dir != "" {
		q, err := newQuitSave(dir)
		if err != nil {
			os.Exit(4)
		}
		q.doc.Store = revsaveSlowDisk{}
		mainCloser.Store(q.close)
		q.typeSaveType()
		q.frame() // the save is in flight
		if !q.doc.Busy() || !Quit() {
			os.Exit(5)
		}
		for {
			time.Sleep(time.Hour) // the main thread does not answer
		}
	}
	for _, kind := range []string{"control: stderr is read", "nobody is there", "nobody reads"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			defer w.Close()
			switch kind {
			case "nobody is there":
				r.Close()
			case "nobody reads":
				if err := w.SetWriteDeadline(time.Now().Add(300 * time.Millisecond)); err != nil {
					t.Fatal(err)
				}
				// To the last byte: a short write still fits otherwise.
				for _, size := range []int{4096, 1} {
					for {
						if _, err := w.Write(make([]byte, size)); err != nil {
							if !errors.Is(err, os.ErrDeadlineExceeded) {
								t.Fatal(err)
							}
							break
						}
					}
					if err := w.SetWriteDeadline(time.Now().Add(300 * time.Millisecond)); err != nil {
						t.Fatal(err)
					}
				}
			}
			dir := t.TempDir()
			ctx, cancel := context.WithTimeout(context.Background(), 4*(quitWait+time.Second))
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestZZRevSaveSayingAMissDoesNotStopTheClosePath$")
			cmd.Env = append(os.Environ(), revsaveStderrEnv+"="+dir)
			cmd.Stderr = w
			if kind == "control: stderr is read" {
				cmd.Stderr = os.Stderr
			}
			err = cmd.Run()
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				t.Errorf("the quit hung on saying what it missed, before OnClose")
			} else if err != nil {
				t.Errorf("the quit ended with %v, want status 0", err)
			}
			if got, err := os.ReadFile(filepath.Join(dir, "f.txt")); err != nil || string(got) != "new old\n" {
				t.Errorf("the save in flight at the quit left %q (%v)", got, err)
			}
		})
	}
}
