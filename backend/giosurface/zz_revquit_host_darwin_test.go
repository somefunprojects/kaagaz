//go:build darwin && !ios

package giosurface

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

const revquitHostEnv = "DT_REVQUIT_HOST_DIR"

// Promise 5 of the quit fix: an embedded view's host is never exited, also
// when that host has used giosurface in other ways. Main is documented to
// return an error when no window can be opened (no display, the screen
// locked), so that its caller can go on. mainCloser stays stored after that
// return, and the observer installed by Main takes it for "a window of
// Main's": the host that went on, with a UI of its own and views in it, is
// ended with status 0 from inside its termination notification, before its
// own observers (its saves) have run. On 1720ad9 the notification returned
// to AppKit; the exit is the fix's.
//
// No display: off the main thread Main fails and returns through the same
// recover as with a display link that cannot be made.
func TestZZRevQuitAHostWhoseMainFailedIsNotExited(t *testing.T) {
	if dir := os.Getenv(revquitHostEnv); dir != "" {
		if err := Main(&heardClient{}, Options{Title: "never opened", Width: 100, Height: 100}); err == nil {
			os.Exit(7)
		}
		// The host goes on, and later terminates.
		postWillTerminate()
		// What follows the notification is the host's: its later observers.
		if os.WriteFile(filepath.Join(dir, "host-saved"), nil, 0o600) != nil {
			os.Exit(8)
		}
		os.Exit(0)
	}
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestZZRevQuitAHostWhoseMainFailedIsNotExited$")
	cmd.Env = append(os.Environ(), revquitHostEnv+"="+dir)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("the host process: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "host-saved")); err != nil {
		t.Errorf("giosurface exited the host from its termination notification though Main had returned an error and owns no window: the host's own save never ran")
	}
}
