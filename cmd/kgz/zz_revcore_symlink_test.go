//go:build darwin || cgo

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
)

// R73.3: a path opens if its resolved real path is inside the resolved
// root, else the outside sentence. A file not there yet is never resolved:
// comments.Canonical hands an absent path back as spelled (loop.go:119 and
// :140), though every directory above it exists. Neither link here dangles.
func TestZZRevCoreANewFileThroughADirectoryLink(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo, out := filepath.Join(base, "repo"), filepath.Join(base, "out")
	for _, d := range []string{filepath.Join(repo, "sub"), out} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if b, err := testgit.Command("", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, b)
	}
	for link, to := range map[string]string{"sublink": filepath.Join(repo, "sub"), "repo/outdir": out} {
		if err := os.Symlink(to, filepath.Join(base, link)); err != nil {
			t.Skip(err)
		}
	}
	o := ui.LoopOptions{Font: port.FontSpec{Family: "Go Mono", Size: 14}, ManualAgent: true}
	t.Run("resolves inside", func(t *testing.T) {
		l, err := openReal(filepath.Join(base, "sublink", "new.txt"), o, nil)
		if err != nil {
			t.Fatalf("resolves to repo/sub/new.txt and was refused: %v", err)
		}
		defer l.Close()
		if f := l.W.Summary().File; f != "sub/new.txt" {
			t.Errorf("shows %q", f)
		}
	})
	t.Run("resolves outside", func(t *testing.T) {
		l, err := openReal(filepath.Join(repo, "outdir", "new.txt"), o, nil)
		if err == nil {
			defer l.Close()
			t.Fatal("resolves to out/new.txt, outside the root, and opened: a save creates it there")
		}
		if !strings.Contains(err.Error(), "is not inside the workspace") {
			t.Errorf("%v, want the outside sentence", err)
		}
	})
}
