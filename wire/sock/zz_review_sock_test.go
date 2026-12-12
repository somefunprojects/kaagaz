package sock

// Adversarial review of the socket transport (stream B reviewer, 2026-11-20).

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Finding (misleading error; medium). DT_SOCKET may name a live editor by a
// path longer than a socket address holds (macOS: 103 bytes): the editor
// bound a short path, the terminal's environment reaches it through a longer
// one (a symlinked or deeper spelling of the same directory). Stat finds the
// socket, connect fails with EINVAL, and Discover reports "no editor answers
// there (was the editor window closed?)" about an editor that is running.
// Listen checks the length; Discover and Dial do not.
func TestZZReviewDiscoverLongSocketPath(t *testing.T) {
	dir := tempDir(t)
	short := filepath.Join(dir, "e.sock")
	l, err := Listen(short)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	defer func() { l.Close(); <-done }()

	deep := filepath.Join(dir, strings.Repeat("d", 60))
	if err := os.Mkdir(deep, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir, filepath.Join(deep, "back")); err != nil {
		t.Fatal(err)
	}
	long := filepath.Join(deep, "back", "e.sock")
	if len(long) <= maxPath {
		t.Skipf("the temporary directory is too short to build a long path (%d bytes)", len(long))
	}
	if _, err := os.Stat(long); err != nil {
		t.Fatal(err)
	}

	p, err := Discover(env(map[string]string{EnvSocket: long}), "")
	if err == nil {
		// Fine if the path returned can be dialled.
		c, derr := Dial(context.Background(), p)
		if derr != nil {
			t.Fatalf("Discover returned %s, which cannot be dialled: %v", p, derr)
		}
		c.Close()
		return
	}
	if strings.Contains(err.Error(), "closed") || !strings.Contains(err.Error(), "long") {
		t.Fatalf("a running editor behind a %d-byte path is reported as gone, and the length is not named:\n%v", len(long), err)
	}
}
