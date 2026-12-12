package gitlist

import (
	"fmt"
	"strings"
	"syscall"
	"testing"
)

// R117 B hiding #5 re-check: a command line too long is git failing to
// start, never "git was not found"; and path lists are batched to fit.
func TestR117bStartTooLongIsNotNoGit(t *testing.T) {
	err := startError("/usr/bin/git", fmt.Errorf("fork/exec /usr/bin/git: %w", syscall.E2BIG))
	if KindOf(err) == NoGit || strings.Contains(err.Error(), "not found") {
		t.Fatalf("argument list too long reads %q", err)
	}
	var paths []string
	for i := range 3000 {
		paths = append(paths, fmt.Sprintf("%0100d/", i))
	}
	n := 0
	for _, b := range argvBatches(paths) {
		size := 0
		for _, p := range b {
			size += len(p) + 1
		}
		if size > 64<<10 {
			t.Errorf("a batch of %d bytes", size)
		}
		n += len(b)
	}
	if n != len(paths) {
		t.Errorf("batches hold %d paths, want %d", n, len(paths))
	}
}
