//go:build darwin || cgo

package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
)

// Found beside the quit review, outside its diff: dt FILE ends with status 1
// when FILE is spelled through a symlinked directory, which on a Mac is
// every path under /tmp and /var. openReal (loop.go) takes the root from git,
// which answers with the real path, and the file as it was typed; the
// workspace then refuses the file as lexically outside itself
// (ui/workspace.go rel, internal/fileid Name). No window is opened here.
func TestZZRevQuitAFileNamedThroughASymlinkOpens(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo, link := filepath.Join(dir, "repo"), filepath.Join(dir, "link")
	if err := os.Mkdir(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "t.txt"), []byte("hello\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"-c", "user.name=t", "-c", "user.email=t@localhost", "commit", "-qm", "x"}} {
		if out, err := testgit.Command(repo, args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	open := func(path string) error {
		l, err := openReal(path, ui.LoopOptions{Font: port.FontSpec{Family: "Go Mono", Size: 14}}, nil)
		if err != nil {
			return err
		}
		return l.Close()
	}
	if err := open(filepath.Join(repo, "t.txt")); err != nil {
		t.Fatalf("the control, the real path: %v", err)
	}
	if err := os.Symlink(repo, link); err != nil {
		t.Skip(err)
	}
	if err := open(filepath.Join(link, "t.txt")); err != nil {
		t.Errorf("dt refuses the same file spelled through a symlinked directory: %v", err)
	}
}
