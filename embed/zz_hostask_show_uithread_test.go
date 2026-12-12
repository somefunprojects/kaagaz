//go:build darwin

package embed

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/wire"
)

const (
	hostaskMainShowEnv  = "KGZ_ZZ_HOSTASK_MAIN_SHOW"
	hostaskMainRootEnv  = "KGZ_ZZ_HOSTASK_MAIN_ROOT"
	hostaskMainReadyEnv = "KGZ_ZZ_HOSTASK_MAIN_WAIT_READY"
)

// On macOS, gioui.org/app's init() locks goroutine 1 to the OS main thread
// ([NSThread isMainThread] == YES). When the test below re-execs this binary
// with KGZ_ZZ_HOSTASK_MAIN_SHOW=1 and -test.run=^$, this init runs on the real
// macOS OS main thread without opening any window (Attach is never called).
func init() {
	if os.Getenv(hostaskMainShowEnv) != "1" {
		return
	}
	root := os.Getenv(hostaskMainRootEnv)
	ed, err := New(Options{Root: root})
	if err != nil {
		fmt.Fprintf(os.Stderr, "New failed: %v\n", err)
		os.Exit(2)
	}
	if os.Getenv(hostaskMainReadyEnv) == "1" {
		select {
		case <-ed.ready:
		case <-time.After(2 * time.Second):
			fmt.Fprintln(os.Stderr, "timed out waiting for ed.ready")
			os.Exit(2)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	_, showErr := ed.Show(ctx, wire.ShowRequest{
		Kind: wire.ShowFile,
		Ref:  wire.Ref{Path: "a.go"},
	})
	cancel()
	_ = ed.Close()
	<-ed.Done()
	if !errors.Is(showErr, ErrUIThread) {
		fmt.Fprintf(os.Stderr, "Editor.Show on macOS main thread before Attach returned %v, want ErrUIThread\n", showErr)
		os.Exit(1)
	}
	os.Exit(0)
}

// TestZZHostaskEditorShowOnMainThreadBeforeAttach proves that calling
// Editor.Show on the macOS OS main thread before Attach (e.g. right after
// embed.New / fyneembed.New before ShowAndRun, or while an editor tab starts
// hidden and unattached so e.sf == nil) fails to return ErrUIThread and
// instead blocks waiting for a frame that can never run on the blocked main
// thread.
func TestZZHostaskEditorShowOnMainThreadBeforeAttach(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte("package a\n\nfunc A() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, waitReady := range []string{"0", "1"} {
		name := "before_ready"
		if waitReady == "1" {
			name = "after_ready_before_attach"
		}
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^$")
			cmd.Env = append(os.Environ(),
				hostaskMainShowEnv+"=1",
				hostaskMainRootEnv+"="+root,
				hostaskMainReadyEnv+"="+waitReady,
			)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("main-thread Show before Attach failed (%v):\n%s", err, strings.TrimSpace(string(out)))
			}
		})
	}
}
