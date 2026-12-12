//go:build darwin

package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

const revsaveHangupRestatedEnv = "DT_REVSAVE_HANGUP_RESTATED_DIR"

// Restated from TestZZRevSaveClosingTheTerminalFinishesTheSave (zz_revsave_hangup_test.go):
// keeps every assertion and isolates the child's TMPDIR (including TestMain's h4 lockdir)
// via withChildTmpDir so killed children leave nothing in the caller's $TMPDIR.
func TestRevSaveClosingTheTerminalFinishesTheSaveRestated(t *testing.T) {
	if dir := os.Getenv(revsaveHangupRestatedEnv); dir != "" {
		quitOnSignal(func() { // the close path, with a save in flight
			if os.WriteFile(filepath.Join(dir, "began"), nil, 0o600) != nil {
				os.Exit(4)
			}
			time.Sleep(700 * time.Millisecond)
			if os.WriteFile(filepath.Join(dir, "saved"), nil, 0o600) != nil {
				os.Exit(4)
			}
		})
		if os.WriteFile(filepath.Join(dir, "ready"), nil, 0o600) != nil {
			os.Exit(4)
		}
		time.Sleep(20 * time.Second)
		os.Exit(3)
	}
	for _, c := range []struct {
		name string
		hups int
	}{{"control: one hangup", 1}, {"the shell's and the kernel's", 2}} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestRevSaveClosingTheTerminalFinishesTheSaveRestated$")
			cmd.Env = withChildTmpDir(t, append(os.Environ(), revsaveHangupRestatedEnv+"="+dir))
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer cmd.Process.Kill() // ours, if a step below gave up
			await := func(name string) {
				t.Helper()
				for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
					if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
						return
					}
				}
				t.Fatalf("the child never wrote %q", name)
			}
			await("ready")
			if err := cmd.Process.Signal(syscall.SIGHUP); err != nil {
				t.Fatal(err)
			}
			await("began")
			if c.hups == 2 {
				if err := cmd.Process.Signal(syscall.SIGHUP); err != nil {
					t.Fatal(err)
				}
			}
			err := cmd.Wait()
			if _, serr := os.Stat(filepath.Join(dir, "saved")); serr != nil {
				t.Errorf("closing the terminal killed the close path in the middle of the save (%v)", err)
			}
		})
	}
}
