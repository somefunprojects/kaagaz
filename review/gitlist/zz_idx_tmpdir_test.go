package gitlist

import (
	"os"
	"path/filepath"
	"testing"
)

// When TMPDIR is a relative path, os.MkdirTemp returns a path relative to the
// Go process's working directory. withPrivateIndex passes that relative path as
// GIT_INDEX_FILE, which git -C <l.top> resolves relative to <l.top> instead:
// git finds no index file and lists every tracked file in a clean repository as
// untracked.
func TestZZIdxRelativeTmpdirBreaksIndex(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "a.txt", "a\n")
	commitAll(t, dir)

	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	relTmp, err := os.MkdirTemp(cwd, "zz-reltmp-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(relTmp) })
	relName, err := filepath.Rel(cwd, relTmp)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", relName)

	_, res := list(t, dir, Options{})
	if len(res.Rows) != 0 {
		t.Fatalf("clean repo with relative TMPDIR=%q listed rows: %q", relName, rowStatus(res))
	}
}
