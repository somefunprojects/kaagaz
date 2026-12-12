package ui

import (
	"os"
	"path/filepath"
	"testing"
)

// R73 item 3: an absolute path spelled through a symlink names the file it
// resolves to; one that resolves outside is refused. Only the file system
// can say so: relDisk, the rel of every caller off the UI goroutine (the
// host's Open, control requests); on the UI goroutine rel never asks it
// (R102, ui/DECISIONS.md).
func TestRelThroughSymlinks(t *testing.T) {
	x := newControlled(t)
	w, dir, out := x.l.W, t.TempDir(), t.TempDir()
	for link, to := range map[string]string{"link": x.root, "outlink": out} {
		if err := os.Symlink(to, filepath.Join(dir, link)); err != nil {
			t.Skip(err)
		}
	}
	for _, name := range []string{Sample, "not-there-yet.go"} {
		if got, err := w.relDisk(filepath.Join(dir, "link", name)); err != nil || got != name {
			t.Errorf("%s through a link: %q, %v", name, got, err)
		}
	}
	p := filepath.Join(dir, "outlink", "o.go")
	if _, err := w.relDisk(p); err == nil || err.Error() != p+" is not inside the workspace "+w.cfg.Root {
		t.Errorf("a link outside: %v", err)
	}
}
