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

// A new file by its real parent, further attacked: directories that are not
// there yet below the link, a link to a link, and a name that is not ASCII.
func TestANewFileBelowLinksResolvesByItsRealParent(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(base, "repo")
	if err := os.MkdirAll(filepath.Join(repo, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := testgit.Command("", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	if err := os.Symlink(filepath.Join(repo, "sub"), filepath.Join(base, "one")); err != nil {
		t.Skip(err)
	}
	if err := os.Symlink(filepath.Join(base, "one"), filepath.Join(base, "two")); err != nil {
		t.Skip(err)
	}
	for spelled, want := range map[string]string{
		"two/new.txt":         "sub/new.txt",
		"one/日本 é.txt":        "sub/日本 é.txt",
		"repo/sub/plain.txt":  "sub/plain.txt",
		"repo/sub/../top.txt": "top.txt",
	} {
		l, err := openReal(filepath.Join(base, filepath.FromSlash(spelled)), ui.LoopOptions{Font: port.FontSpec{Family: "Go Mono", Size: 14}, ManualAgent: true}, nil)
		if err != nil {
			t.Errorf("%s: %v", spelled, err)
			continue
		}
		if f := l.W.Summary().File; f != want {
			t.Errorf("%s shows %q, want %q", spelled, f, want)
		}
		if err := l.Close(); err != nil {
			t.Errorf("%s: closing: %v", spelled, err)
		}
	}
}
