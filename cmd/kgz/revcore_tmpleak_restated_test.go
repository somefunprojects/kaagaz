//go:build darwin

package main

import (
	"context"
	"errors"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

const revcoreFailedStuckRestatedEnv = "DT_REVCORE_FAILED_STUCK_RESTATED_DIR"

// Restated from TestZZRevCoreAFailedSaveBehindAStuckLogLineStillExits
// (zz_revcore_stucklog_test.go): keeps every assertion and isolates the
// child's TMPDIR (including TestMain's h4 lockdir) via withChildTmpDir so
// killed children leave nothing in the caller's $TMPDIR.
func TestRevCoreAFailedSaveBehindAStuckLogLineStillExitsRestated(t *testing.T) {
	if dir := os.Getenv(revcoreFailedStuckRestatedEnv); dir != "" {
		path := filepath.Join(dir, "f.txt")
		if os.WriteFile(path, []byte("old\n"), 0o400) != nil {
			os.Exit(4)
		}
		d, err := view.OpenDocument(context.Background(), filestore.Local{}, path, buffer.Options{})
		if err != nil {
			os.Exit(4)
		}
		ed := view.NewEditor(d, port.FontSpec{Family: "Go Mono", Weight: 400, Size: 14})
		ed.TextInput().ReplaceText(0, 0, "x")
		d.Save(false)
		d.WaitSave()
		go log.Print("control socket: something from before the quit")
		time.Sleep(200 * time.Millisecond)
		quitOnSignal(bareOptions(ed, d, "test", false).OnClose)
		if os.WriteFile(filepath.Join(dir, "ready"), nil, 0o600) != nil {
			os.Exit(4)
		}
		time.Sleep(time.Minute)
		os.Exit(3)
	}
	if os.Geteuid() == 0 {
		t.Skip("root may write a read-only file")
	}
	for _, read := range []bool{true, false} {
		name := "control: stderr is read"
		if !read {
			name = "stderr is not read"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestRevCoreAFailedSaveBehindAStuckLogLineStillExitsRestated$")
			cmd.Env = withChildTmpDir(t, append(os.Environ(), revcoreFailedStuckRestatedEnv+"="+dir))
			if !read {
				r, w, err := os.Pipe()
				if err != nil {
					t.Fatal(err)
				}
				defer r.Close()
				defer w.Close()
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
					cmd.Wait()
					t.Fatal("the rig's child never became ready")
				}
				time.Sleep(10 * time.Millisecond)
			}
			if err := cmd.Process.Signal(syscall.SIGTERM); err != nil { // ours
				t.Fatal(err)
			}
			cmd.Wait()
			if ctx.Err() != nil {
				t.Fatal("SIGTERM with a failed save did not end the process: the close waits for the logger's lock")
			}
		})
	}
}
