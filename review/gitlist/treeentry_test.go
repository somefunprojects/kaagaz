package gitlist

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TreeEntry names what a commit holds at a path: a file, an executable, a
// symlink, a folder; Missing for nothing, a path inside a file, or a name
// git would read as a pattern; a failure for a rev that does not resolve.
func TestTreeEntry(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "a.go", "package a\n")
	write(t, dir, "d/x y.txt", "x\n")
	write(t, dir, "*", "star\n")
	write(t, dir, "run.sh", "#!/bin/sh\n")
	if err := os.Chmod(filepath.Join(dir, "run.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("a.go", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	commitAll(t, dir)
	head := strings.TrimSpace(git(t, dir, "rev-parse", "HEAD"))
	ctx := context.Background()
	l, err := New(ctx, filepath.Join(dir, "d"), Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	for _, c := range []struct{ path, mode, typ string }{
		{"a.go", "100644", "blob"}, {"d/x y.txt", "100644", "blob"}, {"*", "100644", "blob"},
		{"run.sh", "100755", "blob"}, {"link", "120000", "blob"}, {"d", "040000", "tree"},
	} {
		mode, typ, oid, err := l.TreeEntry(ctx, "HEAD", c.path)
		want := strings.TrimSpace(git(t, dir, "rev-parse", head+":"+c.path))
		if err != nil || mode != c.mode || typ != c.typ || oid != want {
			t.Errorf("%s: %s %s %s %v, want %s %s %s", c.path, mode, typ, oid, err, c.mode, c.typ, want)
		}
	}
	for _, p := range []string{"nope", "a.go/x", "d/x*", "a.g?"} {
		if _, _, _, err := l.TreeEntry(ctx, head, p); KindOf(err) != Missing {
			t.Errorf("%s: %v, want Missing", p, err)
		}
	}
	if _, _, _, err := l.TreeEntry(ctx, "no-such-ref", "a.go"); err == nil || KindOf(err) == Missing {
		t.Errorf("an unresolved rev: %v", err)
	}
}
